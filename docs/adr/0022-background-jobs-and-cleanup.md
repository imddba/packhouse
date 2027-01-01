# 0022 后台任务、回收站过期与清理策略

- 状态：已接受
- 日期：2027-01-01

## 背景

功能设计 8.4 要求清理、回收、巡检等后台任务用数据库租约保证只有一个副本执行；5.4 规定回收站保留 7 天后物理删除；8.1 规定了清理策略的规则、保护项、流程、默认值和调度；9.5 要求随文件数量增长的工作后台分批执行并限速，下载计数在内存聚合后批量写入。已有的迁移任务（`migration_job`）和 webhook 投递各自带租约，但没有通用的定时任务框架，设计也没有规定租约表的结构、调度语义、清理策略的接口和 proxy 缓存的下载时间来源，实现时需要定下来。

## 决定

### 任务框架

- **租约表**：新增 `job_lease`（迁移 00009），每个任务一行：`owner`、`lease_until` 是租约；`requested_at` 是管理员要求的立即运行；`last_started_at`、`last_finished_at`、`last_result`（`succeeded`、`failed`、`stopped`）、`last_error`、`last_items`、`last_duration_ms`、`last_summary`（计数 JSON）、`last_report`（报告的对象键）是最近一次运行；`state` 是可续跑任务的进度。
- **抢占**：`internal/jobs.Runner` 每个任务一个循环，按 `jobs.interval`（30 秒）用注入的时钟醒来，用带条件的 `UPDATE` 抢租约：租约为空或已过期，并且任务到期。到期条件在 SQL 里判断：上次开始时间早于本周期的起点，或有人请求了运行，或上次运行被中断（`stopped`，或开始后没有结束）。影响行数为 1 才算抢到，所以同一周期只有一个副本执行一次。
- **续租与中断**：任务在每批之间调用 `Checkpoint`：保存变化的 `state`，每过租约时长的三分之一续租一次（租约默认 `jobs.lease` 2 分钟）。续租或保存时发现租约已被别的副本接管，任务以 `stopped` 结束，不再写入。进程退出时正在运行的任务记为 `stopped`，下一个副本在租约过期后从保存的 `state` 续跑。不用单独的续租协程，是为了让任务只在批次之间被打断、所有等待都走注入的时钟。
- **调度**：回收站和上传中文件的清理按间隔（`recycle.interval`，1 小时）；清理策略、审计分区、元数据导出每天在 `jobs.daily_at`（03:00）；孤儿扫描和数据巡检每周在 `jobs.weekly_day`（周日）的同一时间。时间按 `jobs.time_zone` 计算，默认 `Local`，可填 IANA 时区名，时区数据编译进二进制。新建的任务行以创建时间作为上次开始时间，所以部署后等到下一个周期才第一次运行。
- **仓库内容统计**：`repository_stats` 任务每 `jobs.stats_interval`（15 分钟）调用引擎的 `SummarizeRepositories`（ADR 0033），重算 hosted 仓库的包数、文件数和字节数，写入 `repository_stats` 并更新指标 `pkg_repository_contents`；仓库接口以 `stats` 字段返回，门户的仓库管理页显示。
- **批次**：每批最多 `jobs.batch_size`（1000）条，批之间可以用 `jobs.batch_pause`（默认 0）限速。
- **关闭**：`jobs.enabled: false` 时这个副本不跑任何后台任务，可以把后台任务固定到部分副本上。
- **观测**：指标 `pkg_job_runs_total{job,result}`、`pkg_job_duration_seconds{job}`、`pkg_job_items_total{job,kind}`、`pkg_job_last_success_timestamp_seconds{job}`、`pkg_job_backlog{job}`；日志字段 `job`、`node`。管理接口 `GET /api/v1/jobs` 列出各任务的周期、租约、下次运行时间和上次结果，`POST /api/v1/jobs/{job}/run` 请求立即运行（写审计 `job_run`），门户“后台任务”页展示并提供“立即运行”。

### 回收站与上传中文件

