# 架构决策记录

开工后偏离功能设计或技术选型的决定记在这里，一条决定一个文件，编号递增，已接受的记录不修改，推翻时新增一条并在旧记录的状态里注明。

格式：标题、状态、日期、背景、决定、后果。

| 编号 | 标题 | 状态 |
| --- | --- | --- |
| [0001](0001-first-release-scope.md) | 第一个版本的范围 | 已接受 |
| [0002](0002-portal-upload-in-first-release.md) | 门户上传提前到第一个版本 | 已接受 |
| [0003](0003-shared-model-package.md) | 用 internal/model 存放共享领域类型 | 已接受 |
| [0004](0004-native-dev-dependencies.md) | 没有 Docker 时用本机安装的依赖 | 已接受 |
| [0005](0005-defer-memory-store.md) | 暂不实现内存版数据访问层 | 已接受 |
| [0006](0006-schema-and-tooling-details.md) | 表名、校验和字段与开发工具的细节 | 已接受 |
| [0007](0007-legacy-checksums.md) | Maven 协议要求的 MD5 与 SHA-1 | 已接受 |
| [0008](0008-second-release-scope.md) | 第二个版本的范围 | 已接受 |
| [0009](0009-mysql-implementation.md) | MySQL 实现的细节 | 已接受 |
| [0010](0010-internal-namespaces.md) | 内部命名空间与防依赖混淆规则的实现 | 已接受 |
| [0011](0011-go-modules.md) | Go 模块仓库的实现细节 | 已接受 |
| [0012](0012-purge-and-webhooks.md) | 立即清除与 webhook 的实现 | 已接受 |
| [0013](0013-oidc-login.md) | OIDC 单点登录与登录方式开关 | 已接受 |
| [0014](0014-nexus-migration.md) | Nexus 透传、双读与数据迁移任务 | 已接受 |
| [0015](0015-format-modules.md) | 格式模块注册表与按格式的仓库设置 | 已接受 |
| [0016](0016-portal-format-directories.md) | 门户的格式目录与格式注册表 | 已接受 |
| [0017](0017-npm.md) | npm 仓库的实现与同名屏蔽 | 已接受 |
| [0018](0018-resume-upstream-transfers.md) | 代理回源中断时按范围续传 | 已接受 |
| [0019](0019-follow-upstream-redirects.md) | 回源时跟随指向任意主机的跳转 | 已接受 |
| [0020](0020-postgres-text-collation.md) | PostgreSQL 的文本列统一用 COLLATE "C" | 已接受 |
| [0021](0021-release-1.0-scope.md) | 1.0 的范围 | 已接受 |
| [0022](0022-background-jobs-and-cleanup.md) | 后台任务、回收站过期与清理策略 | 已接受 |
| [0023](0023-audit-log-partitions.md) | 审计日志的按月分区与保留期 | 已接受 |
| [0024](0024-metadata-export-reindex-and-scans.md) | 元数据导出、索引重建、孤儿扫描与数据巡检 | 已接受 |
| [0030](0030-package-details.md) | 发布时提取包的元数据 | 已接受 |
| [0031](0031-readme-rendering.md) | README 在发布时渲染并严格过滤 | 已接受 |
| [0032](0032-component-api-split.md) | 组件详情接口按包、版本列表和版本详情拆分 | 已接受 |
| [0033](0033-search-ranking-and-index.md) | 搜索排序、可选的全文索引和包级统计 | 已接受 |
| [0034](0034-deployment-package-and-release.md) | 部署包、安装目录和发布命令 | 已接受 |
| [0035](0035-graceful-shutdown-and-migration-lock.md) | 平滑退出和迁移锁 | 已接受 |
| [0036](0036-test-tiers-in-ci.md) | 测试分级在 CI 里的实现 | 已接受 |
| [0037](0037-minimum-client-versions.md) | 客户端的最低支持版本 | 已接受 |
| [0040](0040-rate-limits-and-client-address.md) | 按来源地址限流与可信代理 | 已接受 |
| [0041](0041-security-headers.md) | 安全响应头与内容安全策略 | 已接受 |
| [0042](0042-metrics-and-monitoring.md) | 补齐指标与监控交付物 | 已接受 |
| [0043](0043-security-review-fixes.md) | 上线前安全自查的修正 | 已接受 |
| [0050](0050-multi-replica-and-fault-tests.md) | 多副本测试和故障注入 | 已接受 |
| [0051](0051-query-plan-checks.md) | 执行计划检查和 1.0 的性能取舍 | 已接受 |
| [0052](0052-rolling-upgrade-test.md) | 滚动升级测试 | 已接受 |
| [0053](0053-nexus-container-test.md) | 用真实 Nexus 容器测试迁移 | 已接受 |
| [0054](0054-portal-browser-tests.md) | 门户的浏览器端到端测试 | 已接受 |
| [0060](0060-orphan-scan-resume.md) | 孤儿扫描保存断点 | 已接受 |
| [0061](0061-security-residual-risk-fixes.md) | 修复安全自查的遗留风险 | 已接受 |
| [0062](0062-single-release-classification.md) | 发布类型只由 format.Versions 判断 | 已接受 |
| [0063](0063-extensible-response-enums.md) | 会增长的响应取值改为可扩展枚举 | 已接受 |
| [0064](0064-go-readme-bundled-files.md) | Go 模块 README 的相对链接指向模块 zip 里的文件 | 已接受 |
| [0065](0065-proxy-cache-not-indexed-in-1-0.md) | 1.0 的搜索和组件页不收录 proxy 缓存的包 | 已被 0113 取代 |
| [0070](0070-portal-user-guide.md) | 门户内置使用手册，由格式模块提供内容 | 已接受 |
| [0071](0071-fast-pre-push-hook.md) | 推送前钩子只做快速检查，全量检查交给 CI | 已接受 |
| [0080](0080-package-latest-version.md) | 包的最新版本记在 package_latest 表里，按修订号失效 | 已接受 |
| [0081](0081-version-delete-restore-deprecate.md) | 版本的删除、恢复、弃用和回收站列表 | 已接受 |
| [0082](0082-background-cleanup-preview.md) | 清理策略预览改为后台任务 | 已接受 |
| [0090](0090-audit-log-filters-and-export.md) | 审计日志的筛选、详情和导出 | 已接受 |
| [0091](0091-restore-metadata-command.md) | 从元数据导出恢复配置：`packhouse restore-metadata` | 已接受 |
| [0092](0092-packhouse-binary-downloads.md) | 由服务本身提供 `packhouse` 程序下载 | 已接受 |
| [0093](0093-admin-overview-page.md) | 管理后台概览页 | 已接受 |
| [0100](0100-localized-error-messages.md) | 门户按错误码和原因显示本地化的错误信息 | 已接受 |
| [0101](0101-repository-description-in-config.md) | 仓库描述存放在仓库配置里，不加表或列 | 已接受 |
| [0110](0110-go-module-synopsis.md) | Go 模块的描述取根包的包注释 | 已接受 |
| [0111](0111-maven-readme-keywords-authors.md) | Maven 从主构件 jar 取 README，各格式提取 keywords 和作者 | 已接受 |
| [0112](0112-keyword-search.md) | keywords 参与搜索，排在名称匹配之后 | 已接受 |
| [0113](0113-proxy-cache-in-search.md) | 搜索和组件页收录 proxy 缓存的包 | 已接受 |
