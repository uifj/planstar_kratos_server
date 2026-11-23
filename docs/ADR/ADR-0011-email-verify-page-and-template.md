# ADR-0011: 邮箱注册验证 —— 邮件模板链接域名固化与官网 `/verify` 页面立项

- **状态**: ACCEPTED（模板已更新；后端邮箱发码/登录能力已由 ADR-0012 实施；官网 `/verify` 页面待实施）
- **分类**: DEF（关联 SEC）
- **优先级**: P1
- **影响维度**: 生产功能 / 安全合规 / 认知障碍
- **日期**: 2026-11-20
- **来源**: 邮件服务商模板审核驳回（2026-11-20）+ 代码复核
- **修复 commit**: 模板更新本批次（待提交后回填 hash）；页面与接口未实施

## 背景（Context）

1. **审核驳回事实**（2026-11-20，事务类邮件模板 `planstar_email_auth.html`）：
   - 驳回原因 1：`{{verification_link}}` 可能被填入完整链接却未保留确定域名，违反「URL 必须确定、至少保留域名」规范；
   - 驳回原因 2：官网 `https://www.planstar.top` 当时无法打开（现已恢复）；
   - 修改建议：链接写死域名（如 `https://www.planstar.top/{{...}}`），并更换可正常访问的官网链接。
2. **模板现状**（工作区根目录 `planstar_email_auth.html`，非仓库文件）：
   - 原模板变量 `{{verification_link}}` 在按钮 href 与兜底链接中各出现一次（原 L35、L53），域名为变量内容，不可控；
   - 现已改为固定域名 + 路径参数：`https://www.planstar.top/verify?code={{verification_code}}`，全模板仅保留 `{{username}}`、`{{verification_code}}` 两个变量，变量/文字比例低于 1:5，正文明确「企划星账号注册邮箱验证」业务与 10 分钟有效期，满足事务类 ≥50 字要求。
3. **页面缺失证据**：
   - `planstar_frontend/planstar_web/apps/web/src/app/` 仅有 `page.tsx`、`about/`、`projects/`、`rankings/`、`projects/[id]/`，无 `verify` 路由；
   - `apps/web/next.config.ts:16-47` 只有 `/api/backend/:path*` rewrite 与安全响应头，无 `/verify` rewrite/redirect。
4. **后端能力缺失证据**：
   - `internal/biz/auth.go:87-93` 的仓储端口只有 `FindUserByMobile` / `CreateUser(mobile)` / `SaveLoginCode` / `VerifyLoginCode`，`Login`（`:135-150`）与 `SendLoginCode`（`:193-211`）全部以手机号为键；
   - `internal/service/auth.go:53-99` 仅注册手机号发码端点，`docs/api/API_CONTRACT.md` §7.1 认证章节（`:93`）无邮箱相关端点，全文 `email` 0 命中；
   - `internal/platform/pkg/notify/notify.go:37-40` 已定义 `EmailSender` 端口，`:127-154` 的 `NewEmail` 支持 SMTP，`smtp.go:36-55` 已实现 MIME 发送，但 `cmd/planstar/wiring.go:113-115` 只装配了 `notify.NewSMS`，`EmailSender` 无业务调用方。
5. **域名口径**：Traefik 生产配置只启用 `www.planstar.top`（`deploy/traefik/dynamic.yml:60-71`，注释明确「不启用裸域」），业务 API 为 `api.planstar.top`（`:10-19`）。邮件内官网链接必须使用 `https://www.planstar.top`。

## 决策（Decision）

1. **邮件模板侧（已完成）**：所有链接域名写死为 `https://www.planstar.top`，变量只允许作为路径/查询参数，不再接受「完整 URL 变量」；模板变量收敛为 `{{username}}`、`{{verification_code}}`，并在模板注释中显式约束发信方不得传入完整链接。
2. **官网侧（待实施）**：在 `planstar_web` 新增 `apps/web/src/app/verify/page.tsx`：
   - 读取 `code` 查询参数，**GET 请求不产生任何副作用**（不自动提交验证），页面渲染后由用户点击「完成验证」按钮再发起 POST，避免邮件安全扫描器/预取消耗一次性验证码；
   - 校验结果四态：缺失参数、验证中、成功、失败/过期；成功页提供「前往官网首页 / 下载 App」入口；页面设置 `noindex`；
   - 请求同源 `/api/backend/*` 代理（复用 `next.config.ts:26-33` 既有 rewrite），不新增 CORS 白名单。
