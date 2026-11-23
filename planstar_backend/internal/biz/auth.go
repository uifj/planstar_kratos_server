package biz

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"math/big"
	"sync"
	"time"

	"planstar/internal/biz/shared"
	"planstar/internal/platform/pkg/captcha"
	"planstar/internal/platform/pkg/secret"
	sessiontoken "planstar/internal/platform/pkg/token"
)

// 兼容层（ADR-0001 P1）：通用领域错误已下沉到 biz/shared，errors.Is 语义不变。
var (
	ErrBadRequest   = shared.ErrBadRequest
	ErrUnauthorized = shared.ErrUnauthorized
	ErrForbidden    = shared.ErrForbidden
	ErrNotFound     = shared.ErrNotFound
	ErrConflict     = shared.ErrConflict
	ErrRateLimited  = shared.ErrRateLimited
	ErrLoginFailed  = shared.ErrLoginFailed
)

// SMSSender 是认证用例声明的端口（消费方定义），由 internal/pkg/notify 实现。
// 刻意不再 import notify：该包传递依赖阿里云 SDK 与 net/http，会污染纯 Go 领域层。
type SMSSender interface {
	SendCode(ctx context.Context, mobile, code string) error
}

type noopSMSSender struct{}

func (noopSMSSender) SendCode(context.Context, string, string) error { return nil }

// EmailCodeSender 是邮箱验证码发送端口（消费方定义），由 notify.CodeSender 适配实现。
// 与 SMSSender 一样刻意不 import 通知实现包，保持领域层零基础设施依赖。
type EmailCodeSender interface {
	SendCode(ctx context.Context, email, code string) error
}

type noopEmailCodeSender struct{}

func (noopEmailCodeSender) SendCode(context.Context, string, string) error { return nil }

const (
	captchaTTL       = 5 * time.Minute
	sendCodeWindow   = 60 * time.Second
	loginFailWindow  = 10 * time.Minute
	loginFailCaptcha = 3
	// emailCodeTTL 邮箱验证码有效期：与审核通过的邮件文案「10 分钟内有效」一致。
	emailCodeTTL = 10 * time.Minute
	// emailKeyPrefix 隔离邮箱与手机号的限流/失败计数键，避免同一 Redis 命名空间串号。
	emailKeyPrefix = "email:"
)

// UserAccount 是 biz 的用户主档 DO（不含密码等存储细节的对外投影）。
type UserAccount struct {
	UserID       int64
	UserName     string
	Avatar       string
	BadgeIcon    string
	Bio          string
	Birthday     *time.Time
	Gender       int
	MobileNo     string
	PasswordHash string
	Level        int
	LevelDesc    string
	FollowerNum  int
	FollowingNum int
	WantWatchNum int
	IsDouliUser  bool
	Status       int
}

// ToAuthUser 投影为登录响应结构。
func (u *UserAccount) ToAuthUser() *AuthUser {
	return &AuthUser{
		UserID:       u.UserID,
		UserName:     u.UserName,
		Avatar:       u.Avatar,
		Bio:          u.Bio,
		Gender:       u.Gender,
		Birthday:     BirthTs(u.Birthday),
		MobileNo:     u.MobileNo,
		Level:        u.Level,
		FollowerNum:  u.FollowerNum,
		FollowingNum: u.FollowingNum,
		WantWatchNum: u.WantWatchNum,
		IsDouliUser:  u.IsDouliUser,
		BadgeIcon:    u.BadgeIcon,
	}
}

// AuthRepo 是认证域的仓储端口（data 层实现，落 user_info / login_session / login_code）。
type AuthRepo interface {
	FindUserByMobile(ctx context.Context, mobile string) (*UserAccount, error)
	FindUserByID(ctx context.Context, userID int64) (*UserAccount, error)
	CreateUser(ctx context.Context, mobile string) (*UserAccount, error)
	CreateSession(ctx context.Context, userID int64, loginType int, token string, expireAt time.Time, newUser bool) error
	UserIDByToken(ctx context.Context, token string) (int64, error)
	SaveLoginCode(ctx context.Context, mobile, code string, expireAt time.Time) error
	VerifyLoginCode(ctx context.Context, mobile, code string) bool

	// 邮箱登录/注册（ADR-0012）。email 在入口已小写归一。
	FindUserByEmail(ctx context.Context, email string) (*UserAccount, error)
	CreateUserWithEmail(ctx context.Context, email string) (*UserAccount, error)
	SaveEmailCode(ctx context.Context, email, code string, expireAt time.Time) error
	VerifyEmailCode(ctx context.Context, email, code string) bool
}

