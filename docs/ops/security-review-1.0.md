# 1.0 上线前安全自查

- 日期：2027-01-01
- 范围：上线方案 4.4。按 OWASP ASVS 4.0 的 V2 认证、V3 会话、V4 访问控制、V5 输入校验与编码，以及 V12 文件与资源、V13 接口里和本平台相关的条目逐项看代码。
- 重点：CSRF（门户请求必须带 `X-Pkg-Client`）、README 渲染的 XSS、各格式适配器和上传路径的路径穿越、SSRF（ADR 0019）、Token 的存储。
- 方法：读代码、对照已有测试。发现的问题都已修复并补了测试，行为变化记在 ADR 0043。文件位置以本次提交时的代码为准。
- 后续：遗留风险中的 R2、R4、R5、R13 在 1.0 之前修复，行为变化记在 ADR 0061，下面的表格已标注。

## 结论

| 编号 | 问题 | 严重程度 | 状态 |
| --- | --- | --- | --- |
| F1 | Maven POM 属性展开没有总长度上限，一个几 KB 的 POM 可以展开成 GB 级字符串，撑爆内存 | 高 | 已修复 |
| F2 | 带路径前缀的读权限经过仓库组可以读到私有成员的全部内容 | 高 | 已修复 |
| F3 | `/repository/` 上的门户会话可以做写操作而不带 `X-Pkg-Client`（npm dist-tag 的 `text/plain` POST 可跨站发出），要求改密码的会话也能用 | 中 | 已修复 |
| F4 | 登录时整行写回账号：并发的禁用、重置密码会被覆盖，并行猜密码能绕过锁定阈值 | 中 | 已修复 |
| F5 | 单点登录的 `redirect` 参数接受 `/\t/evil.example`，浏览器去掉制表符后是协议相对地址，形成开放跳转 | 中 | 已修复 |
| F6 | Nexus 透传接受带 `;` 的路径，Jetty 把 `/..;/` 当作上一级目录，可绕过按仓库的路由 | 中 | 已修复 |
| F7 | 登录接口接受 `text/plain` 等简单请求，可被用来做登录 CSRF | 低 | 已修复 |
| F8 | Webhook 投递和 Nexus 迁移的 HTTP 客户端没有 ADR 0019 的链路本地地址限制；回源的限制也没有包含阿里云、AWS IPv6 的元数据地址 | 中 | 已修复 |
| F9 | 代理仓库的 `upstream_url` 用户信息、`http_proxy`（常带代理账号密码）、上游认证用户名返回给所有能看到仓库的人 | 中 | 已修复 |
| F10 | npm 发布时查找 `package.json` 的解压量不受限，压缩炸弹可以长时间占用 CPU | 低 | 已修复 |
| F11 | 带路径前缀的 `admin` 规则也让 `IsRepoAdmin` 成立，可以清除整个仓库的缓存、改清理策略 | 中 | 已修复 |
| F12 | 停用账号登录时不做密码校验，响应明显更快，可用来判断账号状态 | 低 | 已修复 |
| F13 | 按来源地址的限流缺失；管理接口取来源地址时没有处理负载均衡器，应急管理员的网段限制在负载均衡器后面失效 | 中 | 已修复（ADR 0040） |

## V2 认证

