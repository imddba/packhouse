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

`make check` 和 `make test-integration` 默认在 PostgreSQL 和 MySQL 上各跑一遍集成测试，`DB=postgres` 或 `DB=mysql` 只跑一种。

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

## 文档

- [AGENTS.md](AGENTS.md)：仓库结构、命令和工程规则（编码代理与新成员共用）
- [功能设计](docs/pkg-platform-functional-design.md)、[技术选型](docs/pkg-platform-tech-selection.md)、[决策记录](docs/adr/README.md)
- [Go 模块：客户端配置与发布](docs/go-modules.md)
- [部署](deploy/README.md)
