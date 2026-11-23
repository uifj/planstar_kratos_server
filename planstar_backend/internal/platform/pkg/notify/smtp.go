package notify

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"planstar/internal/platform/conf"
)

const smtpTimeout = 20 * time.Second

// sendMailFunc 便于测试注入；生产走 deliver（支持 465 隐式 TLS 与 587/25 STARTTLS）。
type sendMailFunc func(addr string, a smtp.Auth, from string, to []string, msg []byte) error

// smtpEmail 是基于标准库 net/smtp 的邮件实现（OPEN_ITEMS C1 / ADR-0012）。
// 凭据只来自 conf.Email（由 PLANSTAR_NOTIFY_EMAIL_* 注入），不写入配置文件。
type smtpEmail struct {
	cfg  conf.Email
	log  *slog.Logger
	send sendMailFunc
}

func newSMTPEmail(cfg conf.Email, log *slog.Logger) (*smtpEmail, error) {
	if strings.TrimSpace(cfg.SMTPHost) == "" || cfg.SMTPPort <= 0 || strings.TrimSpace(cfg.From) == "" {
		return nil, fmt.Errorf("邮件配置不完整：需要 smtp_host / smtp_port / from")
	}
	if strings.TrimSpace(cfg.Username) != "" && strings.TrimSpace(cfg.Password) == "" {
		return nil, fmt.Errorf("邮件配置不完整：配置 smtp username 时必须同时提供 password")
	}
	if log == nil {
		log = slog.Default()
	}
	return &smtpEmail{cfg: cfg, log: log}, nil
}

// Send 发送一封纯文本或 text/plain + text/html 邮件。
func (s *smtpEmail) Send(ctx context.Context, email Email) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	to := strings.TrimSpace(email.To)
	if to == "" {
		return fmt.Errorf("邮件收件人为空")
	}
	addr := net.JoinHostPort(s.cfg.SMTPHost, strconv.Itoa(s.cfg.SMTPPort))
	msg := buildMIME(s.cfg.From, to, email.Subject, email.Text, email.HTML)

	// 测试注入路径：只校验 MIME 组装与错误透传，不建立真实连接。
	if s.send != nil {
		var auth smtp.Auth
		if strings.TrimSpace(s.cfg.Username) != "" {
			auth = &smtpAuth{username: s.cfg.Username, password: s.cfg.Password}
		}
		if err := s.send(addr, auth, s.cfg.From, []string{to}, msg); err != nil {
			return fmt.Errorf("send email: %w", err)
		}
		return nil
	}
	return s.deliver(ctx, addr, to, msg)
}

// deliver 建立 SMTP 连接并投递：
//   - 465：连接建立即 TLS（腾讯云「隐式 SSL/TLS」）；
//   - 587 / 25：先明文连接，服务端支持时升级 STARTTLS。
func (s *smtpEmail) deliver(ctx context.Context, addr, to string, msg []byte) error {
	conn, err := s.dial(ctx, addr)
	if err != nil {
		return fmt.Errorf("dial smtp: %w", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(smtpTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	c, err := smtp.NewClient(conn, s.cfg.SMTPHost)
	if err != nil {
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer c.Close()

	if s.cfg.SMTPPort != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: s.cfg.SMTPHost, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}

	if strings.TrimSpace(s.cfg.Username) != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return fmt.Errorf("smtp server does not support AUTH")
		}
		if err := c.Auth(&smtpAuth{username: s.cfg.Username, password: s.cfg.Password}); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}

	if err := c.Mail(s.cfg.From); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp finish body: %w", err)
	}
	if err := c.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}
	return nil
}

// dial 依据端口选择连接方式；超时同时受 ctx 与 smtpTimeout 约束。
func (s *smtpEmail) dial(ctx context.Context, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: smtpTimeout}
	tlsCfg := &tls.Config{ServerName: s.cfg.SMTPHost, MinVersion: tls.VersionTLS12}
	if s.cfg.SMTPPort == 465 {
		td := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		return td.DialContext(ctx, "tcp", addr)
	}
	return dialer.DialContext(ctx, "tcp", addr)
}

// smtpAuth 在服务端声明的机制里优先 PLAIN、回退 LOGIN。
// 标准库 PlainAuth 会拒绝「已由外部 TLS 建立但 client.tls 未置位」的连接，
// 因此这里自行实现，机制选择仍由服务端 AUTH 列表决定。
type smtpAuth struct {
	username string
	password string
}

func (a *smtpAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	mechanisms := server.Auth
	for _, m := range mechanisms {
		if strings.EqualFold(m, "PLAIN") {
			return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
		}
	}
	for _, m := range mechanisms {
		if strings.EqualFold(m, "LOGIN") {
			return "LOGIN", nil, nil
		}
	}
	return "", nil, fmt.Errorf("smtp server does not support PLAIN or LOGIN auth")
}

func (a *smtpAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	challenge := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(challenge, "username"):
		return []byte(a.username), nil
	case strings.Contains(challenge, "password"):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected smtp auth challenge: %s", fromServer)
	}
}

// buildMIME 构造最小可用的 MIME 消息；头部统一做 CRLF 注入过滤。
// Subject 含中文时按 RFC 2047 编码，避免部分邮件网关丢弃或显示乱码。
func buildMIME(from, to, subject, text, html string) []byte {
	var b strings.Builder
	b.WriteString("From: " + sanitizeHeader(from) + "\r\n")
	b.WriteString("To: " + sanitizeHeader(to) + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("UTF-8", sanitizeHeader(subject)) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	if strings.TrimSpace(html) == "" {
		b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
		b.WriteString(text)
		return []byte(b.String())
	}
	const boundary = "ps-mail-boundary"
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
	b.WriteString("--" + boundary + "\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + text + "\r\n")
	b.WriteString("--" + boundary + "\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n" + html + "\r\n")
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String())
}

// sanitizeHeader 移除 CRLF，防止通过 Subject/To 注入额外邮件头。
func sanitizeHeader(v string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(v))
}
