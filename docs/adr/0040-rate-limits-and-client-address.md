# 0040 按来源地址限流与可信代理

- 状态：已接受
- 日期：2027-01-01

## 背景

功能设计 6.1、6.2 要求登录接口和 Token 管理接口限流、认证失败按来源地址限流；上线方案 3.4 允许多副本下按副本限流，阈值按副本数折算。原来只有按账号的锁定，没有任何按地址的限制。

服务前面是公司的负载均衡，`r.RemoteAddr` 是负载均衡的地址。原来的审计、访问日志和应急管理员的管理网段检查都直接用 `r.RemoteAddr`：在负载均衡后面，所有请求看起来来自同一个地址，如果把负载均衡的地址配进 `auth.emergency_networks`，任何人都能以应急管理员身份登录。

## 决定

**来源地址**

- 新配置 `http.trusted_proxies`：负载均衡和反向代理的地址或网段，默认空。
- 对端不在其中时，一律用对端地址，`X-Forwarded-For` 被忽略，防止伪造。
- 对端可信时，从 `X-Forwarded-For` 的最右边往左找，第一个不可信的地址就是来源地址；全部可信时取最左边的；遇到无法解析的条目就停下，用上一个可信跳。多个 `X-Forwarded-For` 头按顺序拼接。
- 解析出的地址在请求一开始放进请求上下文（`internal/clientaddr`）。限流、审计的来源地址、访问日志的 `remote` 字段和应急管理员的网段检查都用它。
- 只认 `X-Forwarded-For`，不认 `Forwarded` 和 `X-Real-IP`，负载均衡需要按标准追加 `X-Forwarded-For`。

**限流**

三种限制，都按来源地址计数，都是令牌桶：每分钟补充 N 个，最多攒 N 个。

| 限制 | 配置项 | 默认（整个服务） | 计数对象 |
| --- | --- | --- | --- |
| login | `rate_limit.login_per_minute` | 20 | `POST /api/v1/session` 的每次尝试 |
| auth_failure | `rate_limit.auth_failures_per_minute` | 30 | 认证失败：登录返回 401、403、423；管理接口的 Bearer Token 和各协议端点的 Token 无效、过期或已吊销 |
| token_api | `rate_limit.token_api_per_minute` | 60 | `/api/v1/tokens` 下的每个请求 |

- 阈值按整个服务配置，每个副本执行 `阈值 / rate_limit.replicas`，向上取整。负载均衡轮询时各副本看到的请求大致均分，合起来接近配置值。`rate_limit.replicas` 默认 1，部署时设成实际副本数。
- 地址超过 auth_failure 后，来自它的、带凭证的请求（登录和带 Token 的请求）在校验凭证之前就返回 429，不再查库。例外是本副本 30 秒内验证过的 Token（原有的 Token 缓存），这样同一个 NAT 出口后面某个配置错误的客户端不会连累其他正常的构建。匿名请求不受影响。
- 无效的会话 Cookie 不算认证失败：会话过期后浏览器仍会带着旧 Cookie，会话 ID 有 256 位，猜不出来。
- OIDC 的登录和回调不限流：回调必须带身份提供方签发的授权码和与 Cookie 绑定的 state。
- 被限流时返回 429、错误码 `rate_limited` 和 `Retry-After`（秒）。管理接口返回 JSON 错误，协议端点返回纯文本。
- 一个地址从允许变成被限流时，记一次 `pkg_rate_limit_throttled_total`、一条 warn 日志和一条 `rate_limited` 审计；之后每次拒绝只记 `pkg_rate_limit_rejections_total`。恢复后再被限流算新的一次。
- `rate_limit.exempt_networks` 列出不限流的地址，比如很多构建机共用的 NAT 出口。`rate_limit.enabled: false` 整体关闭，某个阈值设为 0 只关闭这一项。
- 内存有上限：桶补满的地址每分钟清理一次；每种限制最多记 10 万个地址，满了先清理，仍然满就随机丢弃一个。大量伪造地址的攻击只会降低限流的准确度，不会耗尽内存。计数用注入的时钟。

## 后果

- 限流状态只在本副本内存里，重启清零，副本之间不共享。攻击者最多能拿到 `阈值 × (1 + 负载不均)` 的次数，对按账号的锁定只是补充。
- 负载均衡没有配进 `http.trusted_proxies` 时，所有客户端共享负载均衡地址的额度，容易误伤。部署手册要求把它配上。
- 同一个 NAT 出口后面的用户共享额度；需要时把出口地址加进 `rate_limit.exempt_networks`。
- 新增错误码 `rate_limited`，管理接口规范和门户文案同步更新。
