# 0004 没有 Docker 时用本机安装的依赖

- 状态：已接受
- 日期：2026-12-31

## 背景

技术选型要求开发依赖用 Docker Compose 启动，集成测试和协议端到端测试用 testcontainers。目前的 Linux 开发机没有 Docker，磁盘空间也不足以安装。

## 决定

- `make dev`、`make down`、`make reset` 支持 `DEPS=compose|native`，检测到 docker 时默认 compose，否则 native。native 模式使用本机安装的 PostgreSQL 和 `weed` 二进制，由 `dev/native.sh` 启动 SeaweedFS。
- 集成测试暂时不使用 testcontainers，而是通过环境变量 `PKG_TEST_POSTGRES_DSN`、`PKG_TEST_S3_ENDPOINT`、`PKG_TEST_S3_ACCESS_KEY`、`PKG_TEST_S3_SECRET_KEY` 连接已经运行的依赖；每个测试创建独立的数据库和桶，结束后删除。集成测试用 `integration` 构建标签区分。
- 协议端到端测试暂时由 `test/e2e/formats/<格式>/run.sh` 用本机的客户端对运行中的服务执行，客户端版本写在各格式目录里。
- `compose.yaml` 按技术选型编写，供有 Docker 的开发机使用。

## 后果

有 Docker 的环境（包括 CI）就绪后，testkit 增加 testcontainers 启动方式：环境变量未设置时自动启动容器。测试代码本身不需要改动。
