# 0006 表名、校验和字段与开发工具的细节

- 状态：已接受
- 日期：2026-12-31

## 决定

- 用户表命名为 `user_account`，授权表命名为 `access_grant`，避开 `user`、`grant` 这两个 SQL 保留字。
- `asset` 表除 SHA-256、SHA-1、MD5 外增加 `sha512` 列，用于直接响应 Maven 的 `.sha512` 请求。
- 数据访问层使用 GORM 的传统 API，不使用 GORM 的代码生成。
- S3 只创建一个客户端，按桶名区分；按桶配置连接池推迟到出现需要时。
- `make dev` 暂时用 `go run` 启动后端，不引入 air 自动重启，以减少开发依赖；后端改动后重新执行即可。
- 覆盖率门槛由仓库内的 `tools/covercheck` 按 `coverage.thresholds` 判断，统计时排除生成代码、`cmd/`、`tools/` 与测试辅助代码。
