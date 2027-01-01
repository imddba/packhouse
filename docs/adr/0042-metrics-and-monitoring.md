# 0042 补齐指标与监控交付物

- 状态：已接受
- 日期：2027-01-01

## 背景

功能设计 8.3、9.7 和上线方案 4.5 要求 S3 和数据库延迟、熔断状态、后台任务的耗时和积压、按仓库的包数和文件数等指标，并提供 Grafana 看板和 Prometheus 告警样例。原来已有 HTTP、回源、缓存、发布、登录、后台任务和仓库统计的指标，缺 S3、数据库、熔断、就绪状态、限流和版本信息。

## 决定

**新增指标**

| 指标 | 标签 | 说明 |
| --- | --- | --- |
| `pkg_s3_request_duration_seconds` | `operation` | 每个 S3 操作的耗时；get 到响应头为止，put 包含上传请求体 |
| `pkg_s3_requests_total` | `operation`、`bucket`、`result` | `result` 为 `ok`、`not_found`、`canceled`、`error`；客户端断开造成的取消不算错误 |
| `pkg_db_query_duration_seconds` | `operation`、`table` | GORM 回调计时，`operation` 为 query、create、update、delete、row、raw，`table` 是模型的表名，原生 SQL 为 `none` |
| `pkg_db_query_errors_total` | `operation` | 失败的语句，“未找到”不算 |
| `go_sql_*` | `db_name` | client_golang 自带的连接池指标（打开、使用中、等待次数和时间） |
| `pkg_upstream_circuit_open` | `repo`、`upstream` | 抓取时读取每个上游的熔断器，失败次数达到阈值（打开或等待探测）为 1；同一仓库同一主机的多个基础地址合并 |
| `pkg_readiness` | `target` | 最近一次 `/readyz` 的结果，`database` 或 `bucket:<桶名>` |
| `pkg_rate_limit_rejections_total`、`pkg_rate_limit_throttled_total`、`pkg_rate_limit_tracked_keys` | `limit` | 见 ADR 0040 |
| `pkg_build_info` | `version`、`commit`、`go_version` | 恒为 1 |

- 标签只用仓库名、桶名、表名、操作名这类有限集合，不用路径、用户和来源地址。S3 延迟直方图不带桶，按桶的错误看计数器，控制序列数。
- 熔断器在设计 4.3 里已经实现（连续失败 3 次、暂停 60 秒、放行一个探测），这里只加观测，不改行为。
- 数据库计时只覆盖经过 GORM 的语句；迁移和少量直接用 `database/sql` 的语句不计入。

**后台任务指标的标签改名**：`pkg_job_*` 的 `job` 标签改为 `job_name`（ADR 0022 里写的是 `job`）。Prometheus 给每个抓取目标加 `job` 标签，指标自带的 `job` 会被改名为 `exported_job`，告警和看板按 `job` 过滤会全部落空。1.0 之前还没有人依赖这些指标，直接改名。日志字段仍叫 `job`。

**按仓库的包数和文件数**：已由 `repository_stats` 任务写进 `pkg_repository_contents{repo,kind}`（packages、files、bytes），只统计 hosted 仓库。它只在执行任务的那一台更新，看板和告警用 `max by (repo)` 合并。

**监控交付物**放在 `deploy/monitoring/`：抓取配置样例、28 条告警规则和 promtool 单元测试、5 个 Grafana 看板。`internal/obs` 的单元测试从注册表和各指标的描述里取出全部指标名和标签，检查告警和看板里的每个指标名、每个标签过滤条件都存在，并检查每条告警的 `runbook` 注解指向运维手册里的同名小节，避免改指标时看板和告警悄悄失效。外部指标（`up`、node_exporter、blackbox_exporter）不检查。

**证书和签名密钥到期**：服务不持有 TLS 证书（负载均衡终止 TLS），Token 和会话是随机值、只存哈希，没有签名密钥，所以不加这类指标；证书到期告警用 blackbox_exporter 的 `probe_ssl_earliest_cert_expiry`。磁盘用 node_exporter；桶容量由存储团队监控，服务只提供按仓库的字节数，告警样例对超大仓库提醒。

## 后果

- 每个数据库语句多两次回调和一次直方图观测，开销可以忽略。
- 告警阈值是样例，上线后按实际流量调整；调整指标时 `internal/obs` 的测试会同时指出需要修改的告警和看板。
