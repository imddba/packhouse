# 新增一种包格式

格式相关的代码都在格式模块里，上层（引擎、管理接口、服务器、迁移、bootstrap、数据访问层）只通过 `internal/format` 的能力接口使用格式，不需要改。背景和取舍见 ADR 0015。下面以格式名 `npm` 为例。

## 清单

1. **格式常量**：在 `internal/model/model.go` 加 `FormatNpm Format = "npm"`，并加进 `model.Formats()`。
2. **适配器包** `internal/adapter/npm/`，一个 `Adapter` 类型实现：
   - 必需：`format.Module`、`format.Protocol`（`/repository/<仓库>/` 下的客户端协议和取 Token）、`format.Importer`（迁移导入）、`format.Versions`（版本比较和发布类型 `ReleaseType`：正式版、预发布或快照，门户的预发布标记、最新正式版的选择和清理策略的发布类型规则都只用它）、`format.Settings`（格式设置的校验、默认值、合并、旧配置读取、默认写入策略；没有设置时 `NormalizeSettings` 返回 `nil`）、`format.PortalUpload`（门户上传表单）、`format.Defaults`（bootstrap 的默认仓库，至少一个 `deny_redeploy` 的 hosted、一个 proxy 和以 hosted 为写入成员的 group）、`format.Details`（包在仓库里的路径 `PackagePath`，要和协议端点授权时用的路径一致，管理接口据此按路径前缀权限过滤组件和搜索结果；dist-tag 这类包级视图、弃用或撤回说明，以及从已存文件重新提取元数据的 `RefreshDetails`）。发布和导入成功后调用 `engine.RecordDetails` 提取描述、许可证、主页、源码仓库、依赖和 README，README 用 `pkgmeta.RenderReadme` 渲染，背景见 ADR 0030、0031。
   - 可选：`format.Namespaces`（命名空间前缀校验和前缀到仓库路径前缀的换算），`format.NexusFormats`（能从 Nexus 迁移的 Nexus 格式名和仓库设置换算），`format.GroupRules`（group 的同名屏蔽默认开启，见 ADR 0017；没有实现时默认关闭），`format.BundledFiles`（从包里取出单个文件，供 README 的相对链接和图片使用，README 用 `pkgmeta.RenderBundledReadme` 渲染，见 ADR 0064），`format.CacheIndex`（把 proxy 缓存的不可变文件路径换算成包名和版本，实现后缓存的包进搜索和组件页，`RefreshDetails` 要能从缓存的文件提取元数据，见 ADR 0113）。适配器经 group 读取时调用 `engine.Shielded` 判断是否去掉 proxy 成员。
   - 在包里写 `var _ format.Protocol = (*Adapter)(nil)` 这类断言，漏实现时编译失败。
   - bootstrap 需要参数（如上游地址）时导出 `BootstrapParams []format.Param`；格式自带命令行工具时提供返回 `*cobra.Command` 的函数，放在适配器的子包里（参考 `internal/adapter/gomod/publishcli`）。
3. **注册**：在 `internal/app/formats.go` 的 `formatModules` 里构造模块，有参数或子命令时加进 `BootstrapParams`、`FormatCommands`。这是唯一的注册点，除 `internal/app` 以外的包不能导入适配器（depguard 检查）。
4. **管理接口规范**（先改规范再 `make gen`）：
   - 格式有设置时，在 `api/openapi.yaml` 新增 `NpmSettings`，并在 `FormatSettings` 里加成员 `npm`，成员名必须等于格式名。
   - 在 `POST /repositories/{name}/upload` 的说明里写清表单字段，新增 `NpmUploadForm` 并加进 `UploadForm` 的 `oneOf`。
5. **测试**：
   - 适配器的单元测试和集成测试，覆盖率门槛在 `coverage.thresholds` 里加一行 `example.com/packhouse/internal/adapter/npm 85`。
   - 格式契约测试：在适配器包里加 `contract_integration_test.go`，实现 `internal/testkit/formattest.Fixture`（怎样构造包和版本、发布用哪些协议路径、下载和元数据路径、门户表单、导入文件、组件名、升序版本列表、命名空间前缀），调用 `formattest.Run`，再加一个 `func TestQueryPlans(t *testing.T) { formattest.Plans(t, contractFixture{}) }` 接入执行计划检查（ADR 0051，`make test-plans FORMAT=<格式>`）。proxy 回源取文件前还需要上游的其他文件（如 npm 的 packument）时，fixture 再实现 `formattest.UpstreamFiles`。它检查 hosted 发布下载、禁止覆盖、经 group 下载、门户上传、导入幂等、组件接口的版本顺序和分页、发布时与重建时提取的元数据一致，以及命名空间规则一。
   - 协议端到端测试：`test/e2e/formats/npm/`（`format.yaml`、`run.sh`、夹具），用真实客户端跑；目录名同时是提交范围。
   - 本地试用：`dev/try/formats/npm/`，包括 `Dockerfile`（带真实客户端的官方镜像）、`format.env`（`NAMESPACE`；基础镜像写在 Dockerfile 第一行 `ARG BASE_IMAGE=<镜像>`，接着 `FROM ${BASE_IMAGE}`、`ARG BASE_IMAGE` 和 `LABEL packhouse.try.base=${BASE_IMAGE}`；用 packhouse 自带的客户端工具发布时加 `NEEDS_PACKHOUSE=1` 和 `PACKHOUSE_TOOL=<子命令名>`；门户检查用的 `PORTAL_NAME`（第一个测试包的组件名）、`PORTAL_REPOSITORY`（hosted 仓库）、`PORTAL_README`（格式有 README 时为 1）和 `PORTAL_FIELDS`（必须非空的元数据字段，如 `description homepage repository_url`））和 `try.sh`。`try.sh` 对 `COUNT` 个固定名称的测试包：不存在时发布 `1.0.0`；应用锁定当前最新版本，用空的本地缓存安装并运行；每个包发布下一个补丁版本；应用用客户端原生命令升到最新版本再运行，两次都检查输出的版本。每个版本带 README（用 `$TRY_LIB/readme.sh` 的 `try_readme` 生成）、MIT 许可证和格式能提取的元数据，`PUBLIC=1` 时带一个不会传递给应用的公网依赖。最后把 `包数 发布数 已存在数 旧版本->新版本 下载文件数 ok|failed` 写进 `$TRY_OUT`。`run.sh` 随后按 `PORTAL_*` 检查组件接口。参考 `dev/try/formats/maven/`。
