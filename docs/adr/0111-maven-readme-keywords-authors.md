# 0111 Maven 从主构件 jar 取 README，各格式提取 keywords 和作者

- 状态：已接受
- 日期：2027-01-02

## 背景

走查 P2-1：Maven 包页面没有 README，ADR 0030 只解析主 POM；npm 的 `keywords`、`author` 和 Maven 的 `developers` 都没有提取，`make try` 在包里写了也看不到。很多内部 Maven 项目把 README 放进 jar（`src/main/resources` 下的 `README.md` 或 `META-INF/README.md`），发布时已经在仓库里。

## 决定

- **Maven README**：主构件 jar（扩展名 `jar`、没有分类器）根目录的 `README.md`、`README.markdown`、`README`、`README.txt` 优先，其次是 `META-INF/` 下的同名文件，文件名不区分大小写。
  - 用 ADR 0064 的 `engine.BlockReader` 按范围读 jar 的中央目录和这一个文件，不下载整个 jar；README 最多读 256 KiB，按 ADR 0031 渲染和过滤，相对链接指向 POM 的 `scm` 地址。
  - 主 POM 写入时顺带找这个版本已有的主 jar；主 jar 写入时如果版本已有主 POM，就从 POM 和 jar 重新提取。`mvn deploy` 先传 jar 再传 POM，Gradle 和门户上传的顺序不固定，两种顺序结果相同。`RefreshDetails` 走同一段代码，reindex 的结果与发布时一致。
  - jar 不是合法的 zip、读取失败或没有 README 时，仍按原来只用 POM 的元数据，不算提取失败。
  - 快照版本取最新的时间戳快照的 POM 和 jar。
- **keywords 和作者**：
  - npm：`keywords`（数组，或按逗号和空白拆分的字符串）；作者取 `author`（字符串去掉 `(url)` 部分，对象取 `name` 和 `email`），没有 `author` 时取 `maintainers`。
  - Maven：`developers` 的每一项，取 `name`（没有时取 `id`）和 `email`；POM 没有 keywords。
  - Go 没有对应的声明，两项留空。
  - 写成 `名字 <邮箱>`，只有其一时只写其一。`pkgmeta.Normalize` 去重（不区分大小写）、截断：最多 50 个 keyword、每个 64 字符，最多 20 个作者、每个 255 字符。
- **存储**：放进 `version_details.extra` 的 JSON（`keywords`、`authors`），不加列。滚动升级期间旧版本的副本读写 `extra` 时忽略不认识的键，新副本读到旧数据时两项为空。
- **接口和门户**：`VersionDetails` 新增可选的 `keywords`、`authors` 数组，没有时不返回。包页面的概况卡片显示作者和 keywords，keyword 链接到以它为搜索词的搜索页。

## 后果

- Maven 包页面在 jar 带 README 时显示 README；写入主 jar 时多一次按版本列文件的查询和几次 S3 范围请求。
- 已发布的版本运行一次 reindex 后补上 README、keywords 和作者。
- keywords 参与搜索的方式见 ADR 0112。
