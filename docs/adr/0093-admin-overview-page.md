# 0093 管理后台概览页

- 状态：已接受
- 日期：2027-01-02

## 背景

1.0 走查 P2-16：管理员进入后台直接落在仓库列表，要知道“现在有没有问题”得分别打开后台任务、审计日志、命名空间和 Grafana。同类产品（Nexus 的 System Status、Artifactory 的 Dashboard）都有一个汇总页。

## 决定

- `/admin` 是概览页，也是顶部“管理”入口的落点；原来的仓库列表仍在 `/admin/repositories`。
- 概览页只汇总已有数据，不新增统计：
  - 服务：版本、提交、响应本次请求的副本标识（与后台任务的 owner 相同），以及 Grafana 看板链接；
  - 各存储桶用量：按桶汇总 hosted 仓库的统计（`repository_stats` 任务的结果），还没统计时显示“统计中”；proxy 缓存没有统计，不计入；
  - 最近一次失败的后台任务及错误；
  - 审计日志里最近 5 条失败，链接到按 `result=failure` 筛选的审计页；
  - 待审批的命名空间申请。
- 新接口 `GET /api/v1/system/overview`（仅管理员）返回版本、提交、副本标识和 `grafana_url`；Grafana 地址可能是内部地址，不放进无需登录的 `/system/info`。
- 新配置 `monitoring.grafana_url`，默认空。设置后链接 `<grafana_url>/d/packhouse-{overview,repository,storage,jobs,proxy}`，即 `deploy/monitoring/grafana` 里看板的 uid；为空时提示如何配置。
- **副本数不显示**：副本之间没有注册表，数据库里只有正在运行的任务的租约持有者，无法可靠地得出副本数；`rate_limit.replicas` 是运维声明的值，不一定准确。副本状态看 Grafana 的总览看板（`up` 指标）。

## 后果

- 管理员登录后先看到异常；各卡片的“查看全部”跳到对应的详细页面。
- 概览页同时请求仓库、任务、审计和命名空间四个已有接口，没有新的查询负担。
