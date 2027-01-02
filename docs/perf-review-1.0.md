# 1.0 性能设计评审

本文是发布计划 4.1 要求的性能设计评审：逐条列出五类请求路径（下载、元数据、发布、浏览、搜索）上的数据库查询和它们用到的索引，检查包级元数据、后台任务和下载计数是否符合功能设计第 9 章，记录评审中发现并修复的瓶颈和仍然存在的限制。1.0 不做压测（计划 4.1），规模上的保证靠执行计划检查，见第 6 节。

表里的查询和索引来自执行计划检查的输出（`make test-plans` 的 `plan | 场景 | 索引 | 读取行数 | SQL` 日志），数据集是第 6 节的 5 万个包、10 万个文件、4 万条代理缓存。“读取行数”是 `EXPLAIN ANALYZE` 里大表（package、version、asset、version_details、directory、proxy_entry）单个节点读取的最多行数。

## 1. 结论

| 路径 | 每次请求的查询 | 是否随仓库规模增长 | 结论 |
| --- | --- | --- | --- |
| 下载，hosted | 1 次点查 | 不增长 | 符合 9.3 |
| 下载，proxy 命中 | 1 次点查 | 不增长 | 符合 9.3 |
| 下载，proxy 回源 | 点查、取租约、写条目、释放租约，共 4～5 条 | 不增长 | 符合 9.5 |
| 下载，group | 内部优先判断 1～2 次点查，加上成员的点查 | 不增长 | 符合 9.3 |
| 包级元数据，hosted | 包点查 + 这个包的可见版本 | 只随这个包的版本数增长 | 没有按修订号缓存，见 4.1 |
| 包级元数据，proxy | 缓存条目点查 | 不增长 | 符合 9.3 |
| 发布 | 约 20 条，全部是点查或单行写 | 不增长 | 符合 9.5，条数偏多，见 4.4 |
| 目录浏览 | 目录表和 asset 各一条游标分页查询 | 只随这一页的条目数增长 | 符合 9.4；proxy 目录在 MySQL 上例外，见 4.2 |
| 搜索 | 候选查询 + 取详情 | 前缀和精确匹配不增长；包含匹配随命中数增长 | 见 4.3 |
| 组件页、版本列表、版本页 | 包摘要、版本键、版本详情各一条 | 只随这个包的版本数增长 | 版本在内存里排序，见 4.5 |

所有请求路径上的查询都走索引。评审修复了两处会随仓库规模增长的查询（第 3 节），另有几处限制留到 1.0 以后（第 4 节）。

## 2. 各路径的查询

三种格式走同一个引擎和同一套数据访问层，下表的查询三种格式都一样；格式之间的差别单独列出。索引名在 PostgreSQL 和 MySQL 上相同，MySQL 的主键显示为 `PRIMARY`。

### 2.1 认证（所有需要登录的请求共用）

| 查询 | 索引 | 备注 |
| --- | --- | --- |
| `token WHERE hash = ?` | `uq_token_hash` | 结果在进程内缓存 30 秒 |
| `UPDATE token SET last_used_at` | `token_pkey` | 每个 Token 每小时最多写一次 |
| `session WHERE id = ?` | `session_pkey` | 门户请求 |
| `user_account WHERE id = ?` | `user_account_pkey` | |
| `user_group WHERE user_id IN (?)` | `pk_user_group` | |
| `repository ORDER BY name`、`repository_member ... JOIN repository` | `uq_repository_name`、`ix_repository_member_member` | 仓库配置在进程内缓存 5 秒，小表 |
| `namespace WHERE status = ?` | `uq_namespace_format_prefix` | 命名空间登记全量缓存，小表 |

匿名读取不产生认证查询。

### 2.2 下载

| 场景 | 查询 | 索引 | 读取行数 |
| --- | --- | --- | --- |
| hosted 文件 | `asset WHERE repository_id = ? AND path_hash = ?` | `uq_asset_repository_path` | 1 |
| proxy 命中 | `proxy_entry WHERE repository_id = ? AND path_hash = ?` | `uq_proxy_entry_repository_path` | 1 |
| proxy 回源 | 上面的点查；`UPDATE proxy_entry SET lease_owner ...`；`INSERT INTO proxy_entry ...`（两条，先占位再写结果）；释放租约 | `uq_proxy_entry_repository_path` | 1 |
| group 里的 hosted 文件（npm） | `package WHERE repository_id = ? AND name = ?`（内部优先判断）；可见版本；`asset` 点查 | `uq_package_repository_name`、`uq_version_package_version`、`ix_asset_version`、`uq_asset_repository_path` | 1 |
| group 里的 hosted 文件（Maven、Go） | `asset` 点查 | `uq_asset_repository_path` | 1 |
| group 里的 proxy 文件 | hosted 成员的 `package`、`asset` 点查（未命中），然后 `proxy_entry` 点查 | 同上 | 1 |

