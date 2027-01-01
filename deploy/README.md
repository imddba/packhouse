# 部署

## 虚拟机（systemd）

正式交付物是部署包 `packhouse-<版本>-linux-<架构>.tar.gz`（附 SHA-256 校验和文件），由 `make release` 构建到 `dist/`，`make release-snapshot` 可以在不打标签的情况下构建一份试用。部署包的内容来自 `deploy/systemd/`：

| 仓库里的路径 | 部署包里的路径 |
| --- | --- |
| `deploy/systemd/README.md` | `README.md`，部署手册：前置条件、安装、配置、升级、回滚、检查 |
| `deploy/systemd/systemd/packhouse.service` | `systemd/packhouse.service` |
| `deploy/systemd/config/` | `config/`，生产配置样例（MySQL）和密钥样例 |
| `deploy/systemd/scripts/` | `scripts/`，`install.sh`、`upgrade.sh`、`rollback.sh`、`check.sh` |

步骤见 [部署手册](systemd/README.md)。服务单元不在启动前执行迁移，迁移由 `install.sh`、`upgrade.sh` 在一台机器上执行一次，`migrate` 用数据库锁防止并发执行（ADR 0021）。`make test-deploy` 在容器里用 systemd 跑一遍安装、升级、回滚和平滑退出。

全部配置项和环境变量见 `packhouse config-reference`。

### 单点登录（OIDC）

在身份提供方注册一个授权码流程的客户端，回调地址填 `<http.base_url>/api/v1/auth/oidc/callback`（或 `auth.oidc.redirect_url`），ID Token 里要带用户名声明（默认 `preferred_username`）和组声明（默认 `groups`，有的提供方需要在 `auth.oidc.scopes` 里加 `groups`）。配置 `auth.oidc.enabled`、`auth.oidc.issuer`、`auth.oidc.client_id`，客户端密钥放进环境变量 `PKG_AUTH_OIDC_CLIENT_SECRET`。`auth.admin_group` 可以直接写 SSO 里的组名。

上线后由管理员在门户“用户”页切换登录方式；配置里的 `auth.local.enabled`、`auth.oidc.enabled` 只决定第一次启动时的状态。关闭账号密码登录前，建议配置 `auth.emergency_admin` 和 `auth.emergency_networks`，应急管理员从管理网段打开 `/login?local=1` 登录。细节见 [ADR 0013](../docs/adr/0013-oidc-login.md)。

## 容器镜像

在仓库根目录构建：

```sh
docker build -f deploy/docker/Dockerfile --build-arg VERSION=$(git describe --tags --always) --build-arg COMMIT=$(git rev-parse --short HEAD) -t packhouse:dev .
```

镜像默认执行 `serve`，迁移和初始化用 `migrate`、`bootstrap` 子命令单独运行。Helm chart 推迟到后续版本，见 ADR 0001。
