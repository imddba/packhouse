# AGENTS.md

Packhouse 是公司内部统一的包管理服务，替换 Nexus。本文件是给编码代理（Claude Code、Codex、Cursor 等）和新成员的工作指引；`CLAUDE.md` 只引用本文件，规则只在这里维护。

## 先读这些

| 文档 | 内容 | 优先级 |
| --- | --- | --- |
| `docs/pkg-platform-functional-design.md` | 功能设计，正式的开发依据 | 最高 |
| `docs/pkg-platform-tech-selection.md` | 技术选型、工程规范、测试方案 | 与功能设计冲突时以功能设计为准 |
| `docs/pkg-platform-functional-research.md` | 调研记录 | 只作背景参考 |
| `docs/adr/` | 开工后的决策记录，记录偏离上面文档的地方 | 比上面三份文档新 |

偏离功能设计或技术选型的改动必须在 `docs/adr/` 新增一条 ADR，与改动放在同一个提交里。

## 仓库结构

```
cmd/packhouse/          入口：serve、migrate、bootstrap、config-reference，格式贡献的子命令
internal/model/         领域类型，被 store 与上层共同依赖；model.Formats() 列出全部格式
internal/engine/        仓库引擎：hosted、proxy、group，与格式无关
internal/format/        格式模块的能力接口与注册表，上层只通过它使用格式
internal/adapter/<格式>/ 格式模块：协议、导入、设置、门户上传、默认仓库等，每种格式一个包
internal/adapter/gomod/publishcli go-publish 子命令
internal/auth/          登录、会话、Token、授权
internal/store/sqlstore 数据访问层（GORM 只在这里出现）
internal/store/s3store  S3 存储层
internal/api/           管理接口 /api/v1，gen/ 下是 oapi-codegen 生成的代码
internal/server/        HTTP 路由、中间件、门户静态文件
internal/app/           组装依赖、启动、bootstrap；formats.go 是格式的唯一注册点
internal/clock/         可注入的时钟
api/openapi.yaml        管理接口规范，先改规范再改代码
migrations/postgres/    goose 迁移脚本
web/                    门户：React + Vite + Tailwind + shadcn/ui
internal/testkit/formattest 每种格式都要通过的格式契约测试和执行计划检查（集成测试）
test/e2e/formats/<格式>/ 协议端到端测试和夹具；test/e2e/ci.sh 在新库上启动服务再跑它们
test/upgrade/           从旧版本升级的测试和两个副本的滚动升级测试
test/nexus/             对真实 Nexus 容器的直通和迁移测试
test/portal/            启动服务后运行 web/e2e/ 的 Playwright 门户测试
test/deploy/            在 systemd 容器里跑安装、升级、回滚脚本的部署测试
deploy/systemd/         部署包的内容：单元文件、配置样例、安装升级回滚检查脚本、部署手册
.github/workflows/      ci.yml（T1）、daily.yml（T2）、release.yml（T3）、e2e.yml（被前三者复用）
tools/                  commentlint、covercheck
docs/                   设计文档与 ADR；新增格式的清单见 docs/adding-a-format.md
```

## 常用命令

Makefile 是唯一入口，`make help` 列出全部目标。