下载次数不在请求路径上写数据库，见 5.2。

### 2.3 包级元数据

| 格式和场景 | 查询 | 索引 | 读取行数 |
| --- | --- | --- | --- |
| npm 包文档、Maven `maven-metadata.xml`，hosted | `package WHERE repository_id = ? AND name = ?`；`version v WHERE v.package_id = ? AND v.status <> 'purged' AND EXISTS (SELECT 1 FROM asset a WHERE a.version_id = v.id AND a.status = 'visible')` | `uq_package_repository_name`；`uq_version_package_version` + `ix_asset_version` | 这个包的版本数 |
| Go `@v/list`，hosted | `asset WHERE repository_id = ? AND parent_hash = ? AND status = ? ORDER BY name LIMIT 20000` | `ix_asset_parent` | 这个模块的文件数，上限 2 万 |
| proxy（三种格式） | `proxy_entry` 点查；过期时走回源的租约和写入 | `uq_proxy_entry_repository_path` | 1 |
| group，npm | 每个成员一次上面的查询，合并在内存里做 | 同上 | 各成员这个包的版本数 |
| group，Maven、Go | 合并结果作为 group 自己的缓存条目存在 `proxy_entry` 里，命中时一次点查；过期时重新读各成员 | `uq_proxy_entry_repository_path`、`ix_asset_parent`（Go）、`uq_package_repository_name`（Maven） | 1 |

包级元数据的查询范围是一个包（或一个模块目录），与仓库里有多少个包无关，这一点符合 9.3。生成结果没有按修订号缓存，见 4.1。

### 2.4 发布

一次发布（hosted 直接发布或门户经 group 上传）的语句，PostgreSQL 上 npm 21 条、Maven 和 Go 18～19 条，MySQL 上多 1～3 条：

| 步骤 | 查询 | 索引 |
| --- | --- | --- |
| 找包 | `package WHERE repository_id = ? AND name = ?` | `uq_package_repository_name` |
| 路径冲突检查 | `asset WHERE repository_id = ? AND path_hash = ?` | `uq_asset_repository_path` |
| 写文件记录 | `INSERT INTO asset`，之后 `UPDATE asset ... WHERE id = ?` | `pk_asset` |
| 包和版本 | `INSERT INTO package ... ON CONFLICT`、`INSERT INTO version ... ON CONFLICT`、`SELECT status FROM version WHERE id = ?` | `uq_package_repository_name`、`uq_version_package_version`、`version_pkey` |
| 目录 | 每一级父目录一条 `INSERT INTO directory ... ON CONFLICT DO NOTHING` | `pk_directory` |
| 包详情 | `INSERT INTO version_details ... ON CONFLICT`、`UPDATE package SET metadata = ?, revision = revision + 1 WHERE id = ? AND revision = ?` | `version_details_pkey`、`package_pkey` |
| 事件 | `webhook ORDER BY id`（小表）、`INSERT INTO audit_log` | |
| npm 额外 | 重新读可见版本以更新 dist-tags | `uq_version_package_version` + `ix_asset_version` |

全部是点查或单行写，没有仓库级的锁和仓库级的重算，同一个包的并发发布由唯一约束和包这一行的修订号串行化（多副本的并发发布测试验证了只有一个成功，见 ADR 0050）。

### 2.5 浏览

| 场景 | 查询 | 索引 | 读取行数 |
| --- | --- | --- | --- |
| hosted 目录 | `directory WHERE repository_id = ? AND parent_hash = ? AND name > ? ORDER BY name LIMIT ?`；`asset WHERE repository_id = ? AND parent_hash = ? AND status = ? AND name > ? ORDER BY name LIMIT ?` | `ix_directory_parent`、`ix_asset_parent` | 一页（101） |
| hosted 目录下一页 | 同上，游标从上一页最后一个名字开始 | 同上 | 一页 |
| proxy 目录 | `proxy_entry WHERE repository_id = ? AND path > ? AND fetched_at IS NOT NULL AND path >= ? AND path < ? ORDER BY path LIMIT ?` | PostgreSQL：`ix_proxy_entry_path_order`；MySQL：`PRIMARY` 上按仓库的范围 | PostgreSQL 一页；MySQL 这个目录下的全部条目，见 4.2 |
| 组件页 | 包摘要（`package` + `repository` + 最新版本的 `version_details`）；`version` 键；最新版本的 `version_details` | `package_pkey`、`repository_pkey`、`uq_version_package_version`、`ix_asset_version`、`version_details_pkey` | 1 |
| 版本列表 | 同上，加上一页版本的文件数、大小和下载数（`asset` 按 `version_id` 聚合） | 加 `ix_asset_version`、`version_pkey` | 这一页的版本 |
| 版本页 | 同上，加 `asset WHERE version_id = ? AND status = ? ORDER BY path LIMIT ?` | `ix_asset_version` | 这个版本的文件 |

