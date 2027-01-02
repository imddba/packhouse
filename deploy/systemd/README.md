# Packhouse 部署手册（虚拟机 + systemd）

本文件随部署包 `packhouse-<版本>-linux-<架构>.tar.gz` 发布。部署包的目录：

| 路径 | 内容 |
| --- | --- |
| `bin/packhouse` | 静态链接的二进制，关闭 CGO，门户已嵌入，不依赖系统库 |
| `systemd/packhouse.service` | 服务单元：专用用户、沙箱选项、文件句柄上限、平滑退出超时；不在启动前执行迁移 |
| `config/packhouse.yaml` | 生产配置样例，按 MySQL 写 |
| `config/packhouse.env.example` | 密钥样例，安装后权限 0600 |
| `scripts/install.sh` | 首次安装 |
| `scripts/upgrade.sh` | 升级 |
| `scripts/rollback.sh` | 回滚到上一个版本 |
| `scripts/check.sh` | 部署后检查 |
| `CHANGELOG.md` | 变更日志 |

运维手册（扩缩容、备份恢复、故障处理、应急管理员、迁移切换）另行维护；本文只覆盖一台虚拟机上的安装、配置、升级和回滚。

## 1. 前置条件

- 任何带 systemd 240 以上的 Linux 发行版，amd64 或 arm64；脚本需要 bash、curl、tar、sha256sum、runuser、useradd（发行版默认都有）。
- MySQL 8.4（或 8.0 以上），库和账号由 DBA 提供，账号需要建表、改表、建索引的权限；字符集 `utf8mb4`。也可以用 PostgreSQL 15 以上，把 `database.driver` 改成 `postgres`。
- SeaweedFS 的 S3 接口和专用密钥；桶按功能设计 5.1 由存储团队预先创建（名字是 `s3.bucket_prefix` 加仓库类型），允许自动建桶时安装用 `--create-buckets`。
- 负载均衡终止 TLS，健康检查配置为 `GET /readyz`，返回 200 才转发；建议间隔 5 秒、连续 2 次失败摘除。
- 单个文件上限 1 GiB（仓库的 `max_file_size` 默认值）：负载均衡的请求体上限和超时要放得下 1 GiB 的上传；Go 和 npm 的发布会先落到服务的私有 `/tmp`，系统盘至少留出“并发发布数 × 1 GiB”的空间。
- 至少 2 台虚拟机（建议各 4 核 8 GB），共用同一个数据库和 S3。

## 2. 安装目录

| 路径 | 说明 |
| --- | --- |
| `/opt/packhouse/releases/<版本>/` | 每个版本解压后的部署包，保留最近 3 个 |
| `/opt/packhouse/current` | 指向正在运行的版本 |
| `/opt/packhouse/previous` | 指向上一次升级前的版本，`rollback.sh` 用它 |
| `/usr/local/bin/packhouse` | 指向 `current/bin/packhouse`，方便手工执行子命令 |
| `/etc/packhouse/packhouse.yaml` | 配置，`root:packhouse` 0640 |
| `/etc/packhouse/packhouse.env` | 密钥，`root:root` 0600，由 systemd 读取后传给服务 |
| `/etc/systemd/system/packhouse.service` | 服务单元，从 `current/systemd/` 安装 |
| `/var/lib/packhouse` | 服务的工作目录（systemd `StateDirectory`），目前不存数据 |

服务以系统用户 `packhouse` 运行，除 `/var/lib/packhouse` 和私有 `/tmp` 外整个文件系统只读。日志是 JSON，写到标准输出，由 journald 接管：`journalctl -u packhouse -f`。

## 3. 首次安装

```sh
tar -xzf packhouse-<版本>-linux-amd64.tar.gz
cd packhouse-<版本>-linux-amd64
sha256sum -c --ignore-missing ../packhouse-<版本>-checksums.txt
sudo scripts/install.sh
```

第一次执行时 `install.sh` 创建用户和目录，放好二进制和单元文件，把配置样例复制到 `/etc/packhouse/`，列出还没有修改的项后退出（退出码 3）。按第 4 节填好后再执行一次：

```sh
sudo PKG_BOOTSTRAP_ADMIN_PASSWORD='<初始管理员密码>' scripts/install.sh
```

第二次执行会运行 `migrate` 和 `bootstrap`（创建默认仓库和管理员 `admin`，首次登录必须改密码），然后启动服务并运行 `check.sh`。在终端里执行且没有设置 `PKG_BOOTSTRAP_ADMIN_PASSWORD` 时会提示输入，留空则不创建本地管理员（只用单点登录时）。

