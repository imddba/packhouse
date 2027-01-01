# 0023 审计日志的按月分区与保留期

- 状态：已接受
- 日期：2027-01-01

## 背景

功能设计 8.2 要求审计日志按月分区、保留 1 年。PostgreSQL 的 `audit_log` 从第一个迁移起就是按 `occurred_at` 的范围分区表，但只有一个 DEFAULT 分区；MySQL 的 `audit_log` 没有分区（ADR 0009）。需要定下来分区由谁创建、过期数据怎样删除，以及 MySQL 用分区还是分批删除。

## 决定

- **任务**：后台任务 `audit_partitions`（ADR 0022 的框架）每天运行一次，确保当月和之后 `audit.partitions_ahead`（2）个月的分区存在，删除整月都早于 `audit.retention`（8760 小时，即 365 天）的分区。
- **PostgreSQL**：月分区名为 `audit_log_pYYYYMM`，范围是 UTC 的自然月。创建时在一个事务里建表（`LIKE audit_log`），把 DEFAULT 分区里落在这个月的行搬过去，再 `ATTACH PARTITION`，这样升级前已写进 DEFAULT 分区的行也会归入月分区。分区提前创建，正常情况下 DEFAULT 分区里没有新行，`ATTACH` 扫描它很快。过期分区直接 `DROP TABLE`。DEFAULT 分区里仍有早于保留期的行（比如任务长期停用时写入的）按批删除，每批 `jobs.batch_size` 行。
- **MySQL**：选择分区而不是分批删除。迁移 00009 把 `audit_log` 改为 `PARTITION BY RANGE COLUMNS (occurred_at)`，只有一个 `p_max`（`MAXVALUE`）分区；主键本来就包含 `occurred_at`，满足 MySQL 对分区键的要求。任务用 `REORGANIZE PARTITION p_max INTO (pYYYYMM ..., p_max)` 在末尾追加月分区，过期分区用 `ALTER TABLE ... DROP PARTITION` 删除。MySQL 的范围分区只能在末尾追加，所以第一次创建的分区同时装下它之前的全部旧行，这个分区会在它这个月过期时整体删除。理由是：`DROP PARTITION` 是元数据操作，不产生大量 binlog 和锁等待；分批 `DELETE` 一年要删掉一整年的行，在审计量大的部署上会持续占用 IO。
- **时间**：分区边界和保留期都按 UTC 计算，与 `occurred_at` 一致。
- **观测**：任务结果里有 `partitions_created`、`partitions_dropped`、`rows_deleted`，日志字段 `partitions`。

## 后果

- 审计日志的保留期由后台任务保证，任务停用期间数据不会被删除；PostgreSQL 上缺失的月份会写进 DEFAULT 分区，下次任务运行时搬走。
- MySQL 迁移 00009 会重建一次 `audit_log` 表，期间表被锁定、写审计的请求会等待；审计表很大的部署应在低峰期执行迁移。第一次运行 `REORGANIZE` 时也要复制 `p_max` 里已有的全部行。
- 保留期以整月为单位，删除时最多比配置多保留一个月。
