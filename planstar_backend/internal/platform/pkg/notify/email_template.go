package notify

import (
	"context"
	_ "embed"
	"fmt"
	"html"
	"strings"
)

// AuthEmailSubject 是邮箱验证邮件的主题（与腾讯云 SES 模板 71144 保持一致）。
const AuthEmailSubject = "企划星 - 邮箱验证通知"

//go:embed templates/email_auth.html
var authEmailHTML string

// RenderAuthEmail 用审核通过的模板渲染纯文本 + HTML 正文。
//
// 模板只有 {{username}} 与 {{verification_code}} 两个变量：
//   - username 来自收件邮箱 @ 前缀，必须 HTML 转义，避免把用户输入带进邮件头/正文标签；
//   - verification_code 由服务端生成，仅数字，直接替换。
func RenderAuthEmail(username, code string) (text, htmlBody string) {
	name := strings.TrimSpace(username)
	if name == "" {
		name = "用户"
	}
	replacer := strings.NewReplacer(
		"{{username}}", html.EscapeString(name),
		"{{verification_code}}", html.EscapeString(code),
	)
	htmlBody = replacer.Replace(authEmailHTML)

	text = fmt.Sprintf("尊敬的 %s：\n\n"+
		"您好！您正在注册企划星（PlanStar）账号，请在 10 分钟内完成邮箱验证。\n"+
		"验证码：%s\n\n"+
		"也可以打开以下链接完成验证：\n"+
		"https://www.planstar.top/verify?code=%s\n\n"+
		"如果这不是您本人的操作，请忽略并删除本邮件，您的邮箱不会被注册。\n"+
		"企划星团队", name, code, code)
	return text, htmlBody
}

// CodeSender 是「给邮箱发验证码」的窄接口，供 biz 层通过消费方端口注入。
// 与 EmailSender 分开，避免领域层关心邮件主题与模板细节。
type CodeSender interface {
	SendCode(ctx context.Context, email, code string) error
}

type codeSender struct {
	sender EmailSender
}

// NewCodeSender 把通用 EmailSender 适配成验证码发送器。
func NewCodeSender(sender EmailSender) CodeSender {
	if sender == nil {
		sender = UnavailableEmail{Reason: "邮件发送器未注入"}
	}
	return &codeSender{sender: sender}
}

func (s *codeSender) SendCode(ctx context.Context, email, code string) error {
	name := email
	if at := strings.Index(email, "@"); at > 0 {
		name = email[:at]
	}
	text, htmlBody := RenderAuthEmail(name, code)
	return s.sender.Send(ctx, Email{
		To:      email,
		Subject: AuthEmailSubject,
		Text:    text,
		HTML:    htmlBody,
		// API 发信使用审核通过的模板 71144；变量名必须与模板中的 {{变量}} 一致。
		TemplateData: map[string]string{
			"username":          name,
			"verification_code": code,
		},
	})
}