| 命令 | 作用 |
| --- | --- |
| `make setup` | 安装 mise 固定的工具、Go 和前端依赖、Git 钩子 |
| `make dev` | 启动依赖、迁移、bootstrap，然后启动后端和 Vite |
| `make gen` | 由 `api/openapi.yaml` 生成后端和前端代码 |
| `make fmt` / `make lint` | 格式化 / 全部静态检查，含 commentlint、shellcheck、actionlint、promtool |
| `make test` | 单元测试（不需要数据库） |
| `make test-integration` | 集成测试，需要 PostgreSQL、MySQL 与 S3；默认两种数据库各跑一遍，`DB=postgres` 或 `DB=mysql` 只跑一种 |
| `make test-e2e FORMAT=maven` | 用真实客户端对运行中的服务做协议端到端测试 |
| `make test-e2e-ci` | 先 `make build`；在新建的数据库上启动 `bin/packhouse` 再跑端到端，`DB`、`FORMAT` 选择范围，CI 的冒烟和每日构建用它 |
| `make test-upgrade` | 先 `make build`；启动旧版本、发布、用当前版本迁移、换二进制后核对数据，`UPGRADE_FROM=<提交或标签>` 指定旧版本 |
| `make test-deploy` | 先 `make release-snapshot`，需要 Docker；在 systemd 容器里跑安装、升级、回滚和平滑退出 |
| `make test-rolling-upgrade` | 先 `make build`；两个旧版本副本承载持续的下载和发布，迁移后逐个换成当前版本，要求零失败 |
| `make test-plans` | 在 5 万个包、10 万个文件的数据上检查请求路径每条查询的执行计划和读取行数，`DB`、`FORMAT` 选择范围（每日构建运行） |
| `make test-faults` | 故障注入：数据库、S3、上游、SSO 不可用和单副本停止时的行为与恢复，含多副本测试，`DB` 选择数据库 |
| `make test-nexus` | 先 `make build`，需要 Docker 和约 2 GB 内存；对真实的 Nexus 容器跑直通和迁移，只在 CI 上运行 |
| `make test-portal-e2e` | 先 `make build`，需要 `pnpm --dir web exec playwright install chromium`；用 Playwright 对启动的服务跑门户流程和恶意 README 检查 |
| `make api-compat` | 用 oasdiff 检查 `api/openapi.yaml` 相对 `BASE`（默认与 origin/main 的合并基准）的不兼容变更，没有标记破坏性变更时失败 |
| `make vulncheck` | govulncheck 和 osv-scanner 扫描 Go 与前端依赖的已知漏洞（每日构建运行） |
| `make try` | 在 Docker 容器里用真实客户端发布测试包、安装、发布新版本、升级，可反复执行；`FORMAT`、`COUNT`、`PUBLIC=0`、`RUNNER=host` 见 README |
| `make cover` | 合并覆盖率并按 `coverage.thresholds` 判断 |
| `make verify` | 只检查相对 `origin/main` 改动过的部分：改动文件的注释检查，受影响的包（含依赖它们的包）的 lint、单元测试和集成测试，改了规范就查生成代码，改了门户就跑门户检查，改了 `deploy/monitoring/` 就跑 promtool；`DB` 默认 mysql，`DEPENDENTS=0` 只测改动的包本身，`BASE=<提交>` 换比较基准 |
| `make verify-push` | 推送前钩子运行的快速检查：改动的包本身的 lint 和单元测试、与改动相关的门户测试，不跑集成测试，见 ADR 0071 |
| `make check` | 全部检查，等于 CI 在每次推送时执行的内容；CI 把它拆成 lint、单元测试、两种数据库的集成测试几个并行任务，最后合并覆盖率 |
| `make build` | 构建前端并嵌入，产出 `bin/packhouse` |
| `make release-snapshot` | 用 GoReleaser 构建部署包和校验和到 `dist/`，不打标签 |
| `make release` | 发布：检查在 main 上、与 origin 一致、T1 和 T3 已通过，git-cliff 定版本号并更新 `CHANGELOG.md`，打标签，构建 `dist/`；不推送，见 ADR 0034 |

工具版本由 `mise.toml` 固定，需要先安装 mise（`curl -fsSL https://mise.run | sh`，装到 `~/.local/bin/mise`）。make 和 Git 钩子会自动找到 mise 并使用它安装的工具；绕过 make 直接调用 go、golangci-lint 等命令时，先在 shell 里执行 `eval "$(mise env -s bash)"`。

## 本机依赖

- 有 Docker 时 `make dev` 用 `compose.yaml` 启动 PostgreSQL、MySQL 和 SeaweedFS；`make dev DB=mysql` 让服务改用 MySQL。
- 没有 Docker 时自动走 `DEPS=native`：需要本机安装 PostgreSQL（角色和库都叫 `packhouse`，密码 `packhouse`，带 CREATEDB）、MySQL 8.4（账号 `packhouse`/`packhouse`，有建库权限）和 `weed` 二进制，`dev/native.sh` 负责启动 SeaweedFS。见 ADR 0004、0009。
- 开发配置在 `dev/packhouse.dev.yaml`，服务地址 `http://localhost:8080`，bootstrap 创建的管理员是 `admin`，初始密码 `admin-dev-password`，首次登录必须改密码。
- 集成测试读取 `PKG_TEST_DB`（`postgres` 或 `mysql`）、`PKG_TEST_POSTGRES_DSN`、`PKG_TEST_MYSQL_DSN`、`PKG_TEST_S3_ENDPOINT`、`PKG_TEST_S3_ACCESS_KEY`、`PKG_TEST_S3_SECRET_KEY`，Makefile 里有本机默认值；每个测试创建独立的数据库和桶。