### 2.6 搜索

搜索分两步：先在 `package` 上选出一页候选（`s.id, s.updated_at, s.download_count, s.rnk`），再按主键取这一页的详情。

| 场景 | 候选查询用到的索引 | 读取行数 |
| --- | --- | --- |
| 按名字（精确或前缀） | PostgreSQL：`ix_package_name_trgm`（GIN，pg_trgm）；MySQL：`ft_package_name`（ngram 全文索引）；可见文件判断用 `ix_asset_package` | 命中数 |
| 在 group 里按名字 | 同上，加成员仓库的条件 | 命中数 |
| 包含匹配（`pkg-1` 命中几万个包） | PostgreSQL：`package_pkey` 全部命中行；MySQL：`ft_package_name` | 全部命中，见 4.3 |
| 无关键字，按最近更新 | `ix_package_updated` + `ix_asset_package`；ADR 0113 起按仓库拆分支，用 `ix_package_repository_updated` | 一页（51）；0113 起每个仓库一页 |
| 无关键字，按下载数 | `ix_package_downloads` + `ix_asset_package`；ADR 0113 起用 `ix_package_repository_downloads` | 一页；0113 起每个仓库一页 |
| 按校验和 | `ix_asset_sha256`、`ix_asset_sha1`（MySQL 上是两者的 index merge union）+ `package_pkey` | 1 |
| 取详情 | `package_pkey`、`repository_pkey`、`uq_version_package_version`、`version_details_pkey` | 一页 |

## 3. 评审中修复的问题

### 3.1 proxy 目录浏览读全部缓存条目

`ListProxyEntries` 原来用 `path LIKE 'dir/%'` 过滤，再 `ORDER BY path LIMIT`。`proxy_entry` 上只有 `(repository_id, path_hash)` 的唯一索引，两种数据库都要读出这个仓库的全部缓存条目再排序：4 万条缓存时一次浏览读 4 万行，随缓存规模线性增长。

- 查询改成范围条件 `path >= 'dir/' AND path < 'dir0'`（`0` 是 `/` 的下一个字符），`LIKE` 的转义函数随之删除。
- PostgreSQL 新增索引 `ix_proxy_entry_path_order (repository_id, path)`（迁移 00010）。`path` 列是 `COLLATE "C"`，索引顺序就是查询的排序顺序，浏览一页只读一页。
- MySQL 的 `path` 是 `VARCHAR(1024) utf8mb4`，超过 InnoDB 索引键的 3072 字节上限，只能建前缀索引，而前缀索引不能提供排序，所以 MySQL 的 00010 是空迁移。MySQL 上读取的是这个目录下的条目（原来是整个仓库），仍随目录大小增长，见 4.2。

### 3.2 MySQL 上无关键字的搜索读全部可见文件

无关键字的搜索（门户搜索页的默认列表）按 `updated_at` 或 `download_count` 取一页，条件里有“至少一个可见文件”的 `EXISTS` 子查询。MySQL 8.4 把它改写成半连接并物化，先读出全部可见文件（10 万行）再连接。PostgreSQL 没有这个问题。

修复是在 MySQL 上给子查询加 `/*+ NO_SEMIJOIN() */` 优化器提示，让它按 `ix_package_updated` 的顺序逐个判断，读到一页为止。PostgreSQL 上不加。

### 3.3 数据库和 S3 不可用时的响应

故障注入测试（ADR 0050）发现的问题，也影响请求路径的耗时：

- 数据库连不上时请求返回 500，现在返回 503。
- S3 不响应时下载要等 3 分钟（每次 60 秒响应超时，重试 3 次）。新增 `s3.connect_timeout`（默认 5 秒）、`s3.response_timeout`（默认 20 秒）和 `s3.max_attempts`（默认 3），默认配置下最坏约 1 分钟，可按部署环境调小。

## 4. 仍然存在的限制

### 4.1 包级元数据和文件记录没有进程内缓存

