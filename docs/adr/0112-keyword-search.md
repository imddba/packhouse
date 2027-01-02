# 0112 keywords 参与搜索，排在名称匹配之后

- 状态：已接受
- 日期：2027-01-02

## 背景

ADR 0111 开始提取 npm 的 `keywords`，走查 P2-1 要求它们参与搜索的匹配和排序，而且权重低于名称匹配。ADR 0033 的搜索只匹配 `package.name_lower`，相关度分三档。keywords 存在 `version_details.extra` 的 JSON 里，没法建索引。

## 决定

- **新表** `version_keyword`（`version_id`、`keyword`、`package_id`），主键 `(version_id, keyword)`，索引 `(keyword, package_id)` 和 `(package_id)`，随版本和包级联删除。`SaveVersionDetails` 在同一个事务里用这个版本声明的 keywords（转成小写、去重、不超过 64 字符）替换它原来的行。一个包的任何一个版本声明了某个 keyword，这个包就能按它搜到；进回收站的版本在清除前仍算。
- **匹配**：搜索词（整体转成小写，不超过 64 字符）与 keyword 完全相等才算匹配，不做子串匹配，keyword 匹配可以走索引。
- **排序**：keyword 匹配是第四档，排在 ADR 0033 的三档名称匹配之后；名称已经匹配的包只按名称算档位，不重复出现。同档内仍按更新时间倒序、ID 倒序，游标格式不变；按下载数排序时 keyword 匹配的包和名称匹配的包一起排。
- **查询**：名称匹配和 keyword 匹配各是一个子查询，用 `UNION ALL` 合并后排序分页；keyword 子查询从 `ix_version_keyword_keyword` 取包 ID，并排除名称已经匹配的包。仓库、命名空间、名称、校验和过滤对两个子查询都生效。
- **执行计划检查**：填充数据给每个版本一个 keyword（500 个不同的值，每个约 100 个包），新增“按 keyword 搜索”场景，两种数据库上读取的行数都在 1000 以内。
- 新表不影响旧版本：滚动升级期间旧副本不写这张表，它保存的 details 对应的 keywords 在下一次发布或 reindex 时补上。

## 后果

- 升级前发布的版本要运行一次 reindex 才能按 keyword 搜到。
- 搜索页和使用手册说明搜索也匹配完整的 keyword。
- ADR 0033 的三档排序扩展为四档。
