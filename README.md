# Packhouse

公司内部统一的包管理服务，替换 Nexus。单个 Go 二进制（内嵌门户），数据库用 PostgreSQL 或 MySQL（一套部署选定一种），文件存放在 S3（SeaweedFS）。

第一个版本（0.1.0）支持 Maven 的 hosted、proxy、group 仓库：`mvn deploy` 发布、依赖解析、快照、元数据与校验和、代理缓存与上游故障降级，门户支持浏览、搜索、上传、访问令牌和管理。范围见 [ADR 0001](docs/adr/0001-first-release-scope.md)。

## 快速开始

前置条件：

- [mise](https://mise.jdx.dev)：macOS 和 Linux 都按[官方推荐方式](https://mise.jdx.dev/installing-mise.html)安装：`curl -fsSL https://mise.run | sh`，装到 `~/.local/bin/mise`。Go、Node、pnpm 等工具版本由它按 `mise.toml` 安装，make 和 Git 钩子会自动找到它，不需要在 shell 里激活；想在 shell 里直接用 go、pnpm 时再按官方文档激活，例如 zsh 执行 `echo 'eval "$(~/.local/bin/mise activate zsh)"' >> ~/.zshrc`。
- 数据库和 S3 二选一：
  - 有 Docker（OrbStack、Docker Desktop 等）时自动用 `compose.yaml` 启动 PostgreSQL、MySQL 和 SeaweedFS，不用另装。
  - 没有 Docker 时用本机安装的 PostgreSQL 和 SeaweedFS，例如 macOS 上 `brew install postgresql@18 seaweedfs && brew services start postgresql@18`，并把 `$(brew --prefix postgresql@18)/bin` 加进 PATH。当前系统用户是 PostgreSQL 超级用户时（Homebrew 安装的默认如此），`packhouse` 角色和数据库由 `make dev` 自动创建，否则按报错提示手动创建，见 [ADR 0004](docs/adr/0004-native-dev-dependencies.md)。集成测试还需要 MySQL 8.4（`brew install mysql@8.4`），账号的创建方法见 `dev/native.sh` 的提示。

```sh
make setup   # 安装 mise 固定的工具和依赖
make dev     # 启动依赖，迁移、初始化，启动后端和 Vite；make dev DB=mysql 改用 MySQL
```

改完代码用 `make verify` 检查改动影响到的包，几分钟内出结果；完整的 `make check` 由 CI 在每次推送时运行。`make check` 和 `make test-integration` 默认在 PostgreSQL 和 MySQL 上各跑一遍集成测试，`DB=postgres` 或 `DB=mysql` 只跑一种。

- 门户（开发）：http://localhost:5173 ，后端：http://localhost:8080
- 管理员：`admin` / `admin-dev-password`，首次登录需要修改密码
- 客户端地址：`http://localhost:8080/repository/<仓库名>/`，例如 `maven-public`

Maven 的 `~/.m2/settings.xml`：

```xml
<settings>
  <servers>
    <server>
      <id>packhouse</id>
      <username>token</username>
      <password>${env.PKG_TOKEN}</password>
    </server>
  </servers>
  <mirrors>
    <mirror>
      <id>packhouse</id>
      <mirrorOf>*</mirrorOf>
      <url>http://localhost:8080/repository/maven-public/</url>
    </mirror>
  </mirrors>
</settings>
```

`PKG_TOKEN` 在门户的“访问令牌”页面创建。

Go 模块（`go-hosted`、`go-proxy`、`go-group`）：

```sh
go env -w GOPROXY=http://localhost:8080/repository/go-group/
go env -w GONOSUMDB=git.example.com
PKG_TOKEN=pkg_xxx packhouse go-publish --repository http://localhost:8080/repository/go-hosted/ --version v1.0.0
```

客户端配置、发布工具和 CI 模板见 [Go 模块](docs/go-modules.md)。

npm（`npm-hosted`、`npm-proxy`、`npm-group`），`.npmrc`：

```ini
registry=http://localhost:8080/repository/npm-group/
//localhost:8080/repository/npm-group/:_authToken=${PKG_TOKEN}
```

内部包用登记过的 scope（如 `@company/ui`），`npm publish` 发布到 npm-group 即写入 npm-hosted。客户端配置和支持的命令见 [npm](docs/npm.md)。

## 本地试用：发布、安装、再发布、升级

`make dev` 起来后执行 `make try`：在 Docker 容器里用真实客户端（`mvn`、`go`、`npm`），每种已实现的格式按使用者的角度走一遍完整流程：

1. 测试包不存在时发布基础版本 `1.0.0`，已存在就跳过；
2. 应用锁定在测试包当前的最新版本，用空的本地缓存安装（构建）并运行，确认输出的是这个版本；
3. 给每个测试包发布下一个补丁版本，比如 `1.0.0` → `1.0.1`；
4. 应用用客户端原生的升级命令升到最新版本（`mvn versions:use-latest-releases`、`go get <模块>@latest`、`npm install <包>@latest`），重新构建运行，确认用上了新版本。

可以反复执行，每次每个测试包多一个版本。结果表里 `upgrade` 一列是第一个测试包这次从哪个版本升到哪个版本。

每个版本都带着门户要显示的内容，方便在门户上检查 README、元数据、依赖和版本列表：

- **README**：Go 模块和 npm 包里带 `README.md`，Maven 的主构件 jar 里带 `META-INF/README.md`，内容有标题、描述、安装命令代码块、表格、列表、任务列表、https 徽章图片、一个相对链接、会被过滤掉的 `<script>` 和 `onclick`，以及列出到当前版本为止的 Changelog。升级发布的版本描述和 Changelog 都会变，门户显示的是新版本的 README，版本页显示各自的 README。
- **元数据**：Maven 的 POM 写了 description、url、licenses（MIT）、developers 和 scm；npm 的 package.json 写了 description、keywords、author、license（MIT）、homepage 和 repository（含 `directory`）；Go 模块带 MIT 的 `LICENSE` 文件和写了包注释的 `doc.go`（作为描述）。
- **依赖**：`PUBLIC=1` 时每个测试包依赖那个公网包（Maven 的 commons-lang3 标为 optional，npm 的 is-number 是可选的 peerDependency，Go 在 go.mod 里 require `github.com/google/uuid`），都不会让应用额外下载；`PUBLIC=0` 时不写依赖。
- **门户检查**：发布和升级完成后，用管理接口（`/api/v1/components`）找到第一个测试包，检查最新版本、README 渲染结果（有表格和 https 图片、含新版本号、没有 `<script>` 和 `onclick`）、许可证、描述等字段、keywords 和作者（格式声明了的）、至少两个版本和依赖数，打印一行摘要和门户地址，例如 `-- portal: README rendered, license MIT, 2 versions, 1 dependency, latest v1.0.1: http://localhost:8080/components/42`。结果表的 `readme` 一列是 `ok` 或 `missing`，检查不通过时命令以失败退出。

```sh
make try                                  # 每种格式一个测试包
make try FORMAT=maven                     # 只处理一种格式
make try COUNT=50                         # 每种格式 50 个测试包，一起安装、一起升级
make try PUBLIC=0                         # 应用不依赖公网的包（Maven 插件仍经 maven-public 下载）
make try RUNNER=host                      # 不用 Docker，直接用本机的 mvn、go、npm
make try PKG_URL=http://10.0.0.5:8080     # 对其他服务执行
```

- 第一次执行会用管理员账号创建一个 7 天有效的 Token，缓存在 `.cache/try/`。管理员改过初始密码后用 `PKG_ADMIN_PASSWORD=<新密码>` 传入，或者直接用 `PKG_TOKEN=<有读写权限的 Token>`。
- 测试包在内部命名空间 `com.example.try`（Maven）、`example.com/try/`（Go）和 `@example-try`（npm）下，命令会自动登记，离线也能发布。
- 第一次执行时 Packhouse 需要从公网拉取 Maven 插件和公网依赖，会慢一些，之后走 Packhouse 的代理缓存。
- 访问不到 `proxy.golang.org`、`sum.golang.org`、Maven Central 或 `registry.npmjs.org` 时，第一次执行会一直等到超时。可以在门户“管理 → 仓库”里把 `go-proxy` 的上游改成 `https://goproxy.cn`、校验库地址改成 `https://goproxy.cn/sumdb/sum.golang.org`，把 `maven-central` 的上游改成 `https://maven.aliyun.com/repository/public`，把 `npm-proxy` 的上游改成 `https://registry.npmmirror.com`；或者用 `PUBLIC=0` 跳过公网依赖（Maven 插件仍要经 `maven-central` 下载）。Docker Hub 连不上时，用 `TRY_REGISTRY=<镜像仓库地址>` 让基础镜像经镜像加速或公司内部镜像仓库拉取（`golang:1.27-alpine` 会变成 `<地址>/library/golang:1.27-alpine`），或用 `TRY_GO_IMAGE`、`TRY_MAVEN_IMAGE`、`TRY_NPM_IMAGE` 指定完整的镜像地址，也可以在 OrbStack 或 Docker Desktop 里配置镜像加速，或者用 `RUNNER=host` 直接用本机的客户端。
- 镜像用 Alpine 版的官方镜像（`golang:1.27-alpine` 约 72 MB，`maven:3.9-amazoncorretto-21-alpine` 约 176 MB；npm 用 `node:26-alpine`），构建时再装 bash 和 curl。
- 每种格式的镜像和脚本在 `dev/try/formats/<格式>/`，新增格式时加一个目录即可。

## 测试分级与发布

| 级别 | 何时运行 | 内容 | 本机对应的命令 |
| --- | --- | --- | --- |
| T0 | 提交和推送前的 Git 钩子 | 提交前：改动文件的格式、静态检查、注释和密钥检查；推送前：改动的包的 lint 和单元测试、相关的门户测试（ADR 0071） | `make verify`、`make verify-push` |
| T1 | 每次推送（`ci.yml`） | `make check`、PostgreSQL 上三种格式的端到端冒烟、oasdiff | `make check`、`make build test-e2e-ci`、`make api-compat` |
| T2 | 每天（`daily.yml`） | 两种数据库和最新客户端的全部端到端、漏洞扫描、从上一版本升级和滚动升级、systemd 部署测试、执行计划检查、故障注入、真实 Nexus 的迁移、门户浏览器测试 | `make test-e2e-ci DB=mysql`、`make vulncheck`、`make test-upgrade`、`make test-rolling-upgrade`、`make release-snapshot test-deploy`、`make test-plans`、`make test-faults`、`make test-nexus`、`make test-portal-e2e` |
| T3 | 推送版本标签或手动触发（`release.yml`） | T2 加最低版本客户端，通过后把部署包发布到 GitHub Release | — |

发布在 main 上执行 `make release`：确认 T1 和 T3 已在当前提交上通过，用 git-cliff 算出版本号并更新 `CHANGELOG.md`，打标签，用 GoReleaser 把 `packhouse-<版本>-linux-amd64.tar.gz`（和 arm64）及校验和构建到 `dist/`，最后提示推送标签。`make release-snapshot` 只构建部署包，不打标签。部署包的内容和用法见[部署手册](deploy/systemd/README.md)，细节见 ADR 0034 到 0037，每日构建新增的测试见 ADR 0050 到 0054，性能设计评审见 [docs/perf-review-1.0.md](docs/perf-review-1.0.md)。

## 文档

- [AGENTS.md](AGENTS.md)：仓库结构、命令和工程规则（编码代理与新成员共用）
- [功能设计](docs/pkg-platform-functional-design.md)、[技术选型](docs/pkg-platform-tech-selection.md)、[决策记录](docs/adr/README.md)
- [Go 模块：客户端配置与发布](docs/go-modules.md)
- [npm：客户端配置与发布](docs/npm.md)
- [部署](deploy/README.md)、[部署手册（systemd）](deploy/systemd/README.md)
