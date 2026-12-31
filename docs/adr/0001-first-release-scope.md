# 0001 第一个版本的范围

- 状态：已接受
- 日期：2026-12-31

## 背景

功能设计的一期包含 Maven、Go、npm、Cargo 四种格式，支持 PostgreSQL 和 MySQL，登录支持 OIDC，并包含 Nexus 透传与迁移。第一个目标版本只要求 Maven 的上传、下载、查询完整可用，门户可以上传。

## 决定

第一个版本（0.1.0）包含：

- Maven 格式的 hosted、proxy、group 三种仓库，含快照、元数据生成、校验和、group 合并元数据、proxy 缓存与降级。
- 本地账号密码登录、会话、个人和组 Token、按组和仓库路径授权、审计日志。
- 门户：登录、强制改密码、仓库列表与客户端配置、目录浏览、搜索、组件详情、Maven 上传、Token 管理、仓库与用户与授权管理。
- 数据库只支持 PostgreSQL。

推迟到后续版本，各自开工时再按设计实现：

- MySQL 支持与对应的迁移目录、契约测试。
- OIDC 登录。
- Nexus 透传、双读与迁移工具。
- 清理策略、内部命名空间与防依赖混淆规则、webhook、立即清除。
- Go、npm、Cargo 及二期格式。
- Helm chart 与 `make release` 发布流程；第一个版本提供容器镜像构建文件和 systemd 部署样例。

## 后果

配置校验只接受 `postgres` 驱动；`migrations/mysql` 暂时为空。`make test-integration` 的 `DB` 参数目前只有 `postgres` 一个取值。