| 参数 | 作用 |
| --- | --- |
| `--create-buckets` | 允许 bootstrap 创建缺少的桶 |
| `--no-default-repositories` | 不创建各格式的默认仓库 |
| `--no-start` | 只迁移和初始化，不启用、不启动服务 |

`install.sh` 可以重复执行：已有的配置不会被覆盖，迁移和 bootstrap 没有变化时什么也不做，服务已经在运行时不会重启。已经装了别的版本时它会拒绝执行，请用 `upgrade.sh`。

多台部署时每台都执行一遍 `install.sh`；迁移有数据库锁，同时执行时后到的等待先到的完成。

## 4. 配置

配置文件加环境变量覆盖，环境变量名是 `PKG_` 加大写的配置键（`.` 换成 `_`）。全部配置项、默认值和说明：

```sh
packhouse config-reference
```

**必须修改的项**（样例里写着 `CHANGE_ME`，`install.sh` 在它们改完之前不会继续）：

| 配置 | 位置 | 说明 |
| --- | --- | --- |
| `http.base_url` | packhouse.yaml | 客户端访问的 https 地址，用来生成元数据里的下载链接 |
| `s3.endpoint` | packhouse.yaml | SeaweedFS 的 S3 地址 |
| `auth.emergency_networks` | packhouse.yaml | 应急管理员允许登录的管理网段；不需要应急管理员时把 `auth.emergency_admin` 也清空 |
| `auth.oidc.issuer` | packhouse.yaml | 启用单点登录时填写，并把 `auth.oidc.enabled` 改成 `true` |
| `PKG_DATABASE_DSN` | packhouse.env | MySQL：`user:pass@tcp(host:3306)/packhouse?tls=preferred`；PostgreSQL：`postgres://user:pass@host:5432/packhouse?sslmode=require` |
| `PKG_S3_ACCESS_KEY`、`PKG_S3_SECRET_KEY` | packhouse.env | S3 密钥 |
| `PKG_AUTH_OIDC_CLIENT_SECRET` | packhouse.env | 单点登录的客户端密钥，不用时留空 |

**按环境确认的项**：

| 配置 | 样例值 | 说明 |
| --- | --- | --- |
| `s3.bucket_prefix` | `pkg-` | 与存储团队建桶时用的前缀一致 |
| `auth.admin_group` | `pkg-admins` | 平台管理员组，可以直接写 SSO 里的组名 |
| `database.max_open_conns` | `40` | 每台的连接数上限，所有副本加起来不能超过数据库允许的连接数 |
| `http.drain_delay` | `15s` | 收到 SIGTERM 后 `/readyz` 立即返回 503，继续服务这么久，让负载均衡摘除；不小于健康检查间隔 × 失败次数 |
| `http.shutdown_timeout` | `60s` | 摘除后等待进行中的上传和下载完成的时间 |
| `s3.connect_timeout`、`s3.response_timeout`、`s3.max_attempts` | `5s`、`20s`、`3` | S3 不响应时每次尝试最多等连接超时加响应超时，共尝试 `max_attempts` 次，之后返回 503；默认最坏约 75 秒。存储较慢、大文件多时调大响应超时，见运维手册 3.3 |
| `downloads.dir` | 空 | 放 Release 附带的 `packhouse-darwin-*` 等构建，供 Go 用户下载 `go-publish`；正在运行的构建不用放，见运维手册 4.4 |
| `monitoring.grafana_url` | 空 | Grafana 地址，门户管理概览页据此链接看板 |
| `jobs.time_zone`、`jobs.daily_at` | `Asia/Shanghai`、`03:00` | 每日后台任务（清理策略、元数据导出、审计分区、巡检）的开始时间；后台任务由各副本通过数据库租约协调，同一时间只在一台上执行 |

平滑退出的总时长是 `drain_delay + shutdown_timeout`，单元文件的 `TimeoutStopSec`（90 秒）必须比它大，超过后 systemd 强制结束进程。调大这两个配置时用 `systemctl edit packhouse` 同时调大 `TimeoutStopSec`。

改配置后执行 `systemctl restart packhouse` 生效；多台时逐台重启。

单点登录的配置见仓库里的 `deploy/README.md`（回调地址、组声明、登录方式切换）。

## 5. 升级

每个版本的表结构变更都兼容上一个版本的程序，所以可以先迁移、再逐台替换二进制，升级期间服务不中断。

**单台**：

```sh
sudo /opt/packhouse/current/scripts/upgrade.sh /path/to/packhouse-<新版本>-linux-amd64.tar.gz
```