6. **门户**：格式代码都在 `web/src/formats/npm/`，页面不用改，背景见 ADR 0016。参考 `web/src/formats/go/`。
   - `index.ts` 导出一个 `FormatDescriptor`（`web/src/formats/types.ts`）：`name`（等于格式名）、`label`、`upstreamPlaceholder`、`allowedNamesHintKey`、`SetupPanel`（仓库页的客户端配置，需要查其他仓库时自己用 `useRepositories`），以及按需的 `UploadForm`（用 `usePortalUpload` 和 `UploadFooter`，只负责字段和构造 `POST /repositories/{name}/upload` 的 multipart 表单，字段与规范的 `NpmUploadForm` 一致）、`acceptsUpload`（hosted 仓库能否从门户上传）、`policyKey`、`usageSnippets`（组件页和版本页的使用示例，每种客户端工具一项，标签写成格式命名空间的文案键）、`namespace`（格式支持命名空间时的前缀占位和提示）、`settings`（格式有设置时：`toValues` 把 `settings.npm` 转成表单值，`toSettings` 按仓库类型转回，`Fields` 是仓库表单里的字段）、`sameNameShield`（后端的 `format.GroupRules` 默认开启同名屏蔽时设为 `true`，group 表单据此显示默认值）。
   - **使用手册（必需）**：`guide`（`FormatGuide`，放在 `guide.tsx`）提供 `/guide/npm` 页面的内容：`summaryKey`、默认的安装和发布仓库名 `defaults`，以及按顺序排列的 `sections`（`id` 是稳定的页内锚点，`titleKey` 优先用共享的 `guide.sections.*`，`Body` 收到用户选中的安装仓库、发布仓库和这种格式的全部可读仓库）。至少写安装（`install`）、发布（`publish`）、门户上传（`upload`）、README 与元数据（`metadata`）、客户端最低版本（`clients`）、常见错误（`errors`）和注意事项（`notes`）。配置片段复用 `snippets.ts` 里与 `SetupPanel` 共用的函数，文字用 `components/guide.tsx` 的 `GuideText`、`GuideList`、`GuideTerms`、`ClientVersions` 渲染，文案放在格式文案的 `guide` 下，内容必须与适配器的实际行为一致。组件页和仓库页的“使用手册”链接指向 `/guide/npm#install`（hosted 仓库为 `#publish`），没有 `guide` 的格式显示通用页面。
   - 注册：在 `web/src/formats/index.ts` 的 `formats` 里加 `npm`。没有注册的格式在门户里按通用界面显示。
   - 文案：`web/src/formats/npm/locales/en.json` 和 `zh-CN.json`，自动加载为 `npm` 命名空间；组件里用 `useTranslation("npm")`，共享文案仍在 `web/src/locales/`，描述里的文案键写成 `npm:<键>`。
   - 测试放在格式目录里：客户端配置面板、上传表单的字段和 multipart 构造、设置的 `toValues`/`toSettings` 往返、使用示例；`src/i18n.test.ts` 检查两种语言的文案键一致，`src/formats/guard.test.ts` 禁止 `src/formats` 以外出现格式名字面量和 `format === "..."` 比较。
7. **文档**：偏离设计的地方写 ADR；新指标、日志字段、配置项按 `AGENTS.md` 的完成标准处理。

## 检查

- `go test ./internal/app/` 检查 `model.Formats()` 的每种格式都注册了模块、模块实现了全部必需能力、带设置的格式在 `FormatSettings` 里有成员、bootstrap 参数和子命令不冲突；服务启动时做同样的注册检查。
- `make test-integration` 跑格式契约测试，`make test-e2e FORMAT=npm` 跑真实客户端，`make test-web` 跑门户的格式测试。
- `make check` 通过后再提交。
