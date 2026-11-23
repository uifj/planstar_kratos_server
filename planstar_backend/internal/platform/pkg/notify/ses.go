package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tcerr "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	ses "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/ses/v20201002"

	"planstar/internal/platform/conf"
)

// sendSESFunc 便于测试注入；生产使用 SDK 的 SendEmailWithContext。
type sendSESFunc func(ctx context.Context, req *ses.SendEmailRequest) (*ses.SendEmailResponse, error)

// sesEmail 通过腾讯云 SES SendEmail API 发信（ADR-0012）。
// 个人实名认证用户不支持 SMTP，生产默认使用该实现；模板 71144 已审核通过。
type sesEmail struct {
	cfg  conf.Email
	log  *slog.Logger
	send sendSESFunc
}

func newSESEmail(cfg conf.Email, log *slog.Logger) (*sesEmail, error) {
	if strings.TrimSpace(cfg.SecretID) == "" || strings.TrimSpace(cfg.SecretKey) == "" {
		return nil, fmt.Errorf("邮件配置不完整：需要 secret_id / secret_key")
	}
	if strings.TrimSpace(cfg.From) == "" {
		return nil, fmt.Errorf("邮件配置不完整：需要 from")
	}
	if cfg.TemplateID <= 0 {
		return nil, fmt.Errorf("邮件配置不完整：需要 template_id")
	}
	if log == nil {
		log = slog.Default()
	}
	clientProfile := profile.NewClientProfile()
	clientProfile.HttpProfile.Endpoint = cfg.Endpoint
	client, err := ses.NewClient(
		common.NewCredential(cfg.SecretID, cfg.SecretKey),
		cfg.Region,
		clientProfile,
	)
	if err != nil {
		return nil, fmt.Errorf("init ses client: %w", err)
	}
	e := &sesEmail{cfg: cfg, log: log}
	e.send = func(ctx context.Context, req *ses.SendEmailRequest) (*ses.SendEmailResponse, error) {
		return client.SendEmailWithContext(ctx, req)
	}
	return e, nil
}

// Send 发送模板邮件：TemplateData 非空时使用审核模板 71144；
// 否则退化为 Simple（HTML/Text 需 base64 编码，用于内部兜底场景）。
func (s *sesEmail) Send(ctx context.Context, email Email) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	to := strings.TrimSpace(email.To)
	if to == "" {
		return fmt.Errorf("邮件收件人为空")
	}
	subject := strings.TrimSpace(email.Subject)
	if subject == "" {
		subject = AuthEmailSubject
	}

	req := ses.NewSendEmailRequest()
	req.FromEmailAddress = common.StringPtr(strings.TrimSpace(s.cfg.From))
	req.Subject = common.StringPtr(subject)
	req.Destination = common.StringPtrs([]string{to})
	req.ReplyToAddresses = common.StringPtr(strings.TrimSpace(s.cfg.From))

	switch {
	case len(email.TemplateData) > 0:
		data, err := json.Marshal(email.TemplateData)
		if err != nil {
			return fmt.Errorf("marshal ses template data: %w", err)
		}
		req.Template = &ses.Template{
			TemplateID:   common.Uint64Ptr(uint64(s.cfg.TemplateID)),
			TemplateData: common.StringPtr(string(data)),
		}
	case strings.TrimSpace(email.HTML) != "" || strings.TrimSpace(email.Text) != "":
		req.Simple = &ses.Simple{
			Html: common.StringPtr(base64.StdEncoding.EncodeToString([]byte(email.HTML))),
			Text: common.StringPtr(base64.StdEncoding.EncodeToString([]byte(email.Text))),
		}
	default:
		return fmt.Errorf("邮件内容为空：需要 TemplateData 或 Text/HTML")
	}

	resp, err := s.send(ctx, req)
	if err != nil {
		var sdkErr *tcerr.TencentCloudSDKError
		if errors.As(err, &sdkErr) {
			return fmt.Errorf("ses send email: code=%s message=%s request_id=%s",
				sdkErr.Code, sdkErr.Message, sdkErr.RequestId)
		}
		return fmt.Errorf("ses send email: %w", err)
	}
	if resp == nil || resp.Response == nil || resp.Response.MessageId == nil {
		return fmt.Errorf("ses send email: empty response")
	}
	s.log.InfoContext(ctx, "ses email accepted", "message_id", *resp.Response.MessageId)
	return nil
}
