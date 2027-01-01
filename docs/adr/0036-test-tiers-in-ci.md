# 0036 测试分级在 CI 里的实现

- 状态：已接受
- 日期：2027-01-01

## 背景

技术选型 7.2 定义了 T0 到 T4 五级，1.0 方案 4.7 决定补齐 T1 的端到端冒烟和 oasdiff、新建 T2（每日构建）和 T3（发布验证）。技术选型假设端到端测试用 testcontainers 在容器里跑客户端、上游有录制回放，这些基础设施现在还没有；现有的端到端测试是 `test/e2e/formats/<格式>/run.sh`，用本机安装的真实客户端对运行中的服务执行。

## 决定

- **端到端的运行方式**：`test/e2e/ci.sh` 为每次运行新建一个数据库和桶前缀，用 `bin/packhouse` 迁移、初始化、启动，以管理员登录（首次登录改密码）创建 Token，再按 `FORMAT` 运行各格式的 `run.sh`，结束后删库。客户端直接装在运行器上，不用客户端容器；`test/e2e/clients.sh` 按档位安装：`pinned` 用 `mise.toml` 和运行器自带的版本，`latest` 从官方源取最新版，`minimum` 取 `format.yaml` 里的 `minimum`（ADR 0037）。它们都由可复用的工作流 `.github/workflows/e2e.yml` 调用。
- **T1（`ci.yml`）**：新增 `e2e smoke`（PostgreSQL、固定版本客户端、全部格式的 `run.sh`），不按改动范围裁剪格式；新增 `api compatibility`，用 oasdiff 比较 `api/openapi.yaml` 与合并请求的基准提交（推送时是推送前的提交），有 `ERR` 级的不兼容变更且范围内没有提交（或合并请求标题）标记为破坏性变更时失败。技术选型 3.2 要求与上一个发布版本比较：在有发布标签之前只能与基准提交比较，按提交比较也能更早发现问题。
- **T1 访问公网**：现有场景经 proxy 仓库从 Maven Central、npm 和 proxy.golang.org 取公网包，偏离技术选型 7.10 第 2 条。录制回放上游留到以后；公网不可用导致的失败在 CI 日志里能直接看出来。
- **T2（`daily.yml`）**：每天 UTC 18:00（北京时间 02:00）和手动触发，也在合并请求改动了部署包、部署测试、升级测试或这几个工作流时运行。内容：两种数据库 × 固定版本和最新版本客户端的全部端到端场景；`make vulncheck`（govulncheck 和 osv-scanner 扫描 `go.mod` 与 `pnpm-lock.yaml`，代替 `pnpm audit`，一个工具同时覆盖两种依赖）；两种数据库的升级测试；systemd 部署测试。最后的 `daily` 任务汇总结果。Nexus 容器迁移、故障注入、执行计划检查、门户端到端由其他工作流各自加成 `daily.yml` 里的任务，并加进 `daily` 任务的 `needs`。
- **升级测试（`make test-upgrade`）**：按技术选型 7.7，旧版本迁移、初始化并跑一轮旧版本的场景，记录发布过的版本列表和一个探测文件的校验和；用当前版本 `migrate` 后让旧程序在新表结构上再跑一轮旧版本的场景；换成当前程序，确认记录的数据都还在，再跑当前版本的场景。旧版本按顺序取：`UPGRADE_FROM`；HEAD 之前最近的 `v*` 标签；与 origin/main 的合并基准（合并请求时就是 main）；`HEAD~10`。GitHub 上还没有发布标签，所以每日构建暂时测的是从十个提交之前升级，第一个版本发布后自动改为从上一个发布版本升级。旧程序只编译二进制，不嵌入门户。旧版本自己的场景在旧程序上就失败的格式只给出警告（那是旧版本的缺陷，不是升级的问题），第二轮只对第一轮通过的格式要求通过，第三轮要求全部通过。
- **部署测试（`make test-deploy`）**：在 Debian 13 的 systemd 容器里（`--privileged`，私有 cgroup 命名空间）用 `make release-snapshot` 的部署包执行：没有配置时 `install.sh` 列出要改的项并退出，填好后安装、重复安装、`check.sh`；上传 256 MiB 的文件，限速下载的同时 `systemctl restart`，下载必须完整且校验和一致，期间 `/readyz` 出现过 503；篡改校验和的包被 `upgrade.sh` 拒绝；`upgrade.sh` 升到重新打包的新版本，`rollback.sh` 回到原版本；服务停止时 `check.sh` 失败。技术选型把部署测试放在 T3，这里 T2 也跑，因为部署脚本的问题越早发现越好，且耗时不到 15 分钟。Kubernetes 部署测试不做（ADR 0021）。
- **T3（`release.yml`）**：推送 `v*` 标签和手动触发时运行，调用整个 `daily.yml`，加上最低支持版本客户端的端到端（PostgreSQL）和部署包构建检查；全部通过后，标签触发的运行由 GoReleaser 发布到 GitHub Release（ADR 0034）。合并请求改动发布相关文件时只跑最低版本客户端和构建检查。`make release` 要求 HEAD 上有成功的 `release.yml` 运行。T3 的“从每个仍在支持的版本升级”简化为与 T2 相同的从上一个版本升级。
- 工作流用 actionlint 检查，脚本用 shellcheck 检查，都是 `make lint` 的一部分。

## 后果

- T1 多了一个约 10 分钟的并行任务，不增加总时长。
- 端到端依赖运行器上的 mvn、Java 和公网；以后换成客户端容器和回放上游时，`ci.sh` 和工作流的接口（`DB`、`FORMAT`、客户端档位）可以保持不变。
- 没有发布标签期间，升级测试覆盖的是提交之间的升级，不能代表真实的版本跨度。