3. **后端侧（待实施）**：新增邮箱验证能力，契约与服务端实现遵循既有行为：
   - 发码端点与校验端点加入 `API_CONTRACT.md` §7.1，成功响应保持**裸 JSON**、失败保持 `{code,message,traceId}`（`ADR-0005`）；
   - 验证码存 Redis（复用 `data/auth_cache.go` 的 `Save*` / `Consume*` 模式），TTL 10 分钟、一次性消费、错误尝试上限 5 次；发码沿用现有 IP 限流 + Redis 冷却（`service/auth.go:85-99` 口径），触发限流返回 `429 RATE_LIMITED`；
   - 业务层只依赖 `notify.EmailSender` 端口（`notify.go:37-40`），在 `cmd/planstar/wiring.go` 中装配 `notify.NewEmail`；本地/开发环境继续使用日志实现，生产未启用时保持 Noop，不允许「半配置假发送」；
   - 验证码明文只出现在邮件正文，日志只记录脱敏邮箱与指纹，禁止打印明文。
4. **发信方式**：一键链接与验证码并存。链接仅承载验证码，不含用户身份信息；验证码 6 位数字，与模板 `{{verification_code}}` 对齐。
5. **契约影响**：新增端点不改变既有 57 条 C 端路由语义与 `psSession` Cookie 契约，**不需要 Flutter 客户端协同**；若后续开放 App 端邮箱注册入口，另立契约变更并同步客户端。

## 后果（Consequences）

- **正面**：邮件模板满足服务商合规要求（域名确定、官网可访问、业务清晰、变量占比合规），可重新提交审核；官网获得可复用的 `/verify` 落地页与邮箱验证能力，后续 App 邮箱注册可直接复用。
- **负面/风险**：
  - 页面与接口上线前，`/verify?code=...` 会 404；若此时提交审核，可能因链接不可访问再次被拒。**缓解**：先上线页面（可先只渲染「验证功能即将开放」静态页或临时指向首页），再提交模板审核；
  - 摘要信息（code）出现在 URL 中，可能进入浏览器历史/网关日志；通过一次性消费、10 分钟 TTL、`no-store` 与页面不自动提交降低风险；
  - 邮件安全网关可能预取链接，GET 无副作用设计已规避验证码被提前消耗。
- **中性**：模板文件仍作为发信服务商配置资产存在于工作区根目录，不纳入 `planstar_kratos_server` 仓库；若后续需要版本化，按运营资产单独归档。

## 验证（Verification）

- **模板**：`grep -n "{{" planstar_email_auth.html` 只命中 `{{username}}`、`{{verification_code}}`；全部 `href` 以 `https://www.planstar.top` 开头；本地静态渲染截图与浏览器控制台无错误（2026-11-20 已执行）。
- **官网页面**：`curl -I https://www.planstar.top/verify?code=000000` 返回 200 且 `X-Robots-Tag`/`noindex` 生效；连续两次 GET 后 POST 验证仍可成功（证明 GET 无副作用）。
- **后端**：验证码 10 分钟过期、一次性消费、5 次错误锁定、同 IP 频率限制有单测；`go build ./...`、`go vet ./...`、`go test ./... -count=1` 通过；新增端点同步 `API_CONTRACT.md` 与路由清单断言。
- **治理**：`make governance` 通过（`TestADRIndexComplete` 校验本 ADR 已登记）；`docs/FOLLOWUP_WORK.md` 登记实施项并在完成后关闭。
- **端到端**：真实 SMTP 投递一封注册验证邮件（F18 口径），点击链接完成验证，邮箱状态落库并可登录。

## 关联（Links）

- 邮件模板：[planstar_email_auth.html](file:///d:/workspaces/flutter_projects/planstar_app/planstar_email_auth.html)（L50 / L67 / L90）
- 官网配置：[next.config.ts](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_frontend/planstar_web/apps/web/next.config.ts#L16-L47)
- 现有认证实现：[auth.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/biz/auth.go#L87-L93)、[auth.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/biz/auth.go#L193-L211)、[auth.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/service/auth.go#L53-L99)
- 邮件通道：[notify.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/platform/pkg/notify/notify.go#L37-L40)、[smtp.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/internal/platform/pkg/notify/smtp.go#L36-L55)、[wiring.go](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/cmd/planstar/wiring.go#L113-L115)
- 域名与路由：[dynamic.yml](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/planstar_backend/deploy/traefik/dynamic.yml#L60-L71)
- 契约：[API_CONTRACT.md](file:///d:/workspaces/flutter_projects/planstar_app/planstar_kratos_server/docs/api/API_CONTRACT.md#L93-L137)
- 关联 ADR：`ADR-0005`（错误映射与裸 JSON 成功响应）、`ADR-0003`（生产配置不变量）
- 后续台账：`docs/FOLLOWUP_WORK.md` F30