| 条目 | 结论 | 依据 |
| --- | --- | --- |
| 2.1 密码安全 | 通过 | 最短长度可配置（`auth.password_min_length`），`internal/auth/users.go` 校验；首次登录和管理员重置后强制改密码（`MustChangePassword`）。 |
| 2.2 防暴力破解 | 通过（修复 F4、F13） | 按账号锁定：`internal/auth/service.go` 的 `Login`，计数改为数据库原子更新（`internal/store/sqlstore/auth.go` 的 `RecordLoginFailure`、`RecordLoginSuccess`）。按来源地址限流：`internal/ratelimit`、`internal/server/ratelimit.go`，登录、认证失败、Token 管理接口各一个桶（ADR 0040）。 |
| 2.4 凭据存储 | 通过 | 密码用 argon2id，`internal/auth/password.go`（m=19 MiB、t=2，OWASP 推荐的最低参数之一），校验时用恒定时间比较。 |
| 2.5 凭据找回 | 不适用 | 没有自助找回，只能由管理员重置。 |
| 2.7/2.8 一次性凭据 | 不适用 | — |
| 2.10 服务凭据 | 见遗留风险 R6 | 上游、Nexus、Webhook 的密钥明文存在数据库。 |
| 账号枚举 | 部分通过（修复 F12） | 用户不存在、停用、密码错误都返回同一个 401，并做同样耗时的密码校验。账号被锁定时返回 `account_locked`，单点登录账号用密码登录时提示走单点登录，这两处可以枚举，属于有意的可用性取舍（R9）。 |
| 单点登录 | 通过（修复 F5） | `internal/auth/oidc.go`：state、nonce 和 PKCE（S256）都有，流程 Cookie 为 HttpOnly、SameSite=Lax、10 分钟有效；`SafeRedirect` 只接受站内路径。 |
| 应急管理员 | 通过（修复 F13） | 只允许配置的网段；来源地址改用 `clientaddr.From`，负载均衡器后面也按真实客户端地址判断（`internal/api/server.go` 的 `remoteAddr`）。 |

## V3 会话

| 条目 | 结论 | 依据 |
| --- | --- | --- |
| 3.2 会话绑定 | 通过 | 会话 ID 32 字节随机数，数据库只存 SHA-256（`internal/auth/secret.go`）。登录时新建会话，不复用旧 ID。 |
| 3.3 会话超时 | 通过（修复 R4） | 有空闲超时（`auth.session_idle`，8 小时）和绝对有效期（`auth.session_max_age`，7 天，ADR 0061）。 |
| 3.3 注销 | 通过 | `DELETE /api/v1/session` 删除服务端会话并清 Cookie；改密码、禁用账号会撤销该用户的全部会话。 |
| 3.4 Cookie 属性 | 通过（修复 R5） | `internal/api/server.go`：HttpOnly、SameSite=Strict、`auth.secure_cookies` 控制 Secure；开启 Secure 时用 `__Host-` 前缀（ADR 0061）。 |
| 3.5 Token | 通过（修复 R2） | 个人 Token 有 `pkg_` 前缀、只在创建时显示一次，数据库只存 SHA-256；不接受查询参数里的 Token；Token 可以限定仓库和动作（`internal/auth/authorizer.go` 的 `tokenAllows`），管理接口也按 Token 的范围判断（ADR 0061）。 |
| CSRF | 通过（修复 F3、F7） | `/api/v1` 下用会话的非 GET/HEAD 请求必须带 `X-Pkg-Client`（`internal/api/server.go` 第 119 行附近）；缓存清除还要求值为 `portal`（`internal/api/purge.go`）；`/repository/` 下用会话的写请求同样要求（`internal/server/server.go` 的 `sessionUsable`）。登录要求 `application/json`。会话 Cookie 是 SameSite=Strict。服务不应答 CORS 预检，跨站脚本无法加自定义头。 |

## V4 访问控制

| 条目 | 结论 | 依据 |
| --- | --- | --- |
| 4.1 服务端统一判断 | 通过 | 所有协议端点和管理接口都走 `Authorizer.Can`；管理接口的平台管理员检查是 `requireAdmin`。 |
| 4.2 对象级授权 | 通过（修复 F2、F11、R13） | 组件、资产接口按仓库判断可见性，组件详情、搜索和目录浏览还按包和文件的路径判断（修复 R13，ADR 0061），不可见时返回 404 而不是 403。仓库组成员按实际路径判断（`internal/adapter/maven/handler.go` 的 `readable`、`internal/adapter/npm/handler.go` 和 `internal/adapter/gomod/handler.go` 的 `sources`）；npm 搜索按包名过滤（`internal/adapter/npm/search.go`）。 |
| 4.3 管理功能 | 通过 | 用户、组、授权、仓库、迁移、系统设置只对平台管理员开放；缓存清除要求仓库管理员并且只接受门户会话（ADR 0012）。 |
| 命名空间保护 | 通过 | 内部命名空间只允许所属组写入（`Authorizer.namespaceWrite`），加载失败时拒绝写。 |
| 隐藏仓库 | 部分通过 | 隐藏仓库不出现在列表里，但组件 ID 是自增的，可以探测存在（R8）。 |
| Nexus 透传 | 见 R7 | 透传期间授权交给 Nexus（ADR 0014）；本平台 Token 不转发给 Nexus。 |

