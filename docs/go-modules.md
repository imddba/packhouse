# Go 模块：客户端配置与发布

仓库地址形如 `https://pkg.example.com/repository/<仓库名>/`。默认仓库：`go-hosted`（内部模块）、`go-proxy`（转发 `https://proxy.golang.org`）、`go-group`（先查 go-hosted，再查 go-proxy）。设计见功能设计 7.2，实现细节见 [ADR 0011](adr/0011-go-modules.md)。

## 客户端配置

```sh
go env -w GOPROXY=https://pkg.example.com/repository/go-group/
go env -w GONOSUMDB=git.example.com
```

- `GOPROXY` 只填本平台的 group 地址，不要追加 `,https://proxy.golang.org` 或 `,direct`，否则内部模块名会被发往公网。
- `GONOSUMDB` 填发布到平台的内部模块前缀，多个用逗号分隔；内部模块不在公网校验库里。公网模块的校验库查询经 group 的 `/sumdb/sum.golang.org/` 转发，内网不需要直连 `sum.golang.org`。
- 已迁到平台的内部模块前缀不要再放进 `GOPRIVATE` 或 `GONOPROXY`，否则 go 命令会绕过代理直连 Git。仍然直连 Git 的模块保留原来的 `GOPRIVATE`。
- 读取私有仓库时在 `~/.netrc` 里配置 Token（Basic 认证，密码填 Token）：

```
machine pkg.example.com login token password pkg_xxxxxxxx
```

## 发布

发布就是把 `@v/<版本>.mod` 和 `@v/<版本>.zip` 用 HTTP PUT 传到 hosted 仓库（或指定了写入成员的 group）。服务端校验 ZIP 结构、模块路径和主版本后缀，生成 `.info`；已发布的版本再次上传返回 409。

平台二进制自带发布工具，Token 需要对目标仓库有写权限。程序从 Packhouse 本身下载，不需要登录，也不需要访问 GitHub（ADR 0092）：

```sh
curl -fLo packhouse "https://pkg.example.com/downloads/packhouse-$(go env GOOS)-$(go env GOARCH)"
chmod +x packhouse
```

服务总是提供与自己同平台的构建（通常是 linux/amd64）；macOS 的构建由运维放进 `downloads.dir`，门户的 Go 使用手册和上传页列出当前实例实际提供的构建。

```sh
export PKG_TOKEN=pkg_xxxxxxxx
packhouse go-publish --repository https://pkg.example.com/repository/go-hosted/ --version v1.2.3 --dir .
```

- `--dir`：模块根目录（含 go.mod），默认当前目录；打包规则与 go 命令相同，子目录里的其他模块、`.git`、vendor 等不会打进去。
- `--version`：省略时取指向 HEAD 的 Git 标签；子目录里的模块取 `<子目录>/v1.2.3` 形式的标签。
- `--repository` 也可以用环境变量 `PKG_GO_REPOSITORY` 提供。

也可以直接用 curl：先 PUT `.mod`，再 PUT `.zip`（只传 `.zip` 时服务端用 ZIP 里的 go.mod 生成 `.mod`）。

```sh
curl -fsS -H "Authorization: Bearer $PKG_TOKEN" -T go.mod  "$REPO/git.example.com/team/lib/@v/v1.2.3.mod"
curl -fsS -H "Authorization: Bearer $PKG_TOKEN" -T lib.zip "$REPO/git.example.com/team/lib/@v/v1.2.3.zip"
```

模块路径里的大写字母在 URL 里写成 `!` 加小写字母，例如 `github.com/Team/Lib` 写成 `github.com/!team/!lib`。

## CI 模板

在打了版本标签的流水线里发布，`PKG_TOKEN` 存为 CI 的密钥变量。GitLab CI 示例：

```yaml
publish-go-module:
  stage: publish
  image: golang:1.27
  rules:
    - if: $CI_COMMIT_TAG =~ /^v\d+\.\d+\.\d+/
  variables:
    PKG_GO_REPOSITORY: https://pkg.example.com/repository/go-hosted/
    GOPROXY: https://pkg.example.com/repository/go-group/
    GONOSUMDB: git.example.com
  script:
    - curl -fsSL -o /usr/local/bin/packhouse https://pkg.example.com/downloads/packhouse-linux-amd64 && chmod +x /usr/local/bin/packhouse
    - go build ./... && go test ./...
    - packhouse go-publish --version "$CI_COMMIT_TAG"
```

GitHub Actions 示例：

```yaml
on:
  push:
    tags: ["v*"]
jobs:
  publish:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.27"
      - run: curl -fsSL -o /usr/local/bin/packhouse https://pkg.example.com/downloads/packhouse-linux-amd64 && chmod +x /usr/local/bin/packhouse
      - run: go test ./...
      - run: packhouse go-publish --version "${GITHUB_REF_NAME}"
        env:
          PKG_TOKEN: ${{ secrets.PKG_TOKEN }}
          PKG_GO_REPOSITORY: https://pkg.example.com/repository/go-hosted/
```

`packhouse` 二进制的下载地址按实际的发布位置替换；也可以在流水线镜像里预装。
