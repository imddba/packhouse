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

## 容器镜像

在仓库根目录构建：

```sh
docker build -f deploy/docker/Dockerfile --build-arg VERSION=$(git describe --tags --always) --build-arg COMMIT=$(git rev-parse --short HEAD) -t packhouse:dev .
```

镜像默认执行 `serve`，迁移和初始化用 `migrate`、`bootstrap` 子命令单独运行。Helm chart 推迟到后续版本，见 ADR 0001。