## 硬性规则

这些规则都有工具检查，违反时 `make check` 失败。

1. **禁止注释。** 手写的 Go、TS、TSX、CSS、SQL 文件里不写任何注释，包括文档注释、TODO、被注释掉的代码。只允许工具指令：`//go:build`、`//go:embed`、`//go:generate`、`//nolint:<检查器>`、`/// <reference ... />`、`// oxlint-disable-next-line <规则>`、`// @ts-expect-error`、goose 的 `-- +goose Up|Down|StatementBegin|StatementEnd|NO TRANSACTION`，指令后面不能跟说明。意图靠命名、类型和测试表达，需要解释的写进 ADR 或提交说明。
2. **不直接读系统时间。** 业务代码通过注入的 `clock.Clock` 取时间和等待，`time.Now`、`time.Since`、`time.Sleep`、`time.NewTimer` 等被 forbidigo 禁止。SQL 里不用 `NOW()`，时间由程序作为参数传入。时间一律 UTC。
3. **依赖方向。** `store` 不依赖 `engine`、`auth`、`adapter`、`api`；`engine` 不依赖 `adapter`、`api`、具体的 `store` 实现；GORM 只在 `internal/store`，viper 只在 `internal/config`。由 depguard 检查。
4. **错误。** 对外的错误用 `internal/apperr` 的稳定错误码；内部错误不把细节暴露给客户端。
5. **日志。** 用 slog，字段名用 `internal/obs` 里的常量；不用 `fmt.Print`。
6. **管理接口先写规范。** 改 `/api/v1` 时先改 `api/openapi.yaml`，再 `make gen`，生成的代码不手改。
7. **迁移。** 用 `make migrate-new NAME=...` 新建，已发布的迁移不修改；表结构变更要兼容滚动升级（先加后删）。
8. **覆盖率只升不降。** 门槛在 `coverage.thresholds`：Go 总体 75%，核心包（engine、sqlstore、s3store、auth、各适配器）85%，前端 70%。
9. **界面文案中英文都有**，放在 `web/src/locales/`，格式相关的放在 `web/src/formats/<格式>/locales/`。

## 提交

- 约定式提交：`<类型>(<范围>): <说明>`。类型：feat、fix、perf、refactor、test、docs、build、ci、chore。范围：模块名（engine、store、auth、api、web、deploy、ci、docs、config、app、tools、test）或格式名（`make list-formats`）。
- 每个提交保持 `make check` 可通过；破坏性变更加 `!`。
- 验证分三层：开发中跑相关的包或 `make verify DEPENDENTS=0`；提交前 `make verify`；推送前钩子自动运行 `make verify-push`（几十秒）；`make check` 由 CI（`.github/workflows/ci.yml`）在每次推送时执行，也可以在本机运行。只改文档或 `dev/` 下脚本时不需要跑 `make verify`。CI 失败时优先修复。
- CI 分级（ADR 0036）：T1 `ci.yml` 每次推送运行，除 `make check` 的内容外还有 PostgreSQL 上的端到端冒烟和 oasdiff；T2 `daily.yml` 每天运行，跑两种数据库和最新客户端的全部端到端、漏洞扫描、升级测试和部署测试；T3 `release.yml` 在推送版本标签或手动触发时运行，是 T2 加最低版本客户端，通过后发布。
- 不提交密钥、`.env`、本机配置；gitleaks 会检查。

## 完成标准

1. `make verify` 通过，推送后 CI 的 `make check` 通过。
2. 测试加在正确的层次；新的协议行为有端到端场景。
3. 改表结构时迁移脚本齐全并兼容滚动升级。
4. 改管理接口时规范和生成代码同步。
5. 新增界面文案中英文都有。
6. 新功能有日志和指标，新配置项有默认值和说明（`packhouse config-reference` 输出）。
7. 偏离设计文档的地方写了 ADR。
