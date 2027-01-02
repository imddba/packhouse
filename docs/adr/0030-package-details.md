# 0030 发布时提取包的元数据

- 状态：已接受；`format.Details` 的 `Prerelease` 被 0062 去掉，预发布判断改用 `format.Versions` 的 `ReleaseType`；proxy 缓存不建包和版本记录一条被 0113 取代（0065 曾在 1.0 保留它）；Go 的描述改为取根包的包注释，见 0110；Maven 另从主构件 jar 取 README，各格式提取 keywords 和作者，见 0111
- 日期：2027-01-01

## 背景

1.0 方案第 2 节要求门户显示描述、许可证、主页、源码仓库、README 和依赖，这些信息都在包文件里（Maven 的 POM、npm 的 `package.json` 和 tarball、Go 的模块 zip 和 go.mod）。功能设计只规定了版本表的 `metadata` 列存格式元数据，没有规定这些展示用的字段放在哪里、什么时候提取。逐次请求时解析包文件要从 S3 读取，不可行。

## 决定

- **新的必需能力 `format.Details`**：`Prerelease`、`PackageView`（npm 的 dist-tags 和 `latest`）、`VersionNotice`（npm 的弃用说明、Go 的 retract）、`RefreshDetails`（从已存的文件重新提取一个版本）。三种格式都实现，`format.Required` 检查。
- **提取时机**：发布成功后由适配器调用 `engine.RecordDetails`，传入提取函数。Maven 在写入主 POM（扩展名 `pom`、没有分类器）时把内容留一份（最多 2 MiB）再解析；npm 在 `release` 里从刚写入的 tarball 读取 `package.json` 之外的 README（发布文档里的清单优先）；Go 在写入 zip 后读取根目录的 README 和 LICENSE，go.mod 取发布时的内容。Nexus 导入走同一段发布代码。提取失败只记告警日志和指标 `pkg_version_details_total{format,result}`，不影响发布。
- **重建**：`RefreshDetails` 从已存文件提取，结果必须与发布时一致，格式契约测试检查这一点。后续的 reindex 任务（工作流 A）直接调用它。
- **存储**：新表 `version_details`，每个版本一行，列 `description`、`license`、`homepage`、`repository_url`、`readme_html`、`readme_truncated`，依赖、弃用说明和 retract 放在 `extra` JSON 里。不放进 `version.metadata`：README 可能有几百 KiB，版本列表和协议路径都会读取 `version` 行，不应该带上它。
- **字段规范化**：`internal/pkgmeta` 统一截断长度（描述和弃用说明 2048 字符，许可证 255，URL 2048），URL 只保留 http 和 https，源码仓库地址把 `git+`、`git://`、`ssh://`、`git@host:path`、`scm:git:`、`github:` 等写法换成 https 网页地址，依赖最多 500 条。
- **许可证**：Maven 取 `<licenses>` 的名称；npm 取 `license`（SPDX 表达式、对象或数组）；Go 没有声明，按 LICENSE 文件内容识别常见许可证（Apache-2.0、MIT、BSD-2/3、ISC、MPL-2.0、GPL-2.0/3.0、LGPL-3.0），识别不了留空。
- **Go 的描述留空**：go.mod 没有描述字段，不从 README 猜。
- **proxy 仓库没有元数据**：proxy 的缓存文件不建包和版本记录，搜索和组件页本来就只覆盖 hosted 仓库，1.0 不为 proxy 提取。
- **升级前发布的版本**：没有 `version_details` 行时接口返回空字段，由 reindex 任务补齐。

## 后果

- 新增一种格式要多实现一个能力，清单见 `docs/adding-a-format.md`。
- 发布路径多一次读取：npm 和 Go 从 S3 读回刚写入的文件，Maven 只在内存里留 POM。文件都在刚写完的热路径上，代价可以接受。
- 提取失败的版本显示为空元数据，要靠日志和指标发现。
