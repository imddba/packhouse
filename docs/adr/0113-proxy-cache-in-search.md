# 0113 搜索和组件页收录 proxy 缓存的包

- 状态：已接受；取代 0065
- 日期：2027-01-02

## 背景

ADR 0065 让 1.0 的搜索和组件页只收录 hosted 仓库，并列出了以后收录 proxy 缓存要做的事。走查 P2-11 要求现在实现：回源后在请求路径之外批量建包和版本记录，缓存被清理或清除时同步去掉，能便宜地提取元数据时提取，用重建索引回填；搜索和浏览遵守读权限、同名屏蔽和“hosted 在前”的顺序；组件页说明包缓存自哪个上游，隐藏不适用的操作。

## 决定

- **格式能力**：新增可选的 `format.CacheIndex`，`CachedCoordinates(path)` 把缓存路径换算成包名和版本。只换算不可变的版本文件：Maven 的构件（元数据文件、校验和、签名不算），npm 的 tarball（版本取自文件名，scope 取自路径），Go 的 `.mod` 和 `.zip`。Maven、npm、Go 都实现了。
- **记录**：`engine.FillRecorder` 在回源写入 `proxy_entry` 之后记下（仓库、条目、路径），可变条目不记；按条目去重，最多积压 1 万条，超出的丢弃并计数。每个副本每分钟（和下载次数的刷新同一个周期）取出积压的记录，`jobs.FlushCacheFills` 逐条建包和版本、写关联，再对新关联的版本调用 `RefreshDetails` 提取元数据。请求路径上只有一次内存写入。丢弃或失败的记录不重试，由重建索引补上。
- **关联表** `cached_file`（`repository_id`、`entry_id`、`package_id`、`version_id`），主键 `(repository_id, entry_id)`，外键指向 `proxy_entry` 并级联删除，也随包和版本级联删除。包和版本沿用 `package`、`version` 表，`published_by` 记为 `proxy-cache`。proxy 仓库的版本没有 `asset` 行，一个版本只要有一个已取回、非否定的缓存条目就可见；组件页的文件列表、文件数、大小和下载次数从关联的缓存条目取，`RecordProxyDownloads` 同时累加包的下载次数。
- **去掉**：`DeleteProxyEntry`（清理任务、立即清除和缓存清除都走它）在同一个事务里删掉条目，再删掉没有其他缓存文件的版本，以及没有版本的包。`HideProxyEntry` 让条目不可见，关联随之不可见。
- **元数据**：`RefreshDetails` 对 proxy 仓库读缓存的文件：Maven 读 POM 和主构件 jar 里的 README（与 ADR 0111 相同），npm 读 tarball 里的 `package.json` 和 README，Go 有 zip 时读 zip，只有 `.mod` 时只取 `.mod`。npm 的 packument 是可变条目，不读。
- **回填**：重建索引任务接受 proxy 仓库（实现了 `CacheIndex` 的格式），先按 `proxy_entry` 的 id 分批补关联，再逐包删掉没有缓存文件的版本、清掉“最新版本”让定时任务重算、重新提取元数据。报告里的计数是 `indexed`、`present`、`unsupported`、`failed`、`versions_pruned`、`details_refreshed`、`details_skipped`。
- **搜索**：
  - 有搜索词时，范围内的 proxy 仓库也参与名称和 keyword 匹配。相关度每一档里 hosted 在前、缓存在后（档位乘 2 加 0 或 1），keyword 匹配仍在名称匹配之后。按校验和搜索只查 hosted 的文件。
  - 没有搜索词时（浏览、首页的最近更新），按仓库拆成 `UNION ALL` 的分支，每个分支在新索引 `(repository_id, updated_at, id)` 或 `(repository_id, download_count, id)` 上倒序读一页，再合并取一页，hosted 仓库的分支排在 proxy 之前。原来按全表 `updated_at` 顺序扫描、逐行判断仓库的做法在缓存包很多时要跳过大量行，所以换掉。分支用 `repository_id BETWEEN ? AND ?`（两端相同）并按 `repository_id, updated_at, id`（或 `download_count`）倒序排序：等值条件会让优化器把仓库列从排序键里去掉，原来的 `ix_package_updated` 也能提供同样的顺序，在缓存包集中在最近的时候可能被选中；范围条件下只有新索引能直接给出这个顺序。查询计划检查断言这几个场景用了新索引。读的行数和可读仓库数成正比，与包的总数无关。
  - 经 group 搜索时，管理接口对结果里的 proxy 包执行同名屏蔽：group 开启屏蔽（默认值取格式的 `GroupRules`）、包名不在例外里、group 的某个 hosted 成员有同名包的可见版本时，去掉这个 proxy 包。读权限照旧按仓库和路径前缀过滤。
  - npm 客户端的 `/-/v1/search` 不变，仍只查 hosted 成员。
- **首页**：首页的“最近的包”调用不带搜索词的 `GET /components?limit=8`。因为浏览时 hosted 仓库排在前面，只要 hosted 的包够 8 个，首页就只显示 hosted 的包；hosted 的包不够时才用缓存的包补足，并标上“缓存”。不为首页另加参数。
- **接口和门户**：`ComponentSummary` 和 `ComponentDetail` 加可选的 `cached`，`ComponentDetail` 加 `upstream_url`（去掉用户信息）。proxy 的包和版本 `can_delete`、`can_deprecate` 恒为 false。门户在搜索结果和首页给缓存的包加“缓存”标记；组件页和版本页说明包缓存自哪个上游，不显示删除、弃用和按版本清除，管理员到仓库浏览页清除缓存文件（沿用 proxy 仓库原来的清除方式）。
- **指标**：`pkg_cache_index_total{result}`，result 为 `indexed`、`present`、`skipped`、`failed`、`dropped`；积压超限丢弃时记 warn 日志，提示对 proxy 仓库运行重建索引。

## 后果

- 公共包第一次经 proxy 下载后约一分钟能在门户里搜到，缓存被清理后消失。已有的缓存要在升级后对 proxy 仓库运行一次重建索引才会出现。
- 滚动升级时旧副本看不到缓存的包（它的搜索只认 `asset`），删除缓存条目时关联随外键删掉，留下的空版本在下次重建索引时删掉；旧副本的“最新版本”任务可能给缓存的包记下空的最新版本，重建索引会清掉让新副本重算。原来的 `ix_package_updated`、`ix_package_downloads` 保留，滚动升级期间旧副本的浏览查询照旧使用它们。
- 积压超过 1 万条或副本在刷新前停止时，有些缓存文件要等重建索引才进搜索。
- 仓库很多时，不带搜索词的浏览读的行数按仓库数增长，每个仓库最多一页。

## 后续

- 所有副本都不再运行旧的浏览查询之后（即 0113 所在版本之后的某个版本），在那个版本自己的迁移里删掉 `ix_package_updated` 和 `ix_package_downloads`，遵守“先加后删”。删之前确认没有别的查询用到它们。
