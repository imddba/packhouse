# 0020 PostgreSQL 的文本列统一用 COLLATE "C"

- 状态：已接受
- 日期：2027-01-01

## 背景

ADR 0009 让 MySQL 所有表使用 `utf8mb4_0900_bin`，理由是它按码点比较，与 PostgreSQL 的 `COLLATE "C"` 和 Go 的字节序一致。但 PostgreSQL 这一侧没有任何保证：列不写排序规则时沿用数据库的默认值，而默认值由建库时的区域设置决定。官方 `postgres` 镜像（`compose.yaml` 和 CI 用的就是它）默认是 `en_US.utf8`，比较时先忽略标点，`g/a/1.0/a-1.0.jar` 会排在 `g/a/1.0/a-1.0-sources.jar` 前面，与 MySQL 和 Go 相反。生产库由 DBA 创建，同样可能是语言相关的排序规则。

后果不只是列表顺序不同：按路径或名称做的游标分页在数据库里比较、在 Go 里生成游标，两边顺序不一致时会漏项或重复。CI 第一次在官方镜像上运行时，清除版本的测试因为返回的文件顺序不同而失败，暴露了这个问题；开发机的 PostgreSQL 默认是 `C.UTF-8`，所以之前一直没发现。

## 决定

- 迁移 00006 把当前 schema 下所有 `text` 和 `varchar` 列改成 `COLLATE "C"`。分区表只改父表，分区随之改变。MySQL 侧是占位迁移，保持两边版本号一一对应。
- 以后新增的文本列都要写 `COLLATE "C"`。`sqlstore` 的集成测试 `TestTextColumnsCompareByteWise` 检查 PostgreSQL 上没有遗漏的列，并确认数据库的排序结果与 Go 的字节序一致。
- 测试创建 PostgreSQL 数据库时固定使用 ICU 排序规则 `en-US-u-ka-shifted`（忽略标点，与 glibc 的 `en_US` 行为相同），不再沿用服务器默认值。这样无论开发机和 CI 的 PostgreSQL 默认是什么，依赖数据库默认排序规则的代码都会在测试里失败。需要 PostgreSQL 编译时带 ICU，官方镜像、Homebrew 和 Debian 的包都带。
- 对 DBA 没有额外要求：数据库用什么默认排序规则都可以，列级的排序规则优先。

## 后果

- 两种数据库和 Go 对路径、包名、版本号的排序完全一致，游标分页在两种数据库上行为相同。
- `COLLATE "C"` 的比较比语言相关的排序规则更快，索引也可以用于 `LIKE 'prefix%'` 查询。
- 迁移 00006 会重建文本列上的索引，数据量大时耗时较长，需要在维护窗口执行。目前没有生产数据，影响可以忽略。
