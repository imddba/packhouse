# 0013 OIDC 单点登录与登录方式开关

- 状态：已接受
- 日期：2026-12-31

## 背景

功能设计 6.1 节要求门户支持 OIDC 登录（授权码流程加 PKCE，读取 `preferred_username`、`email`、`groups`，首次登录建用户、每次登录刷新组），与本地账号并存，用户名全局唯一，重名时后出现的一方被拒绝并写审计；登录方式由管理员开关，至少保留一种，关闭前检查剩下的方式里还有能登录的平台管理员，关闭后这类账号的会话立即失效；保留一个只能从管理网段登录、不受开关影响的本地应急管理员。6.2 节要求 Token 本地校验，SSO 故障不影响构建；平台按小时调用 SSO 的查询接口同步用户状态和组，SSO 提供不了查询接口时个人 Token 的最长有效期降为 30 天。6.3 节规定平台管理员组可以是 SSO 组。10.1、10.2 节把登录方式开关放在门户和 `/settings/auth`。12.3 节里 SSO 团队是否提供查询接口还没有答复。ADR 0008 把 OIDC 登录排进 0.2。技术选型指定 coreos/go-oidc 加 `golang.org/x/oauth2`，测试对接模拟 OIDC 服务。设计没有规定登录状态的保存方式、失败时的表现、开关的存储、没有查询接口时组信息的时效等细节，实现时需要定下来。

## 决定

### 协议

