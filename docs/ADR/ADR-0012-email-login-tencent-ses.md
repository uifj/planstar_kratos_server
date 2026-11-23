# ADR-0012: 邮箱登录/注册 —— 腾讯云邮件推送 SES（SendEmail API 为主，SMTP 保留不启用）

- **状态**: ACCEPTED（后端与 Flutter 已实施；`planstar_web` 的 `/verify` 页面仍待实施）
- **分类**: DEF（关联 SEC / CFG）
- **优先级**: P1
- **影响维度**: 生产功能 / 安全合规 / 客户端契约
- **日期**: 2026-11-20
- **来源**: 产品需求「新增邮箱登录注册」+ 腾讯云邮件推送（SES）发信参数 + 代码复核
- **修复 commit**: 本批次（提交后回填 hash）

## 背景（Context）

1. **现状**：C 端认证只有手机号验证码（`internal/service/auth.go` 的 `sendLoginCode` / `login`），仓储端口只有 `FindUserByMobile` / `CreateUser(mobile)` / `SaveLoginCode` / `VerifyLoginCode`；`notify.EmailSender` 虽已实现 SMTP（`internal/platform/pkg/notify/smtp.go`），但 `wiring.go` 只装配 `notify.NewSMS`，无业务调用方。
2. **发信资源已就绪**：
   - 发信域名 `email.planstar.top`，MX / SPF / DKIM / DMARC 均已配置并验证通过，单日上限 500 封；
   - SMTP 地址 `gz-smtp.qcloudmail.com`，端口 465（隐式 SSL/TLS）、587 / 25（STARTTLS）；
   - 发信地址 `planstar@email.planstar.top`；
   - 事务类模板 ID `71144` 已审核通过，模板正文与工作区 `planstar_email_auth.html` 一致，仅 `{{username}}`、`{{verification_code}}` 两个变量。
3. **通道能力差异**（腾讯云文档 `product/1288`）：
   - **个人实名认证用户不支持 SMTP 发信**（腾讯云提示），生产必须使用 `SendEmail` API 或控制台发信；
   - SMTP 文档只承诺原始 MIME 发信，模板 ID 属于 API（`SendEmail`）参数，SMTP 没有官方模板头；
   - 因此 API 路径直接使用模板 71144（`Template.TemplateID` + `TemplateData` JSON）；SMTP 实现保留在企业认证后再启用，发送「审核模板渲染后的原始 MIME」；
   - 465 必须隐式 TLS；`net/smtp.SendMail` 不支持 465，且标准库 `PlainAuth` 会拒绝「外部 TLS 已建立但 `Client.tls` 未置位」的连接，需要自定义拨号与认证。
4. **客户端缺口**：Flutter 登录页只有手机号验证码/密码两种方式，`AuthRepository` 无邮箱方法，`API_CONTRACT.md` §7.1 无邮箱端点。

## 决策（Decision）

1. **复用单一认证入口，注册即登录**：新增两个 C 端端点，均不需要登录态：
   - `POST /v3/user/sendEmailCode`，请求 `{ea, captcha?}`，响应与短信发码完全一致（HTTP 200 + `{success, needCaptcha, errorMsg}`；限流 429）；
   - `POST /v1/user/emailLogin`，请求 `{ea, code, captcha?}`，成功返回裸 `LoginBean` 并下发 `psSession`；邮箱未注册时自动创建账号（`newUser=true`）。
2. **存储**：
   - `user_info.email VARCHAR(255) NULL` + 唯一键 `uk_user_email`；历史用户保持 `NULL`，利用 MySQL 唯一索引允许多个 `NULL` 避免空串冲突（迁移 `sql/25_email_auth.sql`）；
   - `user_info.mobile_no` 同步改为可空：原唯一索引 `uk_user_info_mobile_no` 不允许两个邮箱用户都写空串，邮箱注册用户写 `NULL`；读取统一走 `COALESCE(mobile_no,'')`，不影响手机号登录；
   - 验证码独立表 `email_login_code(email, code, attempts, expire_time)`，`code` 存 HMAC 摘要，TTL 10 分钟；同一邮箱只保留最新一条。
3. **安全基线**：
   - 6 位验证码由 `crypto/rand` 生成；成功即删除（一次性消费）；错误尝试在事务内累加到 5 次即作废；
   - 发码冷却 60 秒 + IP 每分钟 10 次（进程内）+ Redis SETNX 分布式冷却；邮箱键统一加 `email:` 前缀，与手机号命名空间隔离；
   - 邮箱登录连续失败 3 次后要求图形码；日志只记录 `shared.MaskEmail` 脱敏值与错误，不打印明文验证码；
   - 邮箱入口统一 `TrimSpace` + 小写归一，避免大小写重复注册。
4. **发信实现（API 为主）**：
   - `notify` 包新增 `CodeSender` 窄接口与 `RenderAuthEmail`，模板以 `go:embed` 版本化到 `internal/platform/pkg/notify/templates/email_auth.html`（API 模板 71144 的仓库副本）；
   - 生产默认 `provider: api`，`sesEmail`（`internal/platform/pkg/notify/ses.go`）使用官方 SDK `github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/ses/v20201002`：
     - `ses.NewClient(common.NewCredential(secretID, secretKey), region, profile)`，`profile.HttpProfile.Endpoint = ses.tencentcloudapi.com`；
     - `SendEmailWithContext` 携带 `FromEmailAddress`、`Subject`、`Destination`、`ReplyToAddresses`，`Template{TemplateID: 71144, TemplateData: {"username","verification_code"}}`；
     - 无 `TemplateData` 时退化为 `Simple`（HTML/Text 需 base64），仅作内部兜底；
     - SDK 错误用 `errors.As` 提取 `*tcerr.TencentCloudSDKError`，日志记录 `code/message/request_id` 与成功时的 `MessageId`；
   - `smtpEmail` 保留但默认不启用（`provider: smtp` 才使用）：465 隐式 TLS、587/25 STARTTLS，认证优先 `AUTH PLAIN`、回退 `AUTH LOGIN`；
   - 业务层只依赖 `biz.EmailCodeSender` 端口，不 import 通知实现。
