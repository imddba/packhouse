# Packhouse 运维手册

本手册面向值班和运维人员，说明日常操作、备份恢复、故障处理和告警处理。安装、配置、升级和回滚的具体步骤在部署手册 [deploy/systemd/README.md](../../deploy/systemd/README.md)，这里不重复。监控配置在 [deploy/monitoring/](../../deploy/monitoring/)。

约定：

- `packhouse` 命令以服务账号执行，配置文件是 `/etc/packhouse/packhouse.yaml`，环境变量（密钥）在 `/etc/packhouse/packhouse.env`。下文的 `packhouse ...` 都指 `runuser -u packhouse -- packhouse --config /etc/packhouse/packhouse.yaml ...`，执行前先导出 `packhouse.env` 里的变量。
- 日志在 journald：`journalctl -u packhouse -o cat`，JSON 格式，每个请求一行访问日志，带 `request_id`；字段名见 `internal/obs`。
- 所有配置项、默认值和说明用 `packhouse config-reference` 查看。运维常调的几项：

| 配置项 | 默认 | 说明 |
| --- | --- | --- |
| `database.query_timeout` | 5s | 请求路径上单条查询的超时，超时返回 503（3.2） |
| `s3.connect_timeout` | 5s | 建立到 S3 的连接的超时（3.3） |
| `s3.response_timeout` | 20s | 每次尝试发出请求后等待 S3 开始响应的时间（3.3） |
| `s3.max_attempts` | 3 | 可重试的 S3 错误的总尝试次数，含第一次（3.3） |
| `jobs.stats_interval` | 15m | 仓库统计（门户的包数、文件数和大小，`pkg_repository_contents`）的间隔；服务启动后从未统计过时立即统计一次 |
| `downloads.dir` | 空 | 额外提供下载的 `packhouse` 构建目录（4.4） |
| `monitoring.grafana_url` | 空 | 门户“管理 → 概览”链接 Grafana 看板用的地址（4.6） |

## 1. 部署、升级、回滚和扩缩容

按部署手册执行：

