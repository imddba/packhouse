# 0008 第二个版本的范围

- 状态：已接受
- 日期：2026-12-31

## 背景

第一个版本（0.1.0）只有 Maven，数据库只支持 PostgreSQL，见 ADR 0001。生产环境选用 MySQL，并希望 0.2 既能让 Maven 从 Nexus 切过来，又支持 Go 格式。

## 决定

第二个版本（0.2.0）包含：

- MySQL 支持：MySQL 的数据访问实现与迁移目录，集成测试在两种数据库上各跑一遍。
- Maven 在生产上替换 Nexus 所需的功能：Nexus 透传、双读与迁移任务，OIDC 登录，内部命名空间与防依赖混淆规则。
- 门户的立即清除与 webhook。
- Go 格式的 hosted、proxy、group 仓库。

开发顺序按上面列出的先后。MySQL 排在最前，是为了让后续每项改动都同时写成两种数据库的实现。

仍然推迟：npm、Cargo 与二期格式，清理策略，配置文件导入导出，存储位置迁移任务，Helm chart 与 `make release`。

## 后果

ADR 0001 里推迟的 MySQL、OIDC、Nexus 迁移、命名空间规则、webhook、立即清除和 Go 格式在这个版本完成。
