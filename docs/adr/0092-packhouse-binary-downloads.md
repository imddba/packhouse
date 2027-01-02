# 0092 由服务本身提供 `packhouse` 程序下载

- 状态：已接受
- 日期：2027-01-02

## 背景

1.0 走查 P1-7：Go 用户发布模块用 `packhouse go-publish`，它在 `packhouse` 程序里，但使用手册只写了“向平台团队询问下载地址”。内网通常访问不了 GitHub，开发者拿不到程序，只能手工打 zip 或用 curl 上传。可选做法有三种：

1. 服务提供自己正在运行的程序（linux/amd64 或 linux/arm64）。
2. 发布流程把 darwin/linux 的 amd64/arm64 程序上传到一个 hosted “tools” 仓库。
3. 链接到 GitHub Release。

第 3 种内网不可用；第 2 种要求发布流水线能写生产实例，还要为裸文件维护一个仓库和上传步骤，新实例在上传之前没有下载。

## 决定

- **服务直接提供下载**：`GET|HEAD /downloads/packhouse-<os>-<arch>`（Windows 为 `packhouse-windows-<arch>.exe`），不需要登录，响应 `application/octet-stream`、`Content-Disposition: attachment; filename="packhouse"`、`Cache-Control: no-cache`，支持 Range 和条件请求。程序里没有任何机密，构建机和开发者的电脑常常还没有 Token，所以不要求认证。
- **正在运行的程序总是可下载**：用 `os.Executable()` 找到自身，按运行平台命名。不需要任何配置，服务升级后下载的自然就是同一版本。
- **其他平台放在 `downloads.dir`**：目录里名为 `packhouse-<os>-<arch>` 的普通文件一并提供，每次请求重新读目录，放入文件不用重启。与运行平台同名的文件被忽略，始终以正在运行的程序为准。默认空，只提供正在运行的程序。
- **发布物**：GoReleaser 增加 `cli` 构建，产出 `packhouse-linux-amd64`、`packhouse-linux-arm64`、`packhouse-darwin-amd64`、`packhouse-darwin-arm64` 四个裸程序，与部署包一起附在 Release 上、写进校验和文件。运维取部署包时一并取这几个文件，放进 `downloads.dir` 即可为 macOS 开发者提供下载。不提供 Windows 构建；Windows 用户用 WSL 或 curl 上传。
- **门户**：`/system/info` 增加 `downloads`（名称、os、arch、大小）。Go 使用手册的发布一节、Go 仓库页的客户端配置和上传页的 Go 表单显示 `curl -fLo packhouse "<base_url>/downloads/packhouse-$(go env GOOS)-$(go env GOARCH)"`，并列出本服务提供的全部构建；没有任何构建时提示向平台团队索取。
- 下载请求的访问日志和 `pkg_http_requests_total` 使用新的路由类别 `downloads`。

## 后果

- 部署后无需额外步骤，linux 上的 CI 和开发者就能下载与服务同版本的 `packhouse`；macOS 需要运维放入发布物一次，每次升级时替换。
- `downloads.dir` 里的文件与服务版本可能不一致，运维升级时要一起替换；`go-publish` 只用上传接口，旧版本通常仍然可用。
- 发布流水线多编译四个程序，Release 多四个文件。
