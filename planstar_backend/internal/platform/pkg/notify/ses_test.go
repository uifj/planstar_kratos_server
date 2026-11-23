package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tcerr "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	ses "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/ses/v20201002"

	"planstar/internal/platform/conf"
)

func TestSESEmailSendTemplate(t *testing.T) {
	var got *ses.SendEmailRequest
	s := &sesEmail{
		cfg: conf.Email{From: "planstar@email.planstar.top", TemplateID: 71144},
		log: slog.Default(),
		send: func(_ context.Context, req *ses.SendEmailRequest) (*ses.SendEmailResponse, error) {
			got = req
			return &ses.SendEmailResponse{Response: &ses.SendEmailResponseParams{
				MessageId: common.StringPtr("msg-1"),
			}}, nil
		},
	}

	err := s.Send(context.Background(), Email{
		To:      "user@example.com",
		Subject: AuthEmailSubject,
		TemplateData: map[string]string{
			"username":          "alice",
			"verification_code": "123456",
		},
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got == nil || got.Template == nil {
		t.Fatal("模板发送必须填充 Template 参数")
	}
	if got.Template.TemplateID == nil || *got.Template.TemplateID != 71144 {
		t.Fatalf("TemplateID = %v, want 71144", got.Template.TemplateID)
	}
	var data map[string]string
	if err := json.Unmarshal([]byte(*got.Template.TemplateData), &data); err != nil {
		t.Fatalf("TemplateData 不是合法 JSON: %v", err)
	}
	if data["username"] != "alice" || data["verification_code"] != "123456" {
		t.Fatalf("TemplateData = %v", data)
	}
	if len(got.Destination) != 1 || *got.Destination[0] != "user@example.com" {
		t.Fatalf("Destination = %v", got.Destination)
	}
	if got.FromEmailAddress == nil || *got.FromEmailAddress != "planstar@email.planstar.top" {
		t.Fatalf("FromEmailAddress = %v", got.FromEmailAddress)
	}
}

func TestSESEmailSimpleFallback(t *testing.T) {
	var got *ses.SendEmailRequest
	s := &sesEmail{
		cfg: conf.Email{From: "planstar@email.planstar.top", TemplateID: 71144},
		log: slog.Default(),
		send: func(_ context.Context, req *ses.SendEmailRequest) (*ses.SendEmailResponse, error) {
			got = req
			return &ses.SendEmailResponse{Response: &ses.SendEmailResponseParams{
				MessageId: common.StringPtr("msg-2"),
			}}, nil
		},
	}
	if err := s.Send(context.Background(), Email{
		To:      "user@example.com",
		Subject: "subject",
		Text:    "hello",
		HTML:    "<b>hello</b>",
	}); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got.Template != nil || got.Simple == nil {
		t.Fatal("无 TemplateData 时应回退 Simple 内容")
	}
	if decoded, _ := base64.StdEncoding.DecodeString(*got.Simple.Html); string(decoded) != "<b>hello</b>" {
		t.Fatalf("Simple.Html = %s", decoded)
	}
}

func TestSESEmailSDKError(t *testing.T) {
	s := &sesEmail{
		cfg: conf.Email{From: "planstar@email.planstar.top", TemplateID: 71144},
		log: slog.Default(),
		send: func(context.Context, *ses.SendEmailRequest) (*ses.SendEmailResponse, error) {
			return nil, tcerr.NewTencentCloudSDKError(
				"FailedOperation.InsufficientQuota", "quota exhausted", "req-1")
		},
	}
	err := s.Send(context.Background(), Email{To: "user@example.com", TemplateData: map[string]string{"code": "1"}})
	if err == nil {
		t.Fatal("SDK 错误必须向上返回")
	}
	if !strings.Contains(err.Error(), "InsufficientQuota") || !strings.Contains(err.Error(), "req-1") {
		t.Fatalf("错误信息缺少可排查字段: %v", err)
	}
}