- **回收站过期**：`recycle` 任务把删除时间早于 `recycle.retention`（168 小时）的资产分批标记为 `purging`，先删 S3 对象，再删索引行，复用 ADR 0012 的清除状态，所以中途失败的批次下次会继续完成；卡在 `purging` 超过 `recycle.pending_max_age` 的行也一并处理。版本的全部文件都删除后删除版本行，包没有版本后删除包行，并递增修订号让元数据重新生成。S3 删除失败的文件保持不可见，任务记为失败，下次重试。回收站积压数量写入 `pkg_job_backlog`。
- **上传中文件**：`pending_uploads` 任务删除超过 `recycle.pending_max_age`（24 小时）仍是 `pending` 的资产行及其对象，删除行时再次检查状态和更新时间，不会误删刚完成的上传。

### 清理策略

- **存储**：新增 `cleanup_policy` 表，按仓库挂多条策略，规则存 JSON：`older_than_days`、`not_downloaded_days`、`keep_latest`、`release_type`（`snapshot` 或 `prerelease`）、`max_cache_bytes`、保护项 `min_keep` 与 `exclude_versions`（`path.Match` 通配）。同一条策略里设置的规则全部满足才删除。hosted 仓库支持前四种规则和保护项，proxy 仓库支持存在天数、未下载天数和容量配额，group 仓库不能挂策略。
- **流程**：策略创建时停用；修改后自动停用并清除预览时间；`POST /cleanup-policies/{id}/preview` 试算并记录预览时间，最多返回 500 条，同时给出总数和总字节；启用前必须预览过，否则返回 409。接口在 `/api/v1/repositories/{name}/cleanup-policies` 和 `/api/v1/cleanup-policies/{id}`，仓库管理员和平台管理员可以管理，增删改和启停写审计日志。
- **hosted 仓库**：按包分批读取版本统计（可见文件数、大小、最近下载时间），每个包按发布时间从新到旧排名，`keep_latest` 与 `min_keep` 按这个排名保护。未下载天数以最近下载时间和发布时间中较晚的一个计算。发布类型由格式模块判断：`format.Versions` 能力新增 `ReleaseType`，Maven 的 `-SNAPSHOT` 和时间戳快照为 `snapshot`，`alpha`、`beta`、`rc`、`milestone` 等限定符为 `prerelease`；npm 和 Go 按语义化版本的预发布部分。匹配的版本把全部可见文件移入回收站，和门户删除一样由回收站任务最终删除。
- **proxy 仓库**：缓存文件可以随时从上游重新获取，命中策略时直接删除缓存（先隐藏缓存行，再删对象，最后删行），不进回收站。这是对 8.1 “删除的文件进回收站”的偏离。容量配额先删从未下载过的，再按最近下载时间从旧到新删到不超过配额。
- **proxy 下载时间**：`proxy_entry` 新增 `last_downloaded_at` 和 `download_count`，已有行的下载时间用抓取时间填充。第一次回源写入缓存时记为一次下载；之后的缓存命中由引擎的下载记录器在内存里聚合，和 hosted 文件的下载计数一起由 `App.flushLoop` 批量写入（9.5）。所以新缓存的文件不会被当作“从未下载”立即淘汰。
- **默认策略**：proxy 仓库没有自己的策略时使用 `cleanup.proxy_default_not_downloaded_days`（180）天未下载的默认规则，不写入表，接口在策略列表里以 `default_rules` 返回；仓库挂了任何一条自己的策略后默认规则不再生效；配置为 0 时关闭。hosted 仓库没有默认策略。
- **调度**：`cleanup_policies` 任务每天执行一次，逐个仓库执行启用的策略，记录每条策略的删除数量和字节数，删除了文件时写审计 `cleanup_policy_run`。策略删除不发 webhook，审计日志和任务结果是记录。`cleanup.enabled: false` 关闭这个任务。

## 后果

- 后台任务集中在一张租约表里，新增任务只需要注册名字、周期和执行函数。
- 一个任务一次只在一个副本上运行；长时间运行的任务会占住这个副本的一个协程和一个数据库连接。
- 预览和执行都要遍历整个仓库的包或缓存行，100 万包的仓库一次预览需要数千次分批查询；预览是同步接口，超大仓库可能要等待较长时间。
- proxy 缓存的淘汰不可从回收站恢复，需要时重新回源。
- 下载时间是批量写入的，副本崩溃会丢失最近一个刷新周期的下载记录，清理策略按天计算，影响可以忽略。
