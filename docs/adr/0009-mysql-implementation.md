# 0009 MySQL 实现的细节

- 状态：已接受
- 日期：2026-12-31

## 背景

功能设计 5.7 节要求 PostgreSQL 和 MySQL 功能相同，MySQL 最低支持 8.0，名称和路径列用 `utf8mb4_bin`，审计表按月分区。实现时有几处需要细化或偏离。

## 决定

- **排序规则用 `utf8mb4_0900_bin`**，不用 `utf8mb4_bin`。后者是 PAD SPACE 排序规则，比较时忽略末尾空格，`a` 与 `a ` 会被唯一约束视为重复；前者是 NO PAD，按码点比较，与 PostgreSQL 的 `COLLATE "C"` 和 Go 的字节序一致。所有表的默认排序规则都设为它。
- **最低版本是 MySQL 8.0.19**：插入或更新用 `INSERT … AS excluded ON DUPLICATE KEY UPDATE`（8.0.19 起支持行别名，`VALUES()` 函数已弃用），JSON 列的默认值用表达式（8.0.13 起）。推荐版本仍是 8.4 LTS，开发和测试都用 8.4。
- **连接参数由程序强制设置**：`parseTime`、UTC 时区、`clientFoundRows`、会话的 `transaction_isolation = READ-COMMITTED` 和 `collation_connection = utf8mb4_0900_bin`。DSN 里写了相反的值也会被覆盖。`clientFoundRows` 让 UPDATE 返回匹配行数，与 PostgreSQL 一致。
- **插入或更新返回 ID**：PostgreSQL 用 `RETURNING id`；MySQL 用 `id = LAST_INSERT_ID(id)` 后在同一个事务里读 `LAST_INSERT_ID()`。
- **代理回源租约**两种数据库用同一套语句：先条件 UPDATE 抢占，没有匹配行时 INSERT，唯一约束冲突说明别的副本刚创建，视为没抢到。
- **LIKE 的转义字符用 `!`**：MySQL 的字符串字面量里反斜杠是转义符，`ESCAPE '\'` 在两种数据库上写法不同。
- **未设置的时间写 NULL**：MySQL 的 `DATETIME` 不接受 Go 的零值时间。
- **死锁自动重试**：事务遇到 PostgreSQL 的 40P01、40001 或 MySQL 的 1213 时最多执行三次。
- **审计表暂不分区**：PostgreSQL 目前也只有默认分区，按月建分区的后台任务还没有实现；实现时两种数据库一起改。
- **迁移版本号一致**由单元测试检查，替代技术选型里的 CI 脚本。表结构与 GORM 模型的比对测试暂未实现。
- **集成测试**通过 `PKG_TEST_DB=postgres|mysql` 选择数据库，MySQL 的管理连接由 `PKG_TEST_MYSQL_DSN` 提供；每个测试新建数据库并执行迁移，不使用技术选型里的表结构导出文件。`make test-integration` 和 `make cover` 默认两种都跑，`DB=` 可以只跑一种。
- **开发环境**：`compose.yaml` 增加 MySQL 8.4，`make dev DB=mysql` 用环境变量把开发配置切到 MySQL。没有 Docker 时 `dev/native.sh` 检查本机的 MySQL。

## 后果

MySQL 8.0.0 到 8.0.18 不受支持，部署文档需要写明。`make check` 需要同时有 PostgreSQL 和 MySQL。