- **库**：`github.com/coreos/go-oidc/v3` 负责发现文档、JWKS 和 ID Token 校验，`golang.org/x/oauth2` 负责授权请求和换取令牌，代码在 `internal/auth/oidc.go`。
- **接口**：`GET /api/v1/auth/oidc/login?redirect=<门户路径>` 生成 state、nonce 和 PKCE verifier（S256），302 跳到身份提供方；`GET /api/v1/auth/oidc/callback` 是注册在身份提供方的回调地址。两个接口写进 `api/openapi.yaml`，不需要认证，响应都是 302。
- **发现文档懒加载**：第一次有人登录时才读取 `<issuer>/.well-known/openid-configuration`，成功后缓存到进程结束，失败不缓存、下次重试。服务启动不访问 SSO，SSO 故障不影响启动、Token 校验和匿名访问，只影响新的门户登录。每个发往身份提供方的请求都受 `auth.oidc.timeout` 限制。签名公钥由 go-oidc 缓存，遇到未知的 `kid` 时重新拉取。
- **ID Token 校验**：签发方等于 `auth.oidc.issuer`，受众包含 `auth.oidc.client_id`，签名用 JWKS 校验（算法取发现文档声明的，默认 RS256），过期时间按注入的时钟判断（go-oidc 的 `Config.Now`），nonce 与登录开始时生成的值按常量时间比较。用户信息只取 ID Token 里的声明，不调用 userinfo 接口。
- **登录状态不落库**：state、nonce、verifier、登录后要去的路径和开始时间编码后放进 HttpOnly Cookie `pkg_oidc`，`Path=/api/v1/auth/oidc/`，`SameSite=Lax`，有效期 10 分钟，`Secure` 跟随 `auth.secure_cookies`。回调是从身份提供方发起的跨站顶层跳转，`Strict` 的 Cookie 不会随之发送，所以这个 Cookie 用 `Lax`。Cookie 不签名：里面只有随机值，作用是把回调绑定到发起登录的浏览器，攻击者无法替受害者的浏览器设置这个 Cookie，签名不增加保护；多副本之间也因此不需要共享密钥或会话存储。回调时无论成败都先清除这个 Cookie，授权码只能用一次，重放回调地址会失败。登录后的跳转只接受以 `/` 开头、不以 `//` 或 `/\` 开头的站内路径，否则回到首页。
- **会话**：回调成功后创建与账号密码登录相同的门户会话（`pkg_session`，HttpOnly、`SameSite=Strict`、空闲过期），再 302 到登录前的页面。门户是单页应用，`Strict` 的会话 Cookie 在第一次跨站跳转里不发送也不影响，随后的接口请求是同站请求。
- **失败的表现**：回调失败时 302 到 `/login?error=<原因>`，原因是 `oidc_disabled`、`oidc_unavailable`（发现文档或令牌接口不可达、5xx）、`oidc_denied`（身份提供方返回 `error`）、`oidc_failed`（state 不符、Cookie 缺失或过期、授权码被拒、ID Token 无效、声明不可用）、`account_conflict`、`account_disabled`，登录页按当前语言显示提示。

### 用户与组

- **声明映射**：用户名取 `auth.oidc.username_claim`（默认 `preferred_username`），显示名取 `name`，邮箱取 `email`，组取 `auth.oidc.groups_claim`（默认 `groups`，接受字符串数组或单个字符串）。用户名必须符合本地账号的用户名规则，否则登录失败；不符合组名规则的组名（如 Keycloak 的 `/a/b` 全路径）被忽略并写 warn 日志。
- **建立与刷新**：首次登录建立 `source = oidc` 的用户并写 `user_create` 审计；每次登录更新显示名、邮箱、最近登录时间，并用声明里的组整体替换该用户的组。用户按用户名匹配（与设计“按用户名同步”一致），`sub` 只写进登录审计的详情，不新增字段，因此这项功能没有表结构变更。
- **重名**：已有同名本地账号时 SSO 登录被拒（`account_conflict`），审计原因 `local_account_conflict`，本地账号不受影响；已有同名 SSO 用户时管理员创建本地账号返回 409，沿用原有逻辑。
- **账号限制**：SSO 用户不能用密码登录，返回“此账号使用单点登录”；管理员不能修改 SSO 用户的组（下次登录会被覆盖，返回 400），没有重置密码操作；可以禁用，禁用后 SSO 登录被拒、会话和个人 Token 失效。
- **管理员组**：`auth.admin_group` 可以是 SSO 组名，用户下次登录带上这个组后即为平台管理员；本地账号加入同名本地组同样有效（6.1 的“组名通用”）。

### Token 与 SSO 用户状态

SSO 团队没有答复是否提供查询接口（12.3），按 6.2 的备选做法实现，并补一条组信息的时效限制：

- **个人 Token 上限**：SSO 用户的个人 Token 最长有效期为 `auth.oidc.personal_token_max`（默认 30 天），默认有效期也不超过它；本地账号仍是默认 90 天、最长 365 天。会话信息里新增 `personal_token_max_days`，门户的有效期选项按它收窄。组 Token 不受影响。
- **组信息时效**：SSO 用户的组是最近一次登录时的快照。快照超过 `auth.oidc.group_max_age`（默认 30 天）后，这个用户的门户会话和个人 Token 都被拒绝，直到他重新登录刷新快照。只靠 30 天上限时，持续活跃的门户会话可以一直创建新 Token，组信息可以无限期地旧下去；这条限制给组信息的陈旧程度设了上界。
- **本地校验**：Token 仍然完全在本地校验，SSO 故障不影响构建和发布。Token 的权限是它的范围与所有者当前（快照里的）组的交集；用户重新登录后本副本的 Token 缓存立即清空，其他副本在 30 秒缓存过期后生效。
- **查询接口的扩展点**：`auth.Directory` 接口（`Enabled`、`LookupUser`），默认实现 `NoDirectory`。接上实现（`app.Options.Directory`）后，每个副本每小时执行一次 `SyncDirectory`：查不到或已停用的 SSO 用户被禁用并删除会话，其余用户的组按查询结果替换；同时取消上面的 30 天上限和组信息时效限制。本版本没有实现具体的查询客户端，也没有相应的配置项，等 SSO 团队答复后再加。

### 登录方式开关

- **存储**：开关保存在 `setting` 表的 `auth.login_methods`（JSON：`local`、`oidc`），管理员通过 `GET`/`PUT /api/v1/settings/auth` 或门户“用户”页的“登录方式”卡片修改，门户会话和管理员的 Token 都可以调用。`GET /api/v1/system/info` 返回当前开启的方式和登录按钮上的身份提供方名称（`auth.oidc.display_name`），登录页只显示开启的方式。
- **与配置的关系**：`auth.local.enabled`、`auth.oidc.enabled` 是数据库里没有记录时的初始值，管理员保存过之后以数据库为准。`auth.oidc.enabled=false` 表示没有配置 SSO，此时不能在门户里开启单点登录；如果数据库里的记录在去掉 SSO 配置后一种方式都不剩，账号密码登录自动视为开启，避免所有人被锁在外面。配置校验要求 `auth.local.enabled` 和 `auth.oidc.enabled` 至少一个为 true，开启 SSO 时 issuer、client_id 必填，scopes 必须包含 `openid`。
- **保护条件**：至少保留一种；关闭某种方式时，剩下方式对应来源（本地或 SSO）里必须有一个状态正常、属于管理员组的用户（SSO 用户按最近一次登录的组判断），否则返回 400 并写失败审计（原因 `no_admin_left`）。
- **生效**：关闭后对应账号不能登录（密码登录返回 403），已有会话在下一次请求时失效（会话校验检查开关，各副本缓存开关 5 秒，修改所在的副本立即生效）；名下 Token 不受影响。变更写审计 `login_methods_update`，详情里有修改前后的值。
- **范围**：设计里 `/settings/auth` 还包括密码策略，本版本密码策略仍只在配置文件里（`auth.password_min_length` 等），不能在门户修改。

### 应急管理员

- `auth.emergency_admin` 指定一个本地账号，`auth.emergency_networks` 指定管理网段（CIDR，设置了应急管理员时必填）。这个账号在账号密码登录关闭时仍可用密码登录，会话也不因开关失效；但无论开关如何，它都只能从这些网段登录，否则返回 403 并写失败审计（原因 `emergency_network`）。
- 登录页在账号密码登录关闭时不显示表单，应急管理员打开 `/login?local=1` 登录。
- 来源地址取 TCP 连接的对端地址，与审计日志一致，不信任 `X-Forwarded-For`；服务在反向代理之后时，管理网段要写代理所在的网段，或让管理网段直接访问服务。

### 观测

- 指标 `pkg_logins_total{method,result}`，`method` 为 `password` 或 `oidc`，`result` 为 `success` 或 `failure`。
- 登录审计（动作 `login`）的详情里新增 `method`。SSO 登录失败的原因：`method_disabled`、`invalid_username`、`local_account_conflict`、`inactive`、`invalid_state`、`provider_error`、`invalid_token`、`provider_unavailable`；密码登录新增 `sso_account`、`method_disabled`、`emergency_network`。SSO 登录失败同时写 warn 日志，字段有 `user`、`remote`、`reason`、`error`。

### 配置项

`auth.local.enabled`（true）、`auth.oidc.enabled`（false）、`auth.oidc.issuer`、`auth.oidc.client_id`、`auth.oidc.client_secret`（密钥）、`auth.oidc.redirect_url`（空表示 `http.base_url` 加 `/api/v1/auth/oidc/callback`）、`auth.oidc.scopes`（openid、profile、email）、`auth.oidc.username_claim`（preferred_username）、`auth.oidc.groups_claim`（groups）、`auth.oidc.display_name`（SSO）、`auth.oidc.timeout`（10s）、`auth.oidc.personal_token_max`（720h）、`auth.oidc.group_max_age`（720h）、`auth.emergency_admin`（空）、`auth.emergency_networks`（空）。

### 测试

- `testkit.NewOIDCProvider` 是测试进程内的假身份提供方：提供发现文档、JWKS、授权和令牌接口，校验 client 凭证、redirect_uri 和 PKCE，用注入的时钟签发 RS256 的 ID Token，声明可配置，并能篡改声明、换签名密钥、拒绝授权、让令牌接口返回错误。`apptest.WithOIDC` 和 `Client.SSO` 用它在集成测试里走完整的跳转流程。
- 技术选型 6.1 节的“模拟 OIDC 服务”容器没有加入 `compose.yaml`：自动化测试用进程内的假身份提供方已经覆盖，本机默认仍用账号密码登录；需要在本机调试时把 `auth.oidc.*` 指向测试用的身份提供方（如公司 SSO 的测试 realm）。

## 后果

- SSO 用户至少每 30 天要登录一次门户，否则个人 Token 和会话失效；CI 应优先使用组 Token。SSO 团队提供查询接口后实现 `auth.Directory`，这两条限制随之取消。
- 用户在 SSO 被移出某个组后，平台要等到他下次登录（最长 `auth.oidc.group_max_age`）才收回对应权限；离职用户的个人 Token 最长在创建后 30 天内失效，需要立即收回时由管理员禁用账号。
- 用户按用户名匹配，SSO 里用户名被回收给另一个人时，新用户会继承旧用户的平台账号和 Token；`sub` 记录在登录审计里，可以事后核对。
- 登录状态放在浏览器 Cookie 里，用户在 10 分钟内没有完成身份提供方的登录就需要重新开始。
- 登录方式开关在各副本最多有 5 秒的生效延迟。