## V5 输入校验与编码

| 条目 | 结论 | 依据 |
| --- | --- | --- |
| 路径穿越 | 通过（修复 F6） | 所有写入经过 `engine.CleanPath`（`internal/engine/path.go`：拒绝空段、`.`、`..`、反斜杠和 NUL，限制长度），在 `internal/engine/hosted.go` 的写入入口统一调用；管理接口的浏览、删除规则也用它（`internal/api/repositories.go`）。各格式还有自己的解析：Maven `internal/adapter/maven/layout.go` 的 `Parse`，npm `internal/adapter/npm/name.go` 的 `ParseName`（按 npm 的包名规则），Go `internal/adapter/gomod/path.go` 和 `module.go`（拒绝 `.`、`..` 段）。对象存储的键是仓库桶加清理后的路径，不涉及本机文件系统。门户上传走同样的入口。透传清理后再拒绝 `;`。仓库名由 `^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$` 限制。 |
| README XSS | 通过 | `internal/pkgmeta/readme.go`：goldmark 渲染后用 bluemonday 白名单过滤，只保留排版标签、https 和站内链接、https 图片，链接加 `rel="nofollow noreferrer noopener"`；门户用严格 CSP（ADR 0041），`script-src 'self'`，没有 `unsafe-inline`。 |
| 反序列化与大小限制 | 通过（修复 F1、F10） | 管理接口 JSON 限 1 MiB 并拒绝未知字段（`internal/api/server.go` 的 `decode`）；Maven POM 属性展开限 1 MiB（`internal/adapter/maven/details.go`）；npm `package.json` 限 8 MiB，解压扫描限 1 GiB（`internal/adapter/npm/tarball.go`），详情提取限 64 MiB（`details.go`）；Go 模块 zip 和 go.mod 用 `golang.org/x/mod/zip` 的上限（`internal/adapter/gomod/publish.go`）；单个文件大小由仓库的 `max_file_size` 和全局上限控制。 |
| SSRF | 通过（修复 F8、F9） | 上游地址只能是 http/https；所有出站连接（回源、Webhook、Nexus 迁移）在拨号时按解析出的地址拒绝链路本地和云元数据地址（`internal/netguard`），DNS 重新绑定绕不过；跳转最多 5 次，https 不降级，跨主机时去掉认证头（`internal/engine/upstream.go` 的 `followRedirects`）；Webhook 不跟随跳转。内网地址允许，这是 ADR 0019 的有意取舍（R10）。 |
| 响应头 | 通过 | 包文件带 `Content-Security-Policy: sandbox` 和 `nosniff`，透传时覆盖 Nexus 的头；其余见 ADR 0041。 |
| 错误信息 | 通过 | 对外只返回 `internal/apperr` 的错误码和消息，内部错误记日志，响应只有请求 ID。 |

## 日志与审计

登录成功和失败、限流开始、Token 和授权变更、仓库配置变更、清除、迁移操作都写审计日志（`audit_log` 表和 slog），失败原因细分为 `bad_password`、`inactive`、`locked`、`changed_concurrently` 等，便于排查又不返回给客户端。日志不记录密码、Token、会话 ID。

## 遗留风险

