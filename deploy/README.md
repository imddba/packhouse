# 部署

## 虚拟机（systemd）

1. 把 `packhouse` 二进制放到 `/usr/local/bin/`，创建系统用户 `packhouse`。
2. 复制 `systemd/packhouse.yaml` 到 `/etc/packhouse/packhouse.yaml` 并按环境修改；密钥放在 `/etc/packhouse/packhouse.env`（参考 `packhouse.env.example`，权限 0600）。
3. 首次部署执行一次初始化，创建桶、管理员和示例仓库：

   ```sh
   PKG_BOOTSTRAP_ADMIN_PASSWORD='...' packhouse --config /etc/packhouse/packhouse.yaml bootstrap --create-buckets --default-repositories
   ```

4. 安装 `systemd/packhouse.service` 到 `/etc/systemd/system/`，`systemctl enable --now packhouse`。服务启动前会自动执行数据库迁移。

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