`upgrade.sh` 依次：用同目录下的 `*checksums.txt` 校验部署包（也可以 `--checksums FILE` 指定），解压并确认新二进制能在本机运行，用新版本执行一次 `migrate`（旧版本继续服务），把 `previous` 指向当前版本、`current` 指向新版本，更新单元文件，`systemctl restart`，等 `/readyz` 就绪后运行 `check.sh`。已经是这个版本时什么也不做。

**多台**：

1. 在第一台执行 `upgrade.sh`，它会迁移表结构并重启这一台。
2. 其余每台依次执行 `upgrade.sh --skip-migrate`：它先确认表结构已经迁移过（`packhouse migrate --check`），再替换和重启。
3. 一台就绪（`check.sh` 通过、负载均衡显示健康）后再升级下一台。

重启时服务先让 `/readyz` 返回 503，等 `http.drain_delay` 让负载均衡摘除，然后停止接收新连接，等进行中的请求完成后退出，新进程启动并通过 `/readyz` 后负载均衡重新加入。负载均衡不能配置 `/readyz` 时，升级前先在负载均衡上手工摘除这一台，`check.sh` 通过后再加回。

在多台上误同时执行迁移也没有问题：`migrate` 持有数据库锁（PostgreSQL 的 advisory lock、MySQL 的 `GET_LOCK`），后到的最多等 10 分钟（`--lock-wait`），锁释放后发现没有要执行的迁移就直接结束。

| 参数 | 作用 |
| --- | --- |
| `--skip-migrate` | 不迁移，只检查表结构已是最新；多台时第二台起使用 |
| `--checksums FILE` | 指定校验和文件 |
| `--skip-verify` | 不校验（不建议） |
| `--no-restart` | 只替换，不重启 |

## 6. 回滚

```sh
sudo /opt/packhouse/current/scripts/rollback.sh
```

`rollback.sh` 把 `current` 指回 `previous`（两者互换，可以再回滚回来），安装那个版本的单元文件并重启。**数据库不回滚**：goose 的 down 迁移不在生产上执行。因此：

- 回滚到上一个次版本及以内是安全的：每个版本的表结构都兼容上一个版本的程序。
- 跨两个以上次版本，或者发布说明里写明“不可回滚”的版本，不能用 `rollback.sh` 回滚，`rollback.sh` 会给出警告。这时只能从备份恢复数据库，按运维手册处理。
- 多台时逐台执行 `rollback.sh`，每台就绪后再处理下一台。

## 7. 部署后检查

```sh
sudo /opt/packhouse/current/scripts/check.sh
```

检查服务状态和开机自启、`/readyz`（数据库和每个桶的连通性）、运行中的版本与 `current` 是否一致，任何一项失败时退出码非 0。`PKG_CHECK_URL` 可以指定检查的地址，默认按配置的 `http.listen` 访问本机。

## 8. 备份

- 数据库：由 DBA 负责（MySQL 主从、每日全量加 binlog 归档），RPO 5 分钟。
- 文件：SeaweedFS 多副本；hosted 桶可以由存储团队做跨集群复制。
- 本机没有需要备份的状态；`/etc/packhouse/` 下的配置和密钥放进配置管理系统。

## 9. 监控

- 指标：`GET /metrics`（Prometheus 格式），每台单独抓取。
- 存活：`GET /healthz`；就绪：`GET /readyz`，平滑退出期间返回 `{"status":"draining"}` 和 503。
- 日志：`journalctl -u packhouse`，JSON，每个请求一行访问日志，带 `request_id`。

## 10. 常见问题

| 现象 | 处理 |
| --- | --- |
| 启动失败，日志里有 `database schema version ... is older than required` | 表结构没有迁移：在任意一台执行 `upgrade.sh`（不带 `--skip-migrate`）或 `runuser -u packhouse -- packhouse --config /etc/packhouse/packhouse.yaml migrate`（需要先导出 packhouse.env 里的变量） |
| `migrate` 报 `another packhouse migrate holds the migration lock` | 另一台正在迁移且超过了 `--lock-wait`；确认那一台的迁移结束后重试 |
| `check.sh` 报某个桶不可达 | 桶不存在或密钥没有权限：联系存储团队，或在允许时用 `install.sh --create-buckets` |
| `/readyz` 一直 503 且返回 `draining` | 进程正在退出；等 `systemctl status packhouse` 显示重新启动 |
| 停止时被 systemd 强制结束 | `drain_delay + shutdown_timeout` 超过了 `TimeoutStopSec`，按第 4 节调整 |
