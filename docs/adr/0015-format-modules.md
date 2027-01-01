# 0015 格式模块注册表与按格式的仓库设置

- 状态：已接受
- 日期：2027-01-01

## 背景

功能设计第 3 章规定协议适配器建在与格式无关的仓库引擎之上，后续格式（npm、Cargo、PyPI、RubyGems，以及只需要引擎扩展点的 NuGet、Helm）按同样的方式接入。Maven 和 Go 两种格式实现之后，格式相关的知识散落在适配器以外：`internal/model` 和 `internal/engine` 里有按格式的 `switch`（命名空间前缀校验和路径换算），共享的仓库配置结构里有只属于 Maven 的 `version_policy` 和只属于 Go 的 `sumdb_name`、`sumdb_url`，管理接口每种格式一个上传接口、直接依赖适配器包、写死格式列表和版本排序，`internal/app` 把适配器构造和罗列三遍，bootstrap 写死每种格式的默认仓库，迁移任务写死 Nexus 格式名映射和 Maven 的仓库设置，`internal/gopublish` 放在顶层。新增一种格式要改十几个文件，而且没有检查能发现漏改。

## 决定

### 格式模块与能力接口

- 新增只有接口和注册表的 `internal/format` 包。每种格式是一个模块，必须实现 `Module`（`Format()`），其余能力是可选接口，用类型断言发现：
  - `Protocol`：客户端协议，即原来服务器层的 `Adapter`（取 Token、处理 `/repository/<仓库>/` 请求）。
  - `Importer`：迁移导入，即引擎的 `engine.Importer`，`format.Importer` 是它的别名。
  - `Namespaces`：命名空间前缀校验和前缀到仓库路径前缀的换算。
  - `Versions`：版本比较，组件详情按它倒序排列版本。
  - `PortalUpload`：处理门户上传的 multipart 请求，返回实际写入的仓库和资产。
  - `Settings`：格式设置的校验、默认值、合并、旧配置读取，以及格式对 hosted 仓库默认写入策略的意见（Maven 的 snapshot 仓库默认允许覆盖）。
  - `Defaults`：bootstrap `--default-repositories` 创建的默认仓库。
  - `NexusFormats`：能从 Nexus 迁移的 Nexus 格式名，以及把 Nexus 仓库设置换算成格式设置。
- `Protocol`、`Importer`、`Versions`、`Settings`、`PortalUpload`、`Defaults` 是每种格式必须实现的能力；`Namespaces` 和 `NexusFormats` 可选，没有 `Namespaces` 的格式拒绝登记命名空间，没有 `NexusFormats` 的格式在迁移评估里显示为不支持。
- `model.Formats()` 列出全部格式。`internal/app` 启动时用 `Registry.Check(model.Formats())` 检查每种格式都注册了模块、模块实现了必需能力、没有注册未列出的格式，不满足时启动失败；`internal/app/formats_test.go` 在单元测试里做同样的检查，并检查每个带设置的格式在 `api/openapi.yaml` 的 `FormatSettings` 里有对应成员。
- 注册表在 `internal/app` 构造一次，传给服务器、管理接口、迁移任务、bootstrap 和 SQL 数据访问层。引擎需要命名空间规则时通过它自己定义的 `engine.NamespaceRules` 接口注入，数据访问层需要读取旧配置时通过 `sqlstore.LegacySettings` 接口注入，都由注册表实现，引擎和数据访问层不依赖 `internal/format`。因为引擎的命名空间先于适配器构造，注册表先创建为空，适配器构造完后再注册，注册在开始服务之前完成。
- 只有 `internal/app` 导入具体的适配器包。唯一的注册点是 `internal/app/formats.go`：模块列表、格式贡献的 CLI 子命令、bootstrap 参数。depguard 新增规则，禁止 `api`、`server`、`migration`、`auth`、`webhook`、`format`、`model` 导入 `internal/adapter/...`（`engine`、`store` 原有规则已禁止）。
- 命名空间的前缀换算从 `model.NamespacePathPrefix`、`Namespace.Covers` 移到适配器，取代 ADR 0010 中“匹配函数放在 `internal/model`”的做法；引擎缓存已批准命名空间时一并换算路径前缀。前缀为空或超过 255 个字符的检查仍由引擎做。
- 格式常量仍然留在 `internal/model`，作为格式的身份；新增格式时在 `model.Formats()` 里加一项。

### CLI 与默认仓库

- `internal/gopublish` 移到 `internal/adapter/gomod/publishcli`，由它提供 `go-publish` 的 cobra 命令，`internal/app/formats.go` 的 `FormatCommands()` 汇总，`cmd` 只负责挂上，不构造引擎。命令名和参数不变。
- bootstrap 的格式参数由适配器静态声明（`format.Param`：格式、参数名、命令行标志、说明），`cmd` 按声明生成标志，值以 `<格式>.<参数名>` 为键传给 `BootstrapOptions.Params`，再按格式拆开交给各模块的 `Defaults`。现有的 `--maven-upstream`、`--go-upstream`、`--go-sumdb-url` 保持不变。
- 默认仓库的桶由 bootstrap 按统一规则分配（hosted 为 `<前缀><格式>-hosted`，proxy 为 `<前缀>cache`），与管理接口创建仓库的规则相同，规则移到 `engine.BucketName`；bootstrap 检查的桶为每个注册格式的 hosted 桶加 `cache`、`meta`，与原来的列表一致。