功能设计 9.3 要求包级元数据按包加修订号缓存（进程内一份，大的另存 S3），热点文件的文件记录在进程内秒级缓存。1.0 都没有实现：

- 每次请求 npm 包文档、`maven-metadata.xml`、`@v/list` 都用两条带索引的查询重新生成，ETag 是生成结果的 SHA-1。查询范围只是一个包，与仓库规模无关；成本随这个包的版本数增长，版本数由清理策略的保留版本数控制。
- 每次下载做一次点查。

在 1.0 的规模下，两条带索引的查询和一次点查远低于 9.1 的目标（P99 50 毫秒和 20 毫秒）。缓存涉及多副本之间的失效，放到有压测数据以后再做，ADR 0051 记录了这一偏离。

### 4.2 MySQL 上的 proxy 目录浏览

见 3.1。MySQL 上浏览 proxy 目录读这个目录下的全部条目再排序。npm 和 Go 的 proxy 仓库每个包一个顶层目录，顶层目录的条目数等于缓存过的包数，这是最大的一种情况。要彻底解决需要一个短的排序列（比如 `path` 的前 255 个字符），或者像 hosted 一样维护目录表，留到以后。执行计划检查对这个场景在 MySQL 上豁免读取行数的上限。

### 4.3 包含匹配的搜索读全部命中

搜索结果要按匹配程度（精确 > 前缀 > 包含）排序再分页，排序依据不在索引里，所以包含匹配要读出全部命中的包。索引保证只读命中的行，不读不相关的行：关键字越短、命中越多越慢。`pkg-1` 在 5 万个 `pkg-N` 里命中 1 万多个，PostgreSQL 上这条查询读约 10 万行。9.4 要求“结果数有上限”，目前没有对候选数设上限。执行计划检查豁免了这个场景的读取行数上限（两种数据库），索引本身仍然检查。

### 4.4 发布的语句条数

一次发布约 20 条语句，其中目录写入随路径深度增加（Maven 的 groupId 一级一条）。全部是点查或单行写，在一个事务里，不随仓库规模增长。可以合并目录的批量插入和几次回读，但收益需要压测数据证明，1.0 不改。

### 4.5 版本在内存里排序

组件页和版本列表先读出这个包全部版本的键（ID、版本号、状态、发布时间，不含元数据），按格式的版本顺序在内存里排序，再取一页去查详情。成本只随这个包的版本数增长，一万个版本约几百 KB，1.0 保留。要去掉排序需要在 version 上存一个可排序的版本键，各格式的版本规则不同，留到以后。

### 4.6 搜索结果的“最新版本”和组件页不一致

搜索结果显示的最新版本是最近发布的版本，组件页显示的是格式规定的最新版本（npm 的 `latest` dist-tag，Maven 和 Go 按版本顺序最大的版本）。补发旧版本的补丁、或者 dist-tag 指向旧版本时，两处会不一样。修复需要在 package 上维护 `latest_version`（发布、删除、改 dist-tag 时更新），涉及表结构和三种格式的发布流程，留到 1.0 以后。

已按 ADR 0080 修复：`package_latest` 表记录最新版本和计算时的修订号，修订号变化后由读取方和 `latest_versions` 任务按格式规则重新计算，搜索和组件页同源。

### 4.7 清理预览是同步的全量扫描

管理员在门户里预览清理策略时，请求里同步地按批扫描策略范围内的全部文件（每批 `jobs.batch_size` 行，结果条数有上限并标记截断）。只有管理员能触发，扫描走主键游标，不阻塞其他请求，但大仓库上预览可能接近请求超时。以后改成后台任务生成预览结果。

已按 ADR 0082 修复：预览由按需后台任务 `cleanup_preview` 执行，结果存在 `cleanup_preview` 表里，门户轮询进度；同步接口保留但已标记废弃。

### 4.8 跨副本的缓存延迟

多副本测试（ADR 0050）确认了两处延迟：吊销的 Token 在其他副本上最多还能用 30 秒（Token 缓存），仓库配置的修改最多 5 秒后在其他副本生效。这是 9.3 “秒级刷新”的设计取舍，写进运维文档。

## 5. 包级元数据、后台任务和下载计数

### 5.1 包级元数据

