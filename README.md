# Packhouse

公司内部统一的包管理服务，替换 Nexus。单个 Go 二进制（内嵌门户），数据库用 PostgreSQL，文件存放在 S3（SeaweedFS）。

第一个版本（0.1.0）支持 Maven 的 hosted、proxy、group 仓库：`mvn deploy` 发布、依赖解析、快照、元数据与校验和、代理缓存与上游故障降级，门户支持浏览、搜索、上传、访问令牌和管理。范围见 [ADR 0001](docs/adr/0001-first-release-scope.md)。

## 快速开始

```sh
make setup   # 安装 mise 固定的工具和依赖
make dev     # 启动 PostgreSQL、SeaweedFS，迁移、初始化，启动后端和 Vite
```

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

## 文档

- [AGENTS.md](AGENTS.md)：仓库结构、命令和工程规则（编码代理与新成员共用）
- [功能设计](docs/pkg-platform-functional-design.md)、[技术选型](docs/pkg-platform-tech-selection.md)、[决策记录](docs/adr/README.md)
- [部署](deploy/README.md)