### 格式设置

- 仓库配置 JSON 新增 `settings`，内容由仓库格式的模块定义并校验：Maven 为 `{"version_policy": ...}`（只用于 hosted，默认 `mixed`），Go 为 `{"sumdb_name": ..., "sumdb_url": ...}`（只用于 proxy，两项都为空时不存）。其他仓库类型的格式设置为空。共享结构 `RepoConfig` 去掉 `VersionPolicy`，`ProxyConfig` 去掉 `SumDBName`、`SumDBURL`，`model.VersionPolicy` 移到 Maven 适配器。
- **兼容读取**：仓库配置存在 `repository.config` 的 JSON 里，不需要迁移脚本。数据访问层读到没有 `settings` 的旧配置时，把整份配置交给该格式的 `LegacySettings` 换算：Maven 读顶层的 `version_policy`，Go 读 `proxy.sumdb_name`、`proxy.sumdb_url`。换算发生在读取时，所以任何写回（管理接口修改、迁移设置 Nexus 来源、清除记录）都只写新结构，旧字段随第一次写回消失。旧版本的 Go hosted 仓库配置里无意义的 `version_policy` 被丢弃。
- **管理接口的形状**：仓库、仓库输入和修改都用 `settings` 对象，每种格式一个成员，成员名就是格式名：`settings.maven.version_policy`、`settings.go.sumdb_name`、`settings.go.sumdb_url`。只接受与仓库格式同名的成员，其他成员返回 400；未知字段返回 400。选这个形状而不是带判别字段的 `oneOf`，是因为 oapi-codegen 和 openapi-typescript 都把它生成为普通的可选字段结构，门户可以直接读 `r.settings?.maven?.version_policy`；`oneOf` 在 oapi-codegen 里生成 `json.RawMessage` 加 `As…`/`From…` 方法的联合类型，还要在设置里重复一个格式判别字段。管理接口把 `settings` 按格式名拆成原始 JSON 交给模块，再把模块返回的结果按格式名放回，不含按格式的分支。新增带设置的格式时要在 `FormatSettings` 里加成员，完整性测试会检查。
- **修改语义**：省略 `settings` 或省略与格式同名的成员表示保持原值，成员里省略的字段也保持原值，给出空字符串表示清空。原来 Go 代理的 `sumdb_*` 放在 `proxy` 里，修改代理设置时不带这两项就会被清空；现在两者分开，门户编辑 Go 代理时总是带上这两项，行为与原来一致。
- 与 0.x 之前的字段相比这是不兼容的修改：`Repository`、`RepositorySettings` 的 `version_policy` 和 `ProxySettings` 的 `sumdb_name`、`sumdb_url` 删除。管理接口还在 1.0 之前，只有门户在用，门户同步修改。

### 格式契约测试

- 新增 `internal/testkit/formattest`（构建标签 `integration`），每种格式在适配器包里提供一个夹具（怎样构造包和版本、发布用的协议路径、主文件和元数据路径、门户表单、导入文件、派生文件路径、组件名、升序版本列表、命名空间前缀）并调用 `formattest.Run`。测试用该格式 `Defaults` 给出的默认仓库（禁止覆盖的 hosted、proxy、以 hosted 为写入成员的 group），检查：经 hosted 发布和下载、禁止覆盖时重复发布返回 409、经 group 下载和列出版本、经 group 的门户上传落到 hosted、同一批文件导入两次不产生重复也不改变已导入的文件（第二次允许返回冲突）、派生文件不导入、组件接口按格式的版本顺序排列、命名空间（支持时：非法前缀返回 400，登记后 proxy 不向上游请求命名空间内的路径；不支持时登记返回 400）。它和其他集成测试一样在 PostgreSQL 和 MySQL 上各跑一遍，适配器自己的集成测试保留。

### 门户上传

- 两个上传接口 `POST /repositories/{name}/maven/upload`、`POST /repositories/{name}/go/upload` 合并为 `POST /repositories/{name}/upload`（multipart），取代 ADR 0002 和 ADR 0011 中的接口路径。管理接口负责按仓库格式找到模块、检查请求是 multipart、写审计（每个资产一条 `upload` 成功记录，失败一条失败记录）和组织响应，表单的解析、授权、写入都在模块的 `PortalUpload` 里，保持原来的流式处理、大小限制、Maven 自动生成 POM、Go 的 zip、mod、info 处理、webhook 和错误码。
- 各格式的表单字段写在规范的接口说明里，请求体的模式是 `MavenUploadForm` 与 `GoUploadForm` 的 `oneOf`，只用于文档，服务端不按它解码。格式没有 `PortalUpload` 时返回 400。

## 后果

- 新增一种格式要改的地方缩小为：适配器包、`model.Formats()`、`internal/app/formats.go`，有设置时 `api/openapi.yaml` 的 `FormatSettings`，以及端到端测试目录和格式契约测试的夹具，清单见 `docs/adding-a-format.md`。漏掉注册或必需能力时单元测试和启动都会失败。
- 门户和调用管理接口的脚本要改用新的上传地址和 `settings` 字段；旧地址返回 404，旧字段被当作未知字段返回 400。
- 数据库里的旧配置在被写回之前一直保持旧形状，读取时每次换算；换算只是一次 JSON 解码，代价可以忽略。
- Maven 的版本策略检查每次请求解码一次格式设置，JSON 很小，不单独缓存。