// AuthCache 是认证域的短期状态端口（data 层用 Redis 实现，失效时回退内存）。
type AuthCache interface {
	SaveSession(ctx context.Context, token string, userID int64, ttl time.Duration) error
	SessionUser(ctx context.Context, token string) (int64, bool, error)
	SaveCaptcha(ctx context.Context, id, code string, ttl time.Duration) error
	ConsumeCaptcha(ctx context.Context, id, code string) (bool, error)
	MarkSend(ctx context.Context, mobile string, window time.Duration) (bool, error)
	FailCount(ctx context.Context, mobile string) (int, error)
	BumpFail(ctx context.Context, mobile string, window time.Duration) error
	ResetFail(ctx context.Context, mobile string) error
}

// AuthUsecase 认证用例：密码 / 短信码登录，会话签发与解析，图形码与风控。
type AuthUsecase struct {
	repo   AuthRepo
	cache  AuthCache
	events EventPublisher
	sms    SMSSender
	email  EmailCodeSender
	log    *slog.Logger
	ttl    time.Duration
}

func NewAuthUsecase(repo AuthRepo, cache AuthCache, events EventPublisher, sms SMSSender, email EmailCodeSender, log *slog.Logger, ttl time.Duration) *AuthUsecase {
	if ttl <= 0 {
		ttl = sessiontoken.SessionTTL
	}
	if events == nil {
		events = NopEventPublisher{}
	}
	if sms == nil {
		sms = noopSMSSender{}
	}
	if email == nil {
		email = noopEmailCodeSender{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &AuthUsecase{repo: repo, cache: cache, events: events, sms: sms, email: email, log: log, ttl: ttl}
}

// Login 校验凭证并签发会话，返回登录体与 psSession 令牌。
func (uc *AuthUsecase) Login(ctx context.Context, mobile, password, code string) (*LoginBean, string, error) {
	if mobile == "" {
		return nil, "", ErrBadRequest
	}
	user, err := uc.repo.FindUserByMobile(ctx, mobile)
	if err != nil {
		return nil, "", err
	}

	newUser := false
	if code != "" {
		if !uc.repo.VerifyLoginCode(ctx, mobile, code) {
			return nil, "", ErrLoginFailed
		}
		if user == nil {
			user, err = uc.repo.CreateUser(ctx, mobile)
			if err != nil {
				return nil, "", err
			}
			newUser = true
		}
	} else {
		// 用户不存在时仍执行一次等价的口令哈希运算，消除「已注册/未注册」的
		// 响应时序侧信道（避免手机号枚举）。
		hash := dummyPasswordHash()
		if user != nil && user.PasswordHash != "" {
			hash = user.PasswordHash
		}
		valid := secret.VerifyPassword(password, hash)
		if user == nil || user.PasswordHash == "" || !valid {
			return nil, "", ErrLoginFailed
		}
	}
	if user.Status != 1 {
		return nil, "", ErrLoginFailed
	}

	token, err := sessiontoken.New()
	if err != nil {
		return nil, "", err
	}
	if err := uc.repo.CreateSession(ctx, user.UserID, 11, token, time.Now().Add(uc.ttl), newUser); err != nil {
		return nil, "", err
	}
	if uc.cache != nil {
		if err := uc.cache.SaveSession(ctx, token, user.UserID, uc.ttl); err != nil {
			uc.log.WarnContext(ctx, "cache session failed", "err", err)
		}
	}
	if newUser {
		uc.publish(ctx, NewEvent(EventUserRegistered, user.UserID, map[string]any{
			"mobile":   mobile,
			"userName": user.UserName,
		}))
	}
	return &LoginBean{NeedCaptcha: false, NewUser: newUser, User: user.ToAuthUser()}, token, nil
}

// SendLoginCode 生成并保存短信验证码，再通过 SMSSender 下发（返回明文仅供内部调用方使用）。
func (uc *AuthUsecase) SendLoginCode(ctx context.Context, mobile string) (string, error) {
	if mobile == "" {
		return "", ErrBadRequest
	}
	code, err := loginCode()
	if err != nil {
		// 随机数不可用必须失败关闭，绝不能回退到可预测的固定验证码。
		return "", err
	}
	if err := uc.repo.SaveLoginCode(ctx, mobile, code, time.Now().Add(captchaTTL)); err != nil {
		return "", err
	}
	if err := uc.sms.SendCode(ctx, mobile, code); err != nil {
		uc.log.WarnContext(ctx, "send sms code failed", "mobile", shared.MaskMobile(mobile), "err", err)
		return "", err
	}
	return code, nil
}

// SendEmailLoginCode 生成并保存邮箱验证码，再通过 EmailCodeSender 下发。
// 邮箱验证码同时用于「注册」与「登录」：首次验证通过即自动创建账号。
func (uc *AuthUsecase) SendEmailLoginCode(ctx context.Context, email string) (string, error) {
	if email == "" {
		return "", ErrBadRequest
	}
	code, err := loginCode()
	if err != nil {
		return "", err
	}
	if err := uc.repo.SaveEmailCode(ctx, email, code, time.Now().Add(emailCodeTTL)); err != nil {
		return "", err
	}
	if err := uc.email.SendCode(ctx, email, code); err != nil {
		uc.log.WarnContext(ctx, "send email code failed", "email", shared.MaskEmail(email), "err", err)
		return "", err
	}
	return code, nil
}

// LoginWithEmail 校验邮箱验证码并签发会话；账号不存在时自动注册。
// 验证码一次性消费且最多允许 5 次错误尝试（data 层事务内保证）。
func (uc *AuthUsecase) LoginWithEmail(ctx context.Context, email, code string) (*LoginBean, string, error) {
	if email == "" || code == "" {
		return nil, "", ErrBadRequest
	}
	if !uc.repo.VerifyEmailCode(ctx, email, code) {
		return nil, "", ErrLoginFailed
	}
	user, err := uc.repo.FindUserByEmail(ctx, email)
	if err != nil {
		return nil, "", err
	}
	newUser := false
	if user == nil {
		user, err = uc.repo.CreateUserWithEmail(ctx, email)
		if err != nil {
			return nil, "", err
		}
		newUser = true
	}
	if user.Status != 1 {
		return nil, "", ErrLoginFailed
	}

	token, err := sessiontoken.New()
	if err != nil {
		return nil, "", err
	}
	if err := uc.repo.CreateSession(ctx, user.UserID, 11, token, time.Now().Add(uc.ttl), newUser); err != nil {
		return nil, "", err
	}
	if uc.cache != nil {
		if err := uc.cache.SaveSession(ctx, token, user.UserID, uc.ttl); err != nil {
			uc.log.WarnContext(ctx, "cache session failed", "err", err)
		}
	}
	if newUser {
		uc.publish(ctx, NewEvent(EventUserRegistered, user.UserID, map[string]any{
			"email":    email,
			"userName": user.UserName,
		}))
	}
	return &LoginBean{NeedCaptcha: false, NewUser: newUser, User: user.ToAuthUser()}, token, nil
}

// NewCaptcha 生成图形验证码并把 captchaId -> code 写入缓存。
func (uc *AuthUsecase) NewCaptcha(ctx context.Context) (string, []byte, error) {
	id, code, png, err := captcha.New()
	if err != nil {
		return "", nil, err
	}
	if err := uc.cache.SaveCaptcha(ctx, id, code, captchaTTL); err != nil {
		return "", nil, err
	}
	return id, png, nil
}

// VerifyCaptcha 一次性校验图形验证码。
func (uc *AuthUsecase) VerifyCaptcha(ctx context.Context, id, code string) bool {
	if id == "" || code == "" {
		return false
	}
	ok, err := uc.cache.ConsumeCaptcha(ctx, id, code)
	if err != nil {
		uc.log.WarnContext(ctx, "consume captcha failed", "err", err)
		return false
	}
	return ok
}

// AllowSendCode 同一手机号 60s 内只允许发一次（Redis SETNX 保证多实例安全）。
func (uc *AuthUsecase) AllowSendCode(ctx context.Context, mobile string) bool {
	if uc.cache == nil {
		return true
	}
	ok, err := uc.cache.MarkSend(ctx, mobile, sendCodeWindow)
	if err != nil {
		uc.log.WarnContext(ctx, "send code limiter failed", "err", err)
		return false
	}
	return ok
}

// AllowSendEmailCode 同一邮箱 60s 内只允许发一次（与手机号共用 Redis 端口，键加前缀隔离）。
func (uc *AuthUsecase) AllowSendEmailCode(ctx context.Context, email string) bool {
	if uc.cache == nil {
		return true
	}
	ok, err := uc.cache.MarkSend(ctx, emailKeyPrefix+email, sendCodeWindow)
	if err != nil {
		uc.log.WarnContext(ctx, "email send code limiter failed", "err", err)
		return false
	}
	return ok
}

// NeedsCaptcha 连续登录失败达到阈值后要求图形码。
func (uc *AuthUsecase) NeedsCaptcha(ctx context.Context, mobile string) bool {
	if uc.cache == nil {
		return false
	}
	n, err := uc.cache.FailCount(ctx, mobile)
	if err != nil {
		uc.log.WarnContext(ctx, "login fail counter failed", "err", err)
		return false
	}
	return n >= loginFailCaptcha
}

// BumpLoginFail 记录一次登录失败。
func (uc *AuthUsecase) BumpLoginFail(ctx context.Context, mobile string) {
	if uc.cache == nil {
		return
	}
	if err := uc.cache.BumpFail(ctx, mobile, loginFailWindow); err != nil {
		uc.log.WarnContext(ctx, "bump login fail failed", "err", err)
	}
}

// ResetLoginFail 登录成功后清空失败计数。
func (uc *AuthUsecase) ResetLoginFail(ctx context.Context, mobile string) {
	if uc.cache == nil {
		return
	}
	if err := uc.cache.ResetFail(ctx, mobile); err != nil {
		uc.log.WarnContext(ctx, "reset login fail failed", "err", err)
	}
}

// NeedsEmailCaptcha 邮箱登录连续失败达到阈值后要求图形码。
func (uc *AuthUsecase) NeedsEmailCaptcha(ctx context.Context, email string) bool {
	if uc.cache == nil {
		return false
	}
	n, err := uc.cache.FailCount(ctx, emailKeyPrefix+email)
	if err != nil {
		uc.log.WarnContext(ctx, "email login fail counter failed", "err", err)
		return false
	}
	return n >= loginFailCaptcha
}

// BumpEmailLoginFail 记录一次邮箱登录失败。
func (uc *AuthUsecase) BumpEmailLoginFail(ctx context.Context, email string) {
	if uc.cache == nil {
		return
	}
	if err := uc.cache.BumpFail(ctx, emailKeyPrefix+email, loginFailWindow); err != nil {
		uc.log.WarnContext(ctx, "bump email login fail failed", "err", err)
	}
}

// ResetEmailLoginFail 邮箱登录成功后清空失败计数。
func (uc *AuthUsecase) ResetEmailLoginFail(ctx context.Context, email string) {
	if uc.cache == nil {
		return
	}
	if err := uc.cache.ResetFail(ctx, emailKeyPrefix+email); err != nil {
		uc.log.WarnContext(ctx, "reset email login fail failed", "err", err)
	}
}

// ResolveSession 由 psSession 解析登录用户（优先 Redis 缓存，回源 MySQL）。
func (uc *AuthUsecase) ResolveSession(ctx context.Context, token string) (int64, error) {
	if token == "" {
		return 0, ErrUnauthorized
	}
	if uc.cache != nil {
		if userID, ok, err := uc.cache.SessionUser(ctx, token); err == nil && ok {
			return userID, nil
		}
	}
	userID, err := uc.repo.UserIDByToken(ctx, token)
	if err != nil {
		return 0, err
	}
	if userID == 0 {
		return 0, ErrUnauthorized
	}
	if uc.cache != nil {
		if err := uc.cache.SaveSession(ctx, token, userID, uc.ttl); err != nil {
			uc.log.WarnContext(ctx, "cache session failed", "err", err)
		}
	}
	return userID, nil
}

func (uc *AuthUsecase) publish(ctx context.Context, ev *DomainEvent) {
	if err := uc.events.Publish(ctx, ev); err != nil {
		uc.log.WarnContext(ctx, "publish event failed", "event", ev.Type, "err", err)
	}
}

// loginCode 用 crypto/rand 逐位生成 6 位数字验证码，避免取模偏置；
// 任何随机源错误都向上返回，禁止降级为固定值。
func loginCode() (string, error) {
	out := make([]byte, 6)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", fmt.Errorf("generate login code: %w", err)
		}
		out[i] = byte('0' + n.Int64())
	}
	return string(out), nil
}

// dummyPasswordHash 提供一次与真实校验等价的 PBKDF2 工作量，用于抹平时序差异。
var (
	dummyHashOnce sync.Once
	dummyHash     string
)

func dummyPasswordHash() string {
	dummyHashOnce.Do(func() {
		h, err := secret.HashPassword("non-registered-user-placeholder")
		if err == nil {
			dummyHash = h
		}
	})
	return dummyHash
}
