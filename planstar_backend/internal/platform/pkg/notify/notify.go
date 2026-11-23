// Package notify 提供短信与邮件的发送抽象。
// 短信支持 Noop、日志与阿里云号码认证（Dypnsapi）；邮件支持日志、SMTP（腾讯云 SES）
// 与 UnavailableEmail（生产未启用时显式失败）。
package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"

	"planstar/internal/platform/conf"
)

// Message 是一条短信模板消息。
type Message struct {
	Mobile   string
	Template string
	Params   map[string]string
}

// Email 是一封邮件。
type Email struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// TemplateData 非空时走腾讯云 SES 模板发送（键对应模板中的 {{键}}）；
	// SMTP 与日志实现忽略该字段，继续使用 Text/HTML。
	TemplateData map[string]string
}

// SMSSender 是短信发送端口。
type SMSSender interface {
	SendCode(ctx context.Context, mobile, code string) error
	Send(ctx context.Context, msg Message) error
}

// EmailSender 是邮件发送端口。
type EmailSender interface {
	Send(ctx context.Context, email Email) error
}

// NoopSMS 丢弃全部短信，用于未启用或生产环境（不落明文验证码）。
type NoopSMS struct{}

func (NoopSMS) SendCode(context.Context, string, string) error { return nil }
func (NoopSMS) Send(context.Context, Message) error            { return nil }

// UnavailableEmail 表示生产环境未启用或配置不完整的邮件通道。
// Send 必须显式失败，绝不能像 Noop 那样返回 nil —— 否则接口会把「未发信」当成功，
// 用户永远收不到验证码却看不到任何错误。
type UnavailableEmail struct {
	Reason string
}

func (e UnavailableEmail) Send(context.Context, Email) error {
	reason := strings.TrimSpace(e.Reason)
	if reason == "" {
		reason = "邮件通道未配置"
	}
	return fmt.Errorf("email service unavailable: %s", reason)
}

// logSMS 是本地版本专用的短信实现。
// 依据《阿里巴巴Java开发手册（黄山版）》日志规约「用户敏感信息必须脱敏」，
// 任何环境都不再打印验证码明文，只输出不可逆指纹供对账；本地登录请使用演示账号测试口令。
type logSMS struct {
	log *slog.Logger
}

// codeFingerprint 返回验证码的 SHA-256 前 8 字节指纹（不可逆，仅用于排查是否同一码）。
func codeFingerprint(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:8])
}

func (s *logSMS) SendCode(ctx context.Context, mobile, code string) error {
	s.log.InfoContext(ctx, "sms login code issued (local)",
		"mobile", MaskMobile(mobile), "code_fingerprint", codeFingerprint(code))
	return nil
}

func (s *logSMS) Send(ctx context.Context, msg Message) error {
	// 模板参数可能携带验证码等敏感值，只记录参数名不记录值。
	keys := make([]string, 0, len(msg.Params))
	for k := range msg.Params {
		keys = append(keys, k)
	}
	s.log.InfoContext(ctx, "sms sent (local)",
		"mobile", MaskMobile(msg.Mobile), "template", msg.Template, "param_keys", keys)
	return nil
}

// logEmail 把邮件摘要写入日志；工厂保证生产环境不会返回该实现。
type logEmail struct {
	log *slog.Logger
}

func (e *logEmail) Send(ctx context.Context, email Email) error {
	e.log.InfoContext(ctx, "email sent (dev)", "to", MaskEmail(email.To), "subject", email.Subject)
	return nil
}