5. **配置**：
   - `config.prod.yaml` 默认 `notify.email.enabled: false`、`provider: api`，`region: ap-guangzhou`、`endpoint: ses.tencentcloudapi.com`、`template_id: 71144`、`from: planstar@email.planstar.top`；
   - 生产启用需同时注入 `PLANSTAR_NOTIFY_EMAIL_ENABLED=true` 与腾讯云 API 密钥 `PLANSTAR_NOTIFY_EMAIL_SECRET_ID` / `PLANSTAR_NOTIFY_EMAIL_SECRET_KEY`（可选 `..._REGION` / `..._ENDPOINT` / `..._TEMPLATE_ID`）；SMTP 字段保留供企业认证后切换；
   - 密钥只来自环境变量/配置注入，禁止硬编码；未启用或配置不完整时 `NewEmail` 返回 `UnavailableEmail`，发码接口以 `success=false` 明确失败，避免「半配置假发送」。
6. **Flutter**：
   - `AuthRepository` 新增 `sendEmailCode` / `loginWithEmail`，登录页增加「手机号 / 邮箱」模式切换；邮箱模式只保留验证码登录，复用既有倒计时、图形码与失败提示；
   - 邮箱登录成功后仍走 `psSession` 会话恢复，不新增本地 token 逻辑。
7. **契约影响**：C 端路由 59 → 61 条、唯一端点 58 → 60 个；`API_CONTRACT.md` §1/§7.1 与 `internal/server/routes_test.go` 同步更新，**需要 Flutter 客户端协同**（本批次已同步）。

## 后果（Consequences）

- **正面**：同时打通 App 端邮箱注册/登录与腾讯云 SES 发信；验证码、冷却、限流、失败锁定全部复用现有风控；模板版本化后可审计、可回归渲染。
- **负面/风险**：
  - 邮件模板中的 `/verify` 链接仍指向官网未上线页面（`ADR-0011` / `FOLLOWUP_WORK` F30）；点击会 404，但 App 内验证码登录不依赖该链接，正式对外投放前仍需补齐页面；
  - 邮箱与手机号暂不做账号自动合并：同一自然人的手机号账号与邮箱账号是两条 `user_info`，绑定/合并需要后续独立需求；
  - 单日 500 封、同一发信人对同一收件人 10 封/小时是硬上限；超限由腾讯云拒绝，需要监控发信失败日志；
  - 新增官方 SDK 依赖（`tencentcloud-sdk-go/tencentcloud/{common,ses} v1.3.136`），需国内镜像 `GOPROXY=https://goproxy.cn,direct` 拉取。
- **中性**：模板 ID 71144 同时被 API 直接使用；SMTP 路径在企业认证后仍复用同一模板变量。

## 验证（Verification）

- `gofmt -l .` 空；`go build ./...`、`go vet ./...`、`go test ./...` 通过（含 `internal/platform/pkg/notify` 的 SES 模板/Simple/错误三个用例）。
- `go test ./internal/governance` 通过（ADR 台账、路由清单、依赖方向断言）。
- 迁移 `sql/25_email_auth.sql` 可重复执行；`email_login_code` 唯一邮箱、`user_info.uk_user_email` 生效。
- Flutter：`flutter analyze` 无问题；`api_paths_test`、`l10n_wiring_test`、`login_page_test`、`remote_auth_repository_test`、`user_page_test` 通过。
- 端到端：生产注入 `PLANSTAR_NOTIFY_EMAIL_SECRET_ID/SECRET_KEY` 且 `provider: api` 后，`POST /v3/user/sendEmailCode` 经 SES `SendEmail` + 模板 71144 送达「企划星 - 邮箱验证通知」；验证码 10 分钟内可登录一次，重复使用返回 401；同一邮箱 60 秒内二次发码返回 429。

## 关联（Links）

- 前置决策：[ADR-0011](./ADR-0011-email-verify-page-and-template.md)（模板域名固化与 `/verify` 页面）
- 邮件模板：[email_auth.html](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/platform/pkg/notify/templates/email_auth.html)
- 发信实现：[email_template.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/platform/pkg/notify/email_template.go)、[ses.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/platform/pkg/notify/ses.go)（API，默认）、[smtp.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/platform/pkg/notify/smtp.go)（保留不启用）
- 认证用例：[auth.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/biz/auth.go)
- 数据实现：[auth.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/data/auth.go)
- 传输层：[auth.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/service/auth.go)
- 迁移：[25_email_auth.sql](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/sql/25_email_auth.sql)
- 客户端：[login_page.dart](file:///d:/workspaces/flutter_projects/planstar_app/flutter_planstar_app/lib/features/auth/login_page.dart)、[auth_repository.dart](file:///d:/workspaces/flutter_projects/planstar_app/flutter_planstar_app/lib/features/auth/domain/auth_repository.dart)
- 腾讯云文档：[邮件推送产品文档](https://cloud.tencent.com/document/product/1288)、[SendEmail API](https://cloud.tencent.com/document/product/1288/51034)、[BatchSendEmail API](https://cloud.tencent.com/document/product/1288/63481)、[SMTP 服务地址](https://cloud.tencent.com/document/product/1288/65750)
- 后续台账：`docs/FOLLOWUP_WORK.md` F30（官网 `/verify` 页面）
