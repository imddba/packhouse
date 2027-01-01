# 0035 平滑退出和迁移锁

- 状态：已接受
- 日期：2027-01-01

## 背景

1.0 方案 4.6 要求收到 `SIGTERM` 后 `/readyz` 立即失败、等负载均衡摘除后再停止接收新请求，进行中的上传和下载完成后退出；并要求 `migrate` 用数据库锁防止多台同时迁移（ADR 0021 把迁移移出了 `ExecStartPre`）。以前的实现收到信号后立即 `Shutdown`，负载均衡在下一次健康检查之前仍会把请求发过来，这些请求会连接失败。

## 决定

- **新配置 `http.drain_delay`**，默认 10 秒。收到 `SIGTERM` 后：服务标记为排空，`/readyz` 立即返回 503 和 `{"status":"draining"}`（不再访问数据库和 S3），同时关闭 keep-alive，让已有的长连接在下一个响应后断开、重新经负载均衡建立；然后继续正常服务 `drain_delay`，等待通过注入的时钟。之后 `http.Server.Shutdown` 停止接收新连接，最多等 `http.shutdown_timeout` 让进行中的请求完成，超时返回错误，进程以非 0 退出。`drain_delay` 为 0 时跳过等待，开发配置这样设置。
- **`TimeoutStopSec`** 要大于 `drain_delay + shutdown_timeout`，单元文件用 90 秒，配置说明和部署手册里写明两者的关系。
- **迁移锁**：`migrate` 在执行 goose 之前，从连接池取一个专用连接加锁，迁移完成后释放，并丢弃这个连接（会话结束时数据库也会释放锁）。
  - PostgreSQL 用会话级 advisory lock（固定的锁号），作用范围是当前数据库；等待用 `lock_timeout` 控制。
  - MySQL 用 `GET_LOCK`，锁名是 `packhouse_migrate_` 加当前库名（MySQL 的命名锁是整个实例共享的，带库名后同一实例上的不同部署和并行的集成测试互不阻塞），等待用 `GET_LOCK` 的超时参数。
  - 先尝试不等待加锁，拿不到时打印“另一台正在迁移”，再等待 `--lock-wait`（默认 10 分钟，0 表示不等待）；超时返回 `ErrMigrationLocked`，命令以非 0 退出。拿到锁后 goose 会发现迁移已经执行过，什么也不做。
  - `migrate` 输出执行了几个迁移和当前的表结构版本；`migrate --check` 只检查表结构是否已是当前程序要求的版本，不迁移、不加锁。
- 这些 SQL 都在 `internal/store/sqlstore`，不依赖 goose 的 locker（它的 MySQL 实现是表锁加租约，需要额外的表）。

## 后果

- 重启一台要多花 `drain_delay`，换来升级和重启时负载均衡不会把请求发给正在退出的进程。
- 负载均衡的健康检查间隔乘失败次数超过 `drain_delay` 时仍会有请求落到正在关闭的进程上，部署手册要求按负载均衡的配置调整。
- 迁移锁只保护 `migrate` 子命令之间的并发；服务启动时只检查表结构版本，不加锁。