// NewSMS 按配置构造短信发送器。
// 生产级环境强制启用已购买的阿里云 Dypnsapi：任何「未启用 / 未知 provider /
// 配置缺失」都在启动阶段失败关闭，杜绝静默丢弃验证码导致用户无法登录。
func NewSMS(cfg conf.SMS, env string, log *slog.Logger) (SMSSender, error) {
	if log == nil {
		log = slog.Default()
	}
	production := isProduction(env)
	if !cfg.Enabled {
		if production {
			return nil, fmt.Errorf("生产环境必须启用短信服务：PLANSTAR_NOTIFY_SMS_ENABLED=true 且 PROVIDER=aliyun")
		}
		return &logSMS{log: log}, nil
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "aliyun", "aliyun-dypns":
		if err := validateSMSConfig(cfg); err != nil {
			return nil, err
		}
		api, err := newDypnsClient(cfg)
		if err != nil {
			return nil, err
		}
		log.Info("aliyun sms provider enabled", "endpoint", dypnsEndpoint(cfg))
		return &aliyunSMS{api: api, signName: cfg.SignName, templateCode: cfg.TemplateCode}, nil
	default:
		if production {
			return nil, fmt.Errorf("生产环境短信 provider 必须是 aliyun，当前为 %q", cfg.Provider)
		}
		log.Warn("sms provider not implemented, falling back to local log sender", "provider", cfg.Provider)
		return &logSMS{log: log}, nil
	}
}

// NewEmail 按配置构造邮件发送器：启用且 provider 为 smtp 时使用真实 SMTP 发送；
// 本地/开发环境返回日志实现；生产未启用或配置不完整时返回 UnavailableEmail，
// 让调用方收到明确错误，而不是把「未发送」伪装成成功（OPEN_ITEMS C1 / ADR-0012）。
func NewEmail(cfg conf.Email, env string, log *slog.Logger) EmailSender {
	if log == nil {
		log = slog.Default()
	}
	// 本地/开发环境一律使用日志实现，绝不真发邮件。
	if !isProduction(env) {
		return &logEmail{log: log}
	}
	if !cfg.Enabled {
		log.Warn("email service disabled", "hint", "PLANSTAR_NOTIFY_EMAIL_ENABLED=true")
		return UnavailableEmail{Reason: "生产环境未启用邮件服务"}
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "api", "ses", "tencent", "":
		// 腾讯云 SES SendEmail API：个人实名认证可用，生产默认路径。
		sender, err := newSESEmail(cfg, log)
		if err != nil {
			log.Warn("email provider misconfigured", "provider", "api", "err", err)
			return UnavailableEmail{Reason: err.Error()}
		}
		log.Info("tencent ses email provider enabled", "region", cfg.Region, "template_id", cfg.TemplateID)
		return sender
	case "smtp":
		// SMTP 保留实现：腾讯云自 2026-03-02 起个人认证用户不支持 SMTP，仅企业认证可用。
		sender, err := newSMTPEmail(cfg, log)
		if err != nil {
			log.Warn("email provider misconfigured", "provider", "smtp", "err", err)
			return UnavailableEmail{Reason: err.Error()}
		}
		log.Info("smtp email provider enabled", "host", cfg.SMTPHost, "port", cfg.SMTPPort)
		return sender
	default:
		log.Warn("unknown email provider", "provider", cfg.Provider)
		return UnavailableEmail{Reason: "未知邮件 provider: " + cfg.Provider}
	}
}

// MaskMobile 脱敏手机号，例如 138****1234。
func MaskMobile(mobile string) string {
	r := []rune(strings.TrimSpace(mobile))
	switch {
	case len(r) == 0:
		return ""
	case len(r) <= 4:
		return strings.Repeat("*", len(r))
	case len(r) <= 7:
		return string(r[:2]) + strings.Repeat("*", len(r)-2)
	default:
		return string(r[:3]) + "****" + string(r[len(r)-4:])
	}
}

// MaskEmail 脱敏邮箱，例如 a***@b.com。
func MaskEmail(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		r := []rune(email)
		if len(r) <= 1 {
			return "***"
		}
		return string(r[:1]) + "***"
	}
	local := []rune(email[:at])
	if len(local) == 0 {
		return "***" + email[at:]
	}
	return string(local[:1]) + "***" + email[at:]
}

// isProduction 统一委托给 conf 的环境判定（默认拒绝）。
// 除 dev/local/test 外，staging、docker、拼写变体与空值一律按生产级约束处理。
func isProduction(env string) bool {
	return conf.IsProductionLikeEnv(env)
}