- hosted 的 npm 包文档和 `maven-metadata.xml` 由 `package` 和这个包的 `version` 行生成（2.3），Go 的 `@v/list` 由模块 `@v` 目录下的文件生成，读取上限 2 万个文件（`versionScanLimit`）。都不会读其他包。
- proxy 仓库不把上游的版本写进数据库，上游文档原样存 S3，数据库每个路径一行缓存条目。
- group 仓库里 Maven 和 Go 的合并结果作为 group 自己的缓存条目保存，成员变化或过期后重新合并；npm 的合并每次在内存里做。
- 仓库级元数据（RubyGems `/versions`、PyPI `/simple/`）不在 1.0 的格式范围内。

### 5.2 下载计数

- 下载时只在进程内的 map 里按文件加一（`engine.DownloadRecorder`），不写数据库。
- 每分钟（`downloadFlushInterval`）批量写入一次：`asset`、`package`（hosted）或 `proxy_entry`（proxy）的 `download_count` 和 `last_downloaded_at`，每批一个事务；写入失败时计数放回 map，下次再写。
- 平滑退出时最后写一次；副本异常退出会丢失最多一分钟的计数，与 9.5 一致。

### 5.3 后台任务

- 回收、清理、孤儿扫描、巡检、统计都按主键游标分批，每批 `jobs.batch_size`（默认 1000）行一个事务，批之间可以用 `jobs.batch_pause` 限速，每日任务在 `jobs.daily_at` 开始。
- 每个任务在集群里同时只有一个副本运行，靠 `job_lease` 表的租约协调；副本退出后其他副本在租约过期后接手并从保存的游标续跑。多副本测试验证了互斥和接手（ADR 0050）。
- Nexus 迁移任务和 Webhook 投递同样按租约只在一个副本上运行。
- 仓库统计（包数、文件数、容量）由 `jobs.stats_interval`（默认 15 分钟）的任务汇总，门户不做实时计数。

## 6. 执行计划检查

执行计划检查是格式契约测试的一部分（`internal/testkit/formattest/plans.go`），每种格式的 `contract_integration_test.go` 里有一个 `TestQueryPlans`，新增格式照做（见 `docs/adding-a-format.md`）。

- **数据**：测试先用批量插入（每批 500 行）生成 5 万个包、5 万个版本、10 万个文件、5 万条包详情、对应的目录和一个 4 万条的代理缓存目录，再 `ANALYZE`，PostgreSQL 约 1 分钟，MySQL 约 2～3 分钟。
- **采集**：测试通过 `apptest` 启动完整的服务，在数据访问层挂一个查询回调（`sqlstore.QueryTrace`），然后用真实的 HTTP 请求跑一遍场景列表（`planScenarios`）：发布、门户上传、下载（hosted、proxy 回源和命中、group）、元数据（hosted、proxy、group）、浏览（根目录、大目录、下一页、proxy 目录、组件页、版本列表、版本页）、搜索（名字、group 内、包含匹配、无关键字的两种排序、校验和）。每个场景采集到的语句逐条检查。新增的请求路径只要在场景列表里加一项。
- **检查一：执行计划**。PostgreSQL 在回滚的事务里 `SET LOCAL enable_seqscan = off` 后 `EXPLAIN (FORMAT JSON)`，大表上出现 Seq Scan，或者不在 `LIMIT` 下、没有索引条件的全索引扫描，都算失败；MySQL 用 `EXPLAIN FORMAT=JSON`，大表上 `ALL` 或 `index` 访问且估计读取 1000 行以上算失败。
- **检查二：实际读取行数**。对 SELECT 执行 `EXPLAIN ANALYZE`，大表的任一节点实际读取超过 1000 行算失败。这一项抓住了优化器估计正确、但索引用得不对的情况（3.1、3.2 就是这样发现的）。
- **自检**：正式检查前先对一条故意的全表扫描运行检查，确认它会被判为失败，防止检查本身失效。
- **豁免**：只有 4.2（MySQL 的 proxy 目录）和 4.3（包含匹配的搜索）两项，列在 `readsMatches` 里，只豁免读取行数，执行计划照样检查。
- **运行**：这组测试每种格式要几分钟，不放进 `make test-integration`，用环境变量 `PKG_TEST_PLANS=1` 打开，由 `make test-plans DB=postgres|mysql [FORMAT=...]` 运行，T2 每日构建在两种数据库上各跑一遍（`.github/workflows/daily.yml` 的 plans 任务）。

功能设计 9.7 写的是“千万行的数据集”。1.0 用十万行：PostgreSQL 在一万行时优化器会因为表小而选择别的计划（比如不用 trigram 索引），十万行时已经和大表的计划一致，而千万行的数据生成要几十分钟，不适合每日运行。读取行数的检查不依赖数据规模，能发现“读全部”的查询。千万行的规模验证随 9.7 的压测一起做，见 ADR 0051。
