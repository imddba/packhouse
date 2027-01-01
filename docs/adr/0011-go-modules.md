# 0011 Go 模块仓库的实现细节

- 状态：已接受；上传接口路径被 0015 修改为 `POST /api/v1/repositories/{name}/upload`
- 日期：2026-12-31

## 背景

ADR 0008 把 Go 格式的 hosted、proxy、group 仓库放进 0.2。功能设计 7.2 只给出了接口和原则，有几处需要细化，个别地方与设计的字面写法不同。

## 决定

- **适配器包名**：`internal/adapter/gomod`，格式标识仍是 `go`。`go` 不能作为包名。
- **不改表结构**：模块路径作为包名，版本写进 version 表；`.mod` 和 `.zip` 各是一个 asset，路径与请求路径相同，即大写字母编码成 `!x` 的形式，例如 `git.example.com/!team/lib/@v/v1.2.0.zip`。
- **`.info` 不落盘**：设计 5.1 的键示例写了同目录有 `.info`。实现里 hosted 的 `.info`、`@v/list`、`@latest` 都由数据库生成：读一个模块 `@v/` 目录下的 asset（按父目录哈希走索引，上限 20000 行），只随这个模块的版本数增长。`.info` 的 Time 取 `.zip` 的入库时间；伪版本取版本号里的时间戳，与 proxy.golang.org 一致。
- **`.zip` 是发布的提交点**：版本只有在 `.zip` 和 `.mod` 都可见后才出现在列表里。`.zip` 发布前可以重复上传 `.mod`（覆盖），方便上传中途失败后重试；`.zip` 发布后，禁止覆盖的仓库对 `.mod` 和 `.zip` 的再次上传都返回 409。只上传 `.zip` 也可以，服务端从 ZIP 里的 go.mod 生成 `.mod`，ZIP 里没有 go.mod 时按 go 命令的规则生成 `module <路径>`。
- **发布校验**：版本必须是规范的语义化版本（`module.CanonicalVersion`），模块路径与主版本后缀匹配（`module.Check`），`+incompatible` 只允许用在没有主版本后缀的 v2 及以上版本且 ZIP 里不能有 go.mod；ZIP 用 `golang.org/x/mod/zip.CheckZip` 校验（前缀 `<模块>@<版本>/`、文件名、大小、大小写冲突），go.mod 的 module 指令必须等于模块路径，已上传的 `.mod` 必须与 ZIP 里的 go.mod 逐字节相同。ZIP 先落到本机临时文件再校验，不占内存；上限取 500 MB（Go 的限制）与仓库单文件上限中较小的一个。仓库的版本策略（正式版/快照）只对 Maven 生效。
- **版本列表与 latest**：`@v/list` 不含伪版本（GOPROXY 协议要求）。`@latest` 选正式版中最高的，没有正式版时选预发布版中最高的，都没有时选伪版本中最高的。group 合并各成员的 `@v/list` 后按语义化版本排序；`@latest` 先取各成员的结果，再按同样的规则挑一个，原样返回那个成员的响应体。
- **proxy**：只转发上游 GOPROXY（默认 `https://proxy.golang.org`）。`@v/list`、`@latest` 和非规范版本的 `.info`（如 `@v/master.info`，用于解析分支）按可变内容缓存；规范版本的 `.info`、`.mod`、`.zip` 不可变。
- **校验库**：`/sumdb/<名称>/supported` 由 proxy 仓库直接应答 200；`latest`、`lookup/...`、`tile/...` 原样转发到上游校验库，不缓存（go 命令自己在模块缓存里缓存）。名称和地址按 proxy 仓库配置（`sumdb_name`、`sumdb_url`，默认 `sum.golang.org` 和 `https://sum.golang.org`），转发不带 proxy 仓库的上游凭证，熔断和并发上限与 GOPROXY 上游分开计算。group 把请求交给第一个名称匹配的 proxy 成员；hosted 不提供校验库。仅缓存模式的 proxy 不转发校验库请求。
- **内部命名空间规则**：ADR 0010 的命名空间对 Go 同样生效。校验库的 `lookup` 请求先经过 `gomod.SumDBPolicy` 判断，默认实现 `gomod.NamespaceSumDB` 对已批准的 Go 命名空间里的模块返回 403，提示把前缀加进 `GONOSUMDB`；内部命名空间不回源（3.4 规则一）由引擎统一处理；向 hosted 发布新模块前查上游（规则三）用上游的 `<转义后的模块路径>/@v/list` 探测，上游返回 200（包括只有伪版本时的空列表）即视为同名模块存在。
- **发布工具**：`packhouse go-publish` 是服务端二进制的子命令，用 `golang.org/x/mod/zip.CreateFromDir` 打包目录，版本取 `--version`，省略时取指向 HEAD 的 Git 标签（子目录模块取 `<子目录>/vX.Y.Z` 形式的标签），先传 `.mod` 再传 `.zip`，Token 从环境变量 `PKG_TOKEN` 读取并以 Bearer 发送。
- **门户上传**：`POST /api/v1/repositories/{name}/go/upload`，表单字段 `module`、`version`、可选的 `mod` 和必填的 `zip`，走与 PUT 相同的发布逻辑。
- **默认仓库**：bootstrap 的 `--default-repositories` 同时创建 `go-hosted`（禁止覆盖）、`go-proxy` 和 `go-group`（写入成员 `go-hosted`），并检查 `<前缀>go-hosted` 桶；`--go-upstream`、`--go-sumdb-url` 可改上游。
- **指标**：新增 `pkg_publishes_total{repo,format,kind,result}`，校验库转发计入 `pkg_upstream_fetches_total`（result 为 `forwarded`、`not_found`、`error`）。

## 后果

已经用旧版 bootstrap 部署的环境再次执行 `bootstrap --default-repositories` 时需要 `<前缀>go-hosted` 桶。内部模块的前缀需要先登记为 Go 命名空间，否则发布时会按规则三查上游，查询校验库时也不会被拒绝。