| 编号 | 风险 | 缓解 / 后续 |
| --- | --- | --- |
| R1 | Token 校验结果缓存 30 秒（`internal/auth/service.go` 的 `tokenCacheTTL`），授权规则缓存 5 秒，都是每个副本各自缓存。撤销 Token、删除授权后，其他副本最多 30 秒或 5 秒内仍然放行。 | 可接受。紧急情况下禁用账号会同时撤销会话；需要立即生效时可以滚动重启。 |
| R2 | Token 的动作范围只约束读、写、删除：`tokenAllows` 对 `admin` 动作直接放行，管理接口的 `requireAdmin` 只看账号是否平台管理员。平台管理员创建的“只读”Token 泄露后仍能调用管理接口。 | **已修复**（ADR 0061）：`/api/v1` 上的 Token 请求按方法检查范围（写要 `write`，删除要 `delete`）；只有同时带 `write`、`delete` 且不限定仓库的 Token 才算平台管理员，仓库管理员的操作同样要求 `write` 和 `delete`（`internal/auth/authorizer.go` 的 `ActsAsAdmin`、`TokenPermitsMethod`）。 |
| R3 | 账号锁定可以被用来拒绝服务：知道用户名的人连续输错密码就能把账号锁 15 分钟。 | 按来源地址的限流降低了单个来源的速度；单点登录用户不受影响。 |
| R4 | 会话没有绝对有效期，持续活动的会话不会过期。 | **已修复**（ADR 0061）：`auth.session_max_age`（默认 7 天）限制会话从登录起的最长时间，与 8 小时空闲超时同时生效（`internal/auth/service.go` 的 `sessionExpiry`）。 |
| R5 | 会话 Cookie 没有 `__Host-` 前缀，同一父域下的其他子站可以覆盖（无法读取）它。 | **已修复**（ADR 0061）：`auth.secure_cookies` 开启时 Cookie 名为 `__Host-pkg_session`，不再接受不带前缀的旧名字（`internal/api/server.go` 的 `SessionCookieName`）。 |
| R6 | 上游认证、Nexus 账号、Webhook 密钥明文存放在数据库。 | 数据库访问已受控、备份加密；接口只返回给平台管理员且不回显密钥。后续可用配置里的主密钥加密。 |
| R7 | Nexus 透传期间授权由 Nexus 判断，本平台只做路由和头部清理。 | 透传只在迁移窗口期使用，切换完成后关闭（runbook 的迁移一节）。 |
| R8 | 组件 ID 自增，可以探测隐藏仓库或无权限仓库里组件是否存在（返回 404，不泄露内容）。 | 可接受。 |
| R9 | 锁定提示和单点登录账号提示可以用来判断账号是否存在。 | 有意的可用性取舍，公司内网服务。 |
| R10 | 回源、Webhook 允许访问内网地址，管理员可以把上游设成内网服务，用缓存内容的方式读取内网 HTTP 服务的响应。 | 只有平台管理员能配置上游和 Webhook；ADR 0019 的有意取舍。 |
| R11 | `/metrics` 不需要认证，会暴露仓库名和上游主机名。 | 部署要求在负载均衡器上只对监控网段开放（runbook 上线检查清单）。 |
| R12 | 限流状态在每个副本的内存里，阈值按副本数均分；副本重启后计数清零，负载不均时实际阈值会偏离配置值。 | ADR 0040；按账号的锁定在数据库里，不受影响。 |
| R13 | 只有路径前缀权限的用户仍能看到仓库的元数据：仓库列表、组件列表和组件详情（版本、README）不按路径过滤，只有文件内容按路径控制。 | **已修复**（ADR 0061）：组件详情、版本、搜索结果按包的路径（格式模块的 `PackagePath`）判断读权限，目录浏览按文件和目录的路径判断（`internal/api/components.go` 的 `packageAllows`、`internal/auth/authorizer.go` 的 `CanBrowse`）。仓库列表仍显示有可读部分的仓库名。 |
| R14 | 依赖漏洞不在本次自查范围内。 | 每日构建运行 `make vulncheck`（govulncheck 和 osv-scanner，ADR 0036）；上线前确认最近一次结果无高危漏洞。 |
