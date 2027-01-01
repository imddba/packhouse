# npm：客户端配置与发布

仓库地址形如 `https://pkg.example.com/repository/<仓库名>/`。默认仓库：`npm-hosted`（内部包）、`npm-proxy`（转发 `https://registry.npmjs.org`）、`npm-group`（先查 npm-hosted，再查 npm-proxy，发布写入 npm-hosted）。设计见功能设计 7.3，实现细节见 [ADR 0017](adr/0017-npm.md)。

## 客户端配置

项目或用户目录的 `.npmrc`：

```ini
registry=https://pkg.example.com/repository/npm-group/
//pkg.example.com/repository/npm-group/:_authToken=${PKG_TOKEN}
```

- `registry` 只填本平台的 group 地址。不要给内部 scope 单独配置公网地址，否则内部包名会被发往公网。
- Token 在门户的“访问令牌”页面创建，读私有仓库需要 read，发布需要 write，撤销需要 delete。`_authToken` 行的地址必须与 `registry` 一致（含结尾的 `/`）。
- 不支持 `npm login`、`npm adduser`、`npm token`，Token 只在门户管理。
- 包描述里的 tarball 下载地址是绝对地址，由服务端配置的对外地址 `http.base_url` 生成，客户端必须能访问这个地址。客户端用别的地址访问平台时（例如开发时从容器里经 `host.docker.internal` 访问，而 `base_url` 是 `http://localhost:8080`），在 `.npmrc` 里加 `replace-registry-host=always`，npm 会把 tarball 地址的主机换成 `registry` 的主机。
- pnpm 和 yarn 1 读取同一份 `.npmrc`。yarn 2 及以上在 `.yarnrc.yml` 里设置 `npmRegistryServer` 和 `npmAuthToken`。

## 发布

内部包使用登记过的 scope（例如 `@company`），先在门户“命名空间”页面登记。`package.json`：

```json
{
  "name": "@company/ui",
  "version": "1.2.0",
  "publishConfig": { "registry": "https://pkg.example.com/repository/npm-group/" }
}
```

```sh
npm publish                    # 发布并把 latest 指向这个版本
npm publish --tag beta         # 预发布版或低于 latest 的版本要带 --tag
```

- 已发布的版本不能覆盖，再次发布返回 409。和 npm 官方注册表一样，版本号不能复用：撤销或清除之后再用同一版本号发布也返回 409，请发布新版本。撤销进回收站的版本可以由管理员在门户里恢复。
- 发布一个新包名（不在已登记的命名空间里）前，平台会查上游；公网上已有同名包时拒绝发布，提示登记内部命名空间。
- hosted 仓库可以限制允许的 scope，以及是否接受不带 scope 的包（仓库设置里的 `allowed_scopes`、`allow_unscoped`）。
- 门户的上传页面也可以上传 `npm pack` 生成的 `.tgz`，服务端从 `package/package.json` 读出包名和版本。
- 脚本里也可以直接 PUT tarball：`curl -fsS -H "Authorization: Bearer $PKG_TOKEN" -T ui-1.2.0.tgz "$REPO/@company/ui/-/ui-1.2.0.tgz"`。

## 其他命令

| 命令 | 支持情况 |
| --- | --- |
| `npm install`、`pnpm install`、`yarn install` | 支持，group 合并 hosted 和上游的版本 |
| `npm dist-tag add/rm/ls` | 支持，`latest` 不能删除，只能改指其他版本 |
| `npm deprecate` | 支持，门户组件页的版本状态显示为 deprecated，用空消息取消 |
| `npm unpublish <包>@<版本>`、`npm unpublish <包> --force` | 支持，需要 delete 权限，文件进回收站 |
| `npm search` | 搜索平台里的内部包（hosted 仓库），不搜公网 |
| `npm audit` | 转发给上游注册表，不带 Token；上游不可用或仅缓存模式时报错，不会显示“没有漏洞” |
| `npm whoami`、`npm ping` | 支持 |
| `npm login`、`npm token`、`npm owner`、`npm access`、`npm star`、`npm org`、`npm team` | 不支持，返回明确的错误 |

## 同名屏蔽

npm-hosted 里有某个包名时，经 npm-group 解析这个包名只看 hosted 的版本，上游同名包的版本不会出现，防止依赖混淆。hosted 的版本全部撤销后屏蔽自动解除。需要让上游版本继续出现时，管理员在 group 的设置里加例外（如 `@vendor/*`）或关闭屏蔽。

## 访问不到 registry.npmjs.org

把 `npm-proxy` 的上游改成镜像，例如 `https://registry.npmmirror.com`（门户“管理 → 仓库”，或 bootstrap 时 `--npm-upstream`）。`npm audit` 依赖上游的安全接口，镜像不提供时会报错。