| 操作 | 部署手册章节 |
| --- | --- |
| 首次安装 | [3. 首次安装](../../deploy/systemd/README.md#3-首次安装) |
| 配置 | [4. 配置](../../deploy/systemd/README.md#4-配置) |
| 升级（先迁移，再逐台替换） | [5. 升级](../../deploy/systemd/README.md#5-升级) |
| 回滚（只回滚程序，不回滚数据库） | [6. 回滚](../../deploy/systemd/README.md#6-回滚) |
| 部署后检查 | [7. 部署后检查](../../deploy/systemd/README.md#7-部署后检查) |

### 1.1 上线前的安全和监控配置

部署手册之外，上线前逐项确认：

| 项 | 要求 | 原因 |
| --- | --- | --- |
| `http.base_url` | https 地址 | 下载链接、OIDC 回调都用它；https 时服务自动加 HSTS |
| `auth.secure_cookies` | `true` | 会话 Cookie 只走 https |
| `http.trusted_proxies` | 负载均衡的地址或网段 | 否则所有请求的来源地址都是负载均衡，限流会误伤所有人，审计和应急管理员的网段检查失效（ADR 0040） |
| 负载均衡 | 追加 `X-Forwarded-For`；健康检查用 `/readyz` | 来源地址；摘除不健康的副本 |
| 负载均衡 | 不对外暴露 `/metrics`，只允许 Prometheus 所在网段访问 | 指标里有仓库名和上游地址 |
| `rate_limit.replicas` | 实际副本数 | 每台执行阈值除以副本数（ADR 0040） |
| `rate_limit.exempt_networks` | 有大量构建机共用 NAT 出口时填出口地址 | 避免一台配置错误的构建机连累同一出口的其他构建 |
| `auth.emergency_admin`、`auth.emergency_networks` | 设置应急管理员和管理网段 | 见第 5 节 |
| Prometheus | 按 [prometheus.yml](../../deploy/monitoring/prometheus.yml) 抓取每台的 `/metrics`，加载 [alerts.yml](../../deploy/monitoring/alerts.yml) | 第 8 节的告警 |
| Grafana | 导入 [grafana/](../../deploy/monitoring/grafana/) 下的 5 个看板 | 总览、按仓库、代理与上游、后台任务、数据库和 S3 |

告警规则用 promtool 检查，`make lint-monitoring` 执行抓取配置检查、规则检查和规则单元测试，`make lint` 和 CI 都包含这一步；promtool 的版本由 `mise.toml` 固定。

### 1.2 扩缩容

服务不保存状态，扩容就是按部署手册在新虚拟机上安装同一版本、指向同一个数据库和 S3，然后加入负载均衡。缩容时先在负载均衡上摘除，再 `systemctl stop packhouse`。

扩缩容后同步修改：

- 每台的 `rate_limit.replicas`，逐台重启生效。
- Prometheus 的抓取目标和 node_exporter 目标。
- 数据库连接数：每台最多 `database.max_open_conns`（默认 20）个连接，总数不能超过数据库的上限。

后台任务（回收、清理、导出、巡检、迁移、webhook）用数据库租约，只有一台在执行，副本数变化不需要调整。

## 2. 备份与恢复

### 2.1 备份内容

| 内容 | 方式 | 恢复点 | 负责 |
| --- | --- | --- | --- |
| 数据库 | MySQL 主从 + 每日全量 + binlog 归档 | 5 分钟 | DBA |
| 平台元数据导出 | `metadata_export` 任务每天写到 `<bucket_prefix>meta` 桶的 `metadata/packhouse-metadata-<时间>.json.gz`，保留 30 天 | 24 小时 | 服务自动；元数据桶最好放在与 hosted 桶不同的存储集群 |
| 文件 | SeaweedFS 多副本；hosted 桶可选跨集群复制 | 不丢 | 存储团队 |
| 配置 | `/etc/packhouse/` 放进配置管理系统 | — | 运维 |

元数据导出的内容：平台设置、仓库配置、命名空间、本地组、账号（不含密码哈希）、Token 哈希、授权、webhook（不含密钥）、清理策略，以及 hosted 仓库每个包的 dist-tag、版本状态、发布人和发布时间（ADR 0024）。

每天检查导出是否成功：`PackhouseJobStale` 告警会在 `metadata_export` 超过 26 小时没有成功时触发；也可以在门户“后台任务”页或 `GET /api/v1/jobs` 看最近一次结果。

### 2.2 从数据库备份恢复（首选）

1. 在负载均衡上摘除全部副本，或 `systemctl stop packhouse`。
2. 由 DBA 恢复到目标时间点。
3. 启动一台：`systemctl start packhouse`，`check.sh` 通过。
4. 恢复点之后发布的文件在 S3 里有对象、没有索引行：对受影响的 hosted 仓库执行 `packhouse reindex --repository <名称>`，把它们补进索引（已有索引的对象会跳过）。
5. 恢复点之后的删除、撤销发布和 dist-tag 变化会丢失，需要根据审计或使用方反馈手工处理。
6. 启动其余副本，加回负载均衡。

### 2.3 只用 S3 和元数据导出重建（数据库整体丢失时）

1. 建一个空库，执行 `packhouse migrate`。
2. `packhouse bootstrap --create-buckets --admin-username <管理员>` 创建管理员（设置 `PKG_BOOTSTRAP_ADMIN_PASSWORD`）。**不要加 `--default-repositories`**：默认仓库会随下一步从导出恢复，提前建好的同名仓库会保留 bootstrap 的配置。
3. `packhouse restore-metadata --from latest --dry-run` 查看将要恢复的内容，确认导出时间是最近一次；再去掉 `--dry-run` 执行（ADR 0091）。它按导出恢复平台设置、仓库配置（含 group 成员）、命名空间、账号和组、Token（按哈希，原密钥继续有效）、授权、webhook 和清理策略，已存在的对象跳过。`--from` 也可以是 `pkg-meta` 桶里的对象键或下载到本地的 `.json.gz` 文件（比如从跨集群复制的桶里取回的旧导出）。
4. `packhouse reindex --format <格式>`（每种格式一次）或 `--repository <名称>`：扫描桶里 `<仓库名>/` 下的对象，重建包、版本和文件索引，再从最新导出恢复 dist-tag、版本状态和发布时间。
5. 按第 3 步输出的提示处理：
   - 本地账号没有密码，由管理员在门户“用户”页重置（重置后首次登录要求修改）；这期间它们的 Token 照常可用。SSO 账号下次登录时重新同步组。
   - proxy 仓库的上游凭据和 Nexus 连接密码在仓库编辑页重新填写。
   - webhook 以新的随机密钥停用恢复：填回接收方使用的密钥后启用。
   - 清理策略停用恢复：重建后下载记录从零开始，先预览再启用。
6. proxy 仓库的缓存不重建，访问时重新回源。

两条命令都是幂等的，可以中断后重新执行：`restore-metadata` 跳过已存在的对象，`reindex` 的进度保存在 `reindex` 任务里。

### 2.4 恢复演练

上线前和之后每半年在测试环境做一次，结果记在下表：

1. **数据库恢复**：记录当前包数和文件数（看板“按仓库”或 `pkg_repository_contents`），删库，按 2.2 恢复，比较数量，抽查几个包能下载、`npm view`/`mvn dependency:get` 正常。
2. **只用 S3 重建**：再删库，按 2.3 重建，比较数量，检查 npm 的 dist-tag、已撤销版本仍不可见、已清除版本号不能复用；检查 `restore-metadata` 恢复的仓库数、账号数、授权数与删库前一致，用一个已有的 CI Token 下载私有仓库的包成功，已吊销的 Token 返回 401，group 的成员顺序不变。`restore-metadata` 和 `reindex` 分别计时。
3. 记录每一步的耗时，RTO 目标 4 小时。

| 日期 | 演练 | 数据量（包 / 文件 / 字节） | 耗时 | 问题 | 执行人 |
| --- | --- | --- | --- | --- | --- |
| | 数据库恢复 | | | | |
| | 只用 S3 重建 | | | | |

## 3. 故障处理

对应功能设计 8.4 和上线方案 4.2 的故障矩阵。

### 3.1 单个副本宕机

- **影响**：无。计划内的停止（`systemctl stop`、升级）先让 `/readyz` 返回 `draining`，等 `http.drain_delay` 后再停止接收请求，正在处理的请求有 `http.shutdown_timeout` 的时间完成（ADR 0035）；意外宕机时负载均衡按健康检查摘除，期间发往这台的请求失败，客户端重试即可。它正在执行的后台任务在租约到期（`jobs.lease`、`migration.lease`，默认 2 分钟）后由其他副本接手，从断点继续。
- **判断**：`PackhouseDown` 或 `PackhouseNotReady` 告警；`systemctl status packhouse`，`journalctl -u packhouse -n 200`。
- **处理**：按日志原因处理后 `systemctl restart packhouse`；虚拟机无法恢复时按 1.2 扩容一台替代。
- **确认**：`check.sh` 通过，负载均衡显示健康。

### 3.2 数据库主库切换

- **影响**：切换完成前，所有需要数据库的请求返回 503（错误码 `unavailable`）：下载、发布、元数据请求、登录和管理接口都包括在内。1.0 没有实现功能设计 8.4 的“公开仓库的不可变文件直接从 S3 返回”（ADR 0050）。同时 `/readyz` 返回 503，负载均衡会摘除全部副本，客户端看到的可能是负载均衡自己的 502/503。连接被拒绝、重置、中断和查询超过 `database.query_timeout`（默认 5 秒）都按 503 处理，不会挂起，也不会返回 500。
- **判断**：`PackhouseNotReady`（target=database）、`PackhouseDatabaseErrors`、`PackhouseHigh5xxRatio`；`/readyz` 的 `database` 字段有错误信息；访问日志里大量 `status=503`，审计和日志里的错误码是 `unavailable`。
- **处理**：
  1. 确认 DBA 正在切换；服务不需要重启，连接池会自动重连。
  2. 数据库地址改变时（没有使用 VIP 或域名），修改 `database.dsn` 并逐台重启。
  3. 切换完成后观察 `pkg_db_query_errors_total` 归零。
- **确认**：`/readyz` 返回 200；发布一个测试包成功。恢复后不需要重启，故障注入测试要求 30 秒内恢复正常（ADR 0050）。
- 切换期间后台任务会失败，下次调度时自动重试；`PackhouseJobFailed` 可以在确认恢复后忽略。门户“管理 → 概览”列出最近一次失败的任务和审计里的失败，便于确认哪些操作需要重做。

### 3.3 SeaweedFS 单桶故障

- **影响**：只影响放在这个桶里的仓库：下载和发布返回 503（错误码 `unavailable`），`/readyz` 的这个桶报错。只有部分桶失败时 `/readyz` 仍返回 200，负载均衡不会因为一个桶摘除副本；检查过的桶全部失败（S3 整体不可用）时 `/readyz` 返回 503，副本会被全部摘除。
- **等待时间**：S3 不响应时请求不会挂起。每次尝试最多等 `s3.connect_timeout`（建立连接，默认 5 秒）加 `s3.response_timeout`（发出请求后等待响应开始，默认 20 秒），可重试的错误共尝试 `s3.max_attempts` 次（默认 3，含第一次），所以最坏约 75 秒后返回 503。客户端或负载均衡的超时比这个短时，用户看到的是客户端超时；需要更快失败时调小 `s3.response_timeout` 或 `s3.max_attempts`，但大文件上传、慢速存储上不要把响应超时调到几秒以内。连接被拒绝时立即失败，只受重试次数影响。
- **判断**：`PackhouseNotReady`（target=`bucket:<桶名>`）、`PackhouseS3Errors`（bucket 标签）；看板“数据库和 S3”的按桶错误。
- **处理**：
  1. 联系存储团队恢复这个桶。
  2. 如果负载均衡因为 `/readyz` 失败摘除了全部副本，而其他桶的仓库需要继续服务：临时把负载均衡的健康检查改为 `/healthz`，恢复后改回。
  3. 桶恢复后运行一次数据巡检（门户“后台任务”页“立即运行” `data_scrub`）；怀疑丢失对象时运行 `orphan_scan` 和按仓库 `reindex`。
- **确认**：`/readyz` 所有桶为 `ok`，`pkg_s3_requests_total{result="error"}` 不再增长。恢复后不需要重启。

### 3.4 SSO 故障

- **影响**：门户无法用 OIDC 登录，已有会话可以继续使用到过期；账号密码登录（如已开启）和应急管理员不受影响；使用 Token 的构建和发布不受影响。
- **判断**：`PackhouseLoginFailures`（method=oidc）；审计里 `login` 失败原因为 `provider_unavailable` 或 `provider_error`；日志里有 OIDC 相关的 warn。
- **处理**：
  1. 通知 SSO 团队。
  2. 需要管理操作时用应急管理员登录（第 5 节）。
  3. 不要为了登录关闭 OIDC 开关：关闭会让全部 SSO 用户的会话失效。
- **确认**：SSO 登录成功，`pkg_logins_total{method="oidc",result="success"}` 增长。

### 3.5 公网上游故障

- **影响**：已缓存的内容正常返回（过期的可变元数据在宽限期内以旧数据返回）；未缓存的内容返回 503。熔断打开后 60 秒内不再访问这个上游，之后放行一个探测请求。
- **判断**：`PackhouseUpstreamCircuitOpen`、`PackhouseUpstreamErrors`；看板“代理与上游”的熔断状态和回源结果。
- **处理**：
  1. 确认是上游还是出口网络的问题（从服务器上 `curl -I <上游地址>`，注意出口代理设置）。
  2. 出口代理故障时联系网络团队；可以按仓库临时改用镜像上游。
  3. 长时间不可用时，可以把仓库切到仅缓存模式，避免每个请求都等待超时；恢复后切回。
- **确认**：熔断关闭（`pkg_upstream_circuit_open` 为 0），缓存命中和回源成功率恢复。

## 4. 日常操作

### 4.1 重建索引和刷新包详情

- 命令行：`packhouse reindex --repository <名称>` 或 `--format <格式>`，前台执行；`--no-restore` 不从导出恢复。
- 门户“后台任务”页或 `POST /api/v1/reindex` 请求后台执行。
- 与后台任务共用租约，同一时间只有一个重建在运行。README 过滤规则调整后也用它重新渲染。

### 4.2 孤儿对象

`orphan_scan` 每周运行，报告在元数据桶 `reports/orphans/`，门户可以查看和删除。删除前会逐个重新检查索引。

### 4.3 限流排查

- 用户报告 429：访问日志和审计里找 `rate_limited`（审计的来源地址就是被限流的地址），warn 日志 `client address throttled` 带 `remote` 和 `limit`。
- 如果所有人都被限流，多半是 `http.trusted_proxies` 没有配置负载均衡，来源地址都成了负载均衡的地址。
- 同一 NAT 出口的构建机被误伤：把出口加入 `rate_limit.exempt_networks`，或找出使用错误 Token 的客户端。
- 30 秒内验证过的 Token 不受认证失败限流影响；被限流的地址上，新的 Token 和登录要等 `Retry-After` 秒。

### 4.4 分发 `packhouse` 程序

Go 用户用 `packhouse go-publish` 发布模块，程序从 `/downloads/packhouse-<os>-<arch>` 下载，不需要登录（ADR 0092）。正在运行的程序总是可以下载；其他平台的构建（Release 附带的 `packhouse-darwin-amd64`、`packhouse-darwin-arm64` 等）放进 `downloads.dir` 指定的目录，每台副本都要放，升级时与服务一起替换。放入后不用重启，`GET /api/v1/system/info` 的 `downloads` 和门户 Go 使用手册会列出它们。

### 4.5 审计日志

- 门户“管理 → 审计日志”可以按操作人、操作、仓库、结果和时间范围筛选，筛选条件在地址栏里，可以直接分享；点开一行看详情：路径、版本、失败原因和错误码、请求 ID。请求 ID 与响应头 `X-Request-Id` 和访问日志的 `request_id` 相同，用它在 journald 里找到对应的日志（ADR 0090）。
- “导出 CSV”导出当前筛选范围，最多 100000 行，边查边写；超过上限时缩小时间范围分段导出。接口是 `GET /api/v1/audit/export`，参数与列表相同。
- 审计日志按月分区，保留 `audit.retention`（默认 365 天）。

### 4.6 管理概览和组

- 门户“管理”的首页是概览（ADR 0093）：版本、提交、响应的副本、Grafana 看板链接（配置了 `monitoring.grafana_url` 时）、各存储桶用量、最近一次失败的后台任务、审计里最近的失败和待审批的命名空间申请。值班时先看这一页。
- “管理 → 用户”下方是组列表：组来自本地账号的组和 SSO 登录时身份提供方给出的组，显示成员数；点开一个组查看成员、授予这个组的权限和它拥有的命名空间，可以添加或移出本地账号（SSO 用户的组每次登录时由身份提供方覆盖，不能在这里改）。成员变更写审计 `group_member_add`、`group_member_remove`。

### 4.7 已知限制和后续事项

- `restore-metadata` 恢复的是导出时刻（每天一次）的配置，之后的变更需要人工补上；密码、上游凭据和 webhook 密钥不在导出里（2.3）。
- 限流状态在每台内存里，重启后清零。
- `pkg_repository_contents` 由执行统计任务的那一台更新，看板用 `max by (repo)` 合并；删除的仓库在那一台重启前还会出现。
- 服务没有 Token 签名密钥，也不持有 TLS 证书（Token 是随机值，只存哈希；TLS 在负载均衡终止），所以只对负载均衡的证书到期告警（`PackhouseCertificateExpiry`，需要 blackbox_exporter）。OIDC 的 `client_secret` 如有有效期，由 SSO 团队提醒更换。

## 5. 应急管理员登录

应急管理员是配置文件里 `auth.emergency_admin` 指定的本地账号，不受登录方式开关影响，只能从 `auth.emergency_networks` 里的地址登录（ADR 0013）。来源地址按 `http.trusted_proxies` 解析，负载均衡没有配置为可信代理时，这个检查看到的是负载均衡的地址。

1. 从管理网段的机器打开 `https://<门户>/login?local=1`。
2. 用离线保管的密码登录。首次登录或被重置后要求修改密码，修改后把新密码放回离线保管处。
3. 完成处置后退出登录；审计里有 `login` 记录（`method=password`）。
4. 来自其他地址的登录会被拒绝（403），审计原因 `emergency_network`。

密码丢失时，另一个平台管理员可以在门户重置；没有其他管理员时，用 `packhouse bootstrap --admin-username <应急账号> --admin-password <新密码>` 只能创建不存在的账号，已存在的账号需要 DBA 协助或临时新建一个管理员账号处理。

## 6. Nexus 迁移的切换和回滚

流程见功能设计第 11 章和 ADR 0014。每个仓库有三种迁移状态：透传（请求原样转发到 Nexus）、双读（本地没有时读 Nexus，写入进本平台）、本地。切换由平台管理员在门户仓库编辑页的“迁移”卡片或 `PUT /api/v1/repositories/{name}/migration` 完成，每次切换写审计 `repository_migration_state`，其他副本 5 秒内生效。

### 6.1 切换步骤（每个仓库）

1. **透传**：客户端地址改指 Packhouse（沿用 Nexus 域名时改 DNS），仓库设为透传，客户端配置不用改，认证仍由 Nexus 判断。观察 `pkg_nexus_requests_total` 的错误。
2. **全量导入**：门户“迁移任务”新建任务，先用 `assess` 模式评估文件数和容量，再执行导入。检查报告里的失败和冲突。
3. **通知使用方**：在门户创建 Token 并替换客户端配置里的 Nexus 凭证（Nexus 的密码和 Token 不迁移）。
4. **增量导入**：按时间窗口导入全量之后的新文件。
5. **双读**（hosted 仓库）：新发布进本平台，本地没有的读 Nexus。观察 `pkg_nexus_requests_total{mode="dual_read"}` 逐步下降。
6. **最后一次增量导入**，确认双读命中 Nexus 的请求接近 0。
7. **本地**：不再访问 Nexus。Nexus 来源配置保留，便于回滚。

切换在工作日白天进行，提前一周通知使用方。

### 6.2 回滚

- 任何阶段都可以切回透传，立即生效。
- 双读和本地阶段新发布的版本只在本平台，不在 Nexus 上；回滚前从审计（`upload`、发布）和 `pkg_publishes_total` 找出这些版本，在 Nexus 上补发，或通知使用方重新发布。
- 迁移任务可以取消和恢复；失败的任务修复原因后恢复，从断点继续。

## 7. 常用指标

| 指标 | 说明 |
| --- | --- |
| `pkg_http_requests_total`、`pkg_http_request_duration_seconds` | 按仓库、格式、状态类别、路由类别的请求量和延迟（下载的延迟包含传输时间） |
| `pkg_readiness` | 最近一次 `/readyz` 各检查项的结果 |
| `pkg_proxy_cache_results_total`、`pkg_upstream_fetches_total`、`pkg_upstream_circuit_open` | 缓存、回源和熔断 |
| `pkg_db_query_duration_seconds`、`pkg_db_query_errors_total`、`go_sql_*` | 数据库语句延迟、错误和连接池 |
| `pkg_s3_request_duration_seconds`、`pkg_s3_requests_total` | S3 操作延迟和结果（按桶） |
| `pkg_job_*` | 后台任务的运行结果、耗时、处理量、上次成功时间和积压（标签 `job_name`） |
| `pkg_repository_contents` | hosted 仓库的包数、文件数和字节数 |
| `pkg_rate_limit_*` | 限流拒绝次数、开始限流的地址数和内存里的地址数 |
| `pkg_build_info` | 每台运行的版本 |

## 8. 告警处理

每条告警的 `runbook` 注解指向这里的同名小节。阈值是建议值，按实际流量调整。

### PackhouseDown

- **含义**：Prometheus 抓不到某台的 `/metrics`：进程退出、虚拟机宕机或网络不通。
- **处理**：按 3.1 处理。只有一台时服务整体不可用，优先恢复。

### PackhouseNotReady

- **含义**：某台的 `/readyz` 检查失败，`target` 标签指出是数据库还是某个桶。负载均衡会摘除这台。
- **处理**：`target=database` 按 3.2；`target=bucket:<桶名>` 按 3.3。只有一台报错时检查这台到数据库或 S3 的网络和凭据。

### PackhouseHigh5xxRatio

- **含义**：15 分钟内超过 1% 的请求返回 5xx，按 99.9% 的可用性目标会很快用完错误预算。
- **处理**：看板“总览”按路由类别和仓库找出来源；日志里 `status>=500` 的请求带 `request_id` 和错误。常见原因是数据库或 S3 故障（看 `PackhouseDatabaseErrors`、`PackhouseS3Errors`），或上游故障导致未缓存内容返回 503。

### PackhouseVeryHigh5xxRatio

- **含义**：5 分钟内超过 5% 的请求返回 5xx，服务大面积故障。
- **处理**：同上，优先确认数据库、S3 和最近的发布或配置变更；刚升级过时考虑按部署手册回滚。

### PackhouseRepository5xxRatio

- **含义**：某个仓库超过 5% 的请求返回 5xx，其他仓库可能正常。
- **处理**：proxy 或 group 仓库多半是上游故障（看 `PackhouseUpstreamCircuitOpen`）；hosted 仓库看它所在的桶（`PackhouseS3Errors`）；透传中的仓库看 Nexus（`PackhouseNexusErrors`）。

### PackhouseAPIHighLatency

- **含义**：管理接口的 P99 延迟超过 2 秒。
- **处理**：看板“数据库和 S3”看慢语句和连接池；搜索和包详情接口最容易变慢，确认全文索引已启用（ADR 0033）。

### PackhouseRepositoryHighLatency

- **含义**：某个仓库的 P99 请求时间超过 10 秒。请求时间包含文件传输，大文件仓库可能天然偏高，需要按仓库调整阈值。
- **处理**：proxy 仓库检查上游延迟和回源失败；hosted 仓库检查 S3 延迟（`PackhouseS3Slow`）和数据库；也可能是客户端网络慢。

### PackhouseRestarting

- **含义**：某台 30 分钟内重启超过 2 次，可能在崩溃循环。
- **处理**：`journalctl -u packhouse` 看退出前的日志（panic、内存不足、配置错误、表结构版本过旧）。内存不足时检查是否有异常大的上传或元数据。

### PackhouseUpstreamCircuitOpen

- **含义**：某个 proxy 仓库对某个上游连续失败，熔断打开超过 5 分钟；期间未缓存的内容返回 503。
- **处理**：按 3.5 处理。

### PackhouseUpstreamErrors

- **含义**：某个仓库超过 20% 的回源请求失败，熔断可能在开关之间反复。
- **处理**：按 3.5 处理；检查上游认证是否过期（上游返回 401/403 时按非服务器错误处理，不会触发熔断，但会表现为 404 或错误）。

### PackhouseNexusErrors

- **含义**：透传或双读中的仓库访问 Nexus 失败。
- **处理**：检查 Nexus 是否在线、Nexus 来源配置里的地址和只读账号；Nexus 长时间不可用且导入已完成时，可以提前切到本地（第 6 节）。

### PackhouseJobFailed

- **含义**：某个后台任务在最近一小时失败。
- **处理**：门户“后台任务”页或 `GET /api/v1/jobs` 看错误，日志按 `job` 字段过滤。数据库或 S3 短暂故障引起的失败会在下个周期重试；持续失败时按错误处理，可以在修复后“立即运行”。

### PackhouseJobStale

- **含义**：某个后台任务太久没有成功：回收和暂存清理 3 小时、统计 1 小时、每日任务 26 小时、每周任务 8 天。也可能是所有副本都设置了 `jobs.enabled: false`。
- **处理**：确认至少一台开启了后台任务；看任务的最近结果和租约（可能被一台已宕机的副本持有，租约到期后会被接手）。`metadata_export` 停止会让 2.3 的恢复点变旧，优先处理。

### PackhouseRecycleBacklog

- **含义**：回收任务结束时仍有过期文件没删完，持续 3 小时以上。
- **处理**：通常是 S3 删除失败（看 `PackhouseS3Errors` 和回收任务日志）或一次删除量太大；可以调大 `jobs.batch_size` 或手工多运行几次。回收站积压只占用存储，不影响服务。

### PackhouseJobBacklog

- **含义**：回收以外的后台任务长时间留有大量待处理项。
- **处理**：看是哪个任务（`job_name`），检查它的每批耗时和错误；考虑调整 `jobs.batch_size`、`jobs.batch_pause`。

### PackhouseScrubMismatch

- **含义**：数据巡检发现文件的 SHA-256 与索引不一致，文件可能损坏或被篡改。
- **处理**：报告在元数据桶 `reports/scrub/`。逐个确认：从存储团队的副本或跨集群复制恢复对象；无法恢复时联系发布者重新发布（需要先立即清除原文件）。同时检查存储集群健康和访问日志，排除未授权写入。

### PackhouseWebhookDeliveriesFailing

- **含义**：有 webhook 投递在重试到上限后放弃。
- **处理**：门户“Webhook”页看投递历史和响应码，联系接收方；修复后可以重新订阅或手工补偿。

### PackhouseMigrationJobFailed

- **含义**：Nexus 迁移任务失败。
- **处理**：门户“迁移任务”看错误和明细；修复（Nexus 连通、凭据、磁盘）后恢复任务，从断点继续。

### PackhouseDatabaseErrors

- **含义**：某台每秒有大量失败的数据库语句（不含“未找到”）。
- **处理**：按 3.2 处理；只有一台报错时检查这台到数据库的网络和连接数限制。日志里有具体错误。

### PackhouseDatabaseSlow

- **含义**：数据库语句 P99 超过 500 毫秒。
- **处理**：看板“数据库和 S3”的“最慢的表”；让 DBA 看慢查询日志和执行计划；检查后台任务是否在高峰期运行大批量操作（调大 `jobs.batch_pause`）。

### PackhouseDatabasePoolSaturated

- **含义**：请求在等数据库连接，连接池不够或语句太慢。
- **处理**：先排除慢查询；确认数据库连接上限后调大 `database.max_open_conns` 并逐台重启。

### PackhouseS3Errors

- **含义**：某个桶的 S3 操作持续失败。
- **处理**：按 3.3 处理。检查凭据是否过期或被改、桶是否存在、存储集群是否健康。

### PackhouseS3Slow

- **含义**：S3 读取（get、head）的 P99 超过 2 秒。
- **处理**：联系存储团队；看是否集中在某个桶。

### PackhouseRepositoryLarge

- **含义**：某个 hosted 仓库超过 500 GB（样例阈值），用来提醒检查桶的容量。服务本身不知道桶的配额，桶的实际容量由存储团队的监控负责。
- **处理**：与存储团队确认容量；考虑为快照仓库配置清理策略（门户“清理策略”）。

### PackhouseDiskSpaceLow

- **含义**：服务器文件系统可用空间低于 10%（需要 node_exporter）。服务本身不在本机存文件，主要是日志和临时文件。
- **处理**：`journalctl --vacuum-size=` 清理日志，检查 `/tmp` 和部署目录里的旧版本。

### PackhouseRateLimiting

- **含义**：持续有请求被限流，`limit` 标签指出是登录、认证失败还是 Token 管理。
- **处理**：按 4.3 排查。来自单个外部地址的持续认证失败可能是撞库或泄露 Token 的扫描，审计 `rate_limited` 里有地址，必要时在负载均衡上封禁。

### PackhouseLoginFailures

- **含义**：大量登录失败。`method=oidc` 多半是 SSO 故障或配置错误；`method=password` 可能是撞库。
- **处理**：OIDC 按 3.4；密码登录看审计里 `login` 失败的账号和来源地址，被锁定的账号 15 分钟后自动解锁，管理员也可以重置密码解锁。

### PackhouseCertificateExpiry

- **含义**：负载均衡上的 TLS 证书 21 天内到期（需要 blackbox_exporter 探测 https 地址）。
- **处理**：通知负载均衡的负责人更换证书。
