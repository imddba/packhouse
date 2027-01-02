# 0081 版本的删除、恢复、弃用和回收站列表

- 状态：已接受
- 日期：2027-01-02

## 背景

功能设计 10.1 要求门户提供“版本的撤回、弃用、删除和从回收站恢复”，10.2 要求管理接口覆盖门户除立即清除以外的全部操作。1.0 的管理接口只有按文件删除和恢复（`/repositories/{name}/assets/{id}`），没有按版本的操作、弃用和回收站列表，门户里删除版本只能用立即清除（走查 P0-1、P0-2）。功能设计没有规定这些操作的细节。

## 决定

- 管理接口新增：
  - `DELETE /components/{id}/versions/{version}`：把版本的全部可见文件移入回收站，权限与 `npm unpublish` 相同，需要这个包的删除权限。
  - `POST /components/{id}/versions/{version}/restore`：恢复版本在回收站里的全部文件，需要删除权限。
  - `PUT` / `DELETE /components/{id}/versions/{version}/deprecation`：弃用和取消弃用，权限与 `npm deprecate` 相同，需要写权限。
  - `GET /recycle-bin`：回收站列表，可按仓库、包名（包含匹配）和包筛选，按删除时间倒序、游标分页。
- 删除和恢复都用引擎里已有的软删除路径：文件状态在一个事务里改变，包的修订号加一，包级元数据随之重新生成。
- 通过管理接口删除 npm 版本时不改动保存的 dist-tag：指向回收站里版本的 tag 在包文档和组件页里隐藏，`latest` 按包文档已有的规则临时移到其余版本里最高的正式版；恢复后 tag 原样回来。恢复就是撤销删除，不需要重新打 tag。协议的 `npm unpublish` 仍按 npm 的语义删除 tag。
- 恢复带回的是同一份文件、同样的校验和，不算复用版本号，禁止覆盖的仓库和 npm 仓库都允许恢复。已清除的版本文件已经不在，不能恢复；npm 里被删除的版本号仍然不能重新发布，要么恢复，要么发布新版本。
- 新表 `asset_deletion` 记录删除人（不给 `asset` 加列，原因同 ADR 0080：PostgreSQL 上旧版本副本缓存的执行计划会失效），恢复时删除记录，文件行删除时级联删除；清理策略删除的记为 `system`。回收站列表据此显示删除人，过期时间按 `recycle.retention` 计算。
- 回收站列表只返回调用者对文件路径有删除权限的条目，过滤在查询之后进行，一页可能少于 `limit` 条，调用方继续用 `next_cursor` 翻页。立即清除仍只对门户会话里的管理员开放，列表用 `can_purge` 告诉门户是否显示入口。
- 弃用由格式模块的 `format.Deprecations` 能力实现，目前只有 npm；组件接口的 `can_deprecate` 告诉门户是否提供入口，不支持的格式调用接口返回 `invalid_argument`。Maven 没有弃用协议，Go 的弃用写在 go.mod 里，服务端改不了。
- Webhook 新增 `version.deleted`、`version.restored`（和 `version.purged` 一样每个版本一个事件，列出文件）以及 `version.deprecated`、`version.undeprecated`。协议的 `npm deprecate` 也发出弃用事件。审计动作是 `version_delete`、`version_restore`、`version_deprecate`、`version_undeprecate`。

## 后果

- 门户可以把“删除（移入回收站）”作为主操作，立即清除降为管理员的次级操作。
- 订阅 `asset.deleted` 的 webhook 收不到按版本删除的事件，要订阅 `version.deleted`；按文件删除和协议的 unpublish 仍发 `asset.deleted`。
- 升级前和滚动升级期间由旧版本删除的文件没有删除人记录，回收站里显示为未知。
