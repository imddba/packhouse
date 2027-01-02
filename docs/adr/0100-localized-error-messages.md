# 0100 门户按错误码和原因显示本地化的错误信息

- 状态：已接受
- 日期：2027-01-02

## 背景

1.0 走查（`docs/ux-review-1.0.md` P1-2）发现门户直接显示服务端的英文 `message`，例如中文界面上传重复版本时显示 `file already exists and the repository does not allow redeployment`，而且不说明下一步怎么做。后台任务的周期同样是服务端拼好的英文（`daily at 03:00 Local`）。

错误码（`ErrorCode`）只有十几个，`conflict`、`invalid_argument`、`forbidden` 覆盖了很多不同的情况，只看错误码写不出“版本 1.0.1 已发布过，版本号不能复用，请发布新版本”这样具体的提示。

## 决定

- 错误响应增加可选的 `reason` 字段（`ErrorReason`，按 ADR 0063 写成 `x-extensible-enum`），表示错误码之下更具体的原因，并在已有的 `details` 对象里带上相关事实，如 `repository`、`package`、`version`、`path`、`prefix`、`upstream`、`max_days`、`min_length`。`message` 不变，仍是给日志和接口调用方看的英文。
- 服务端在 `apperr.Error` 上用 `WithReason` 附加原因和事实，`internal` 错误不输出两者。第一批原因覆盖门户最常见的失败：重复版本、已清除的版本号、上传或清除进行中、直通和只读仓库、包名不允许、上游已有同名包、命名空间已被占用、登录失败的几种情况、修改密码的几种情况、Token 有效期超限、npm 非法版本号、门户上传快照。
- 门户的 `explainError` 按下面的顺序取文案，都在 `apiErrors` 下，中英文各一份：
  1. `reasons.<reason>`，可以按格式细分（i18next 的 context，例如 `version_purged_npm`），没有版本号时用 `_unnamed` 变体；
  2. `<场景>.<code>`，场景是登录、修改密码、上传、删除、恢复、弃用、清除、Token、命名空间；
  3. `codes.<code>`，覆盖规范里的每一个错误码，都写明处理建议；
  4. 不认识的错误码显示通用文案，带上错误码和 HTTP 状态。
- 服务端原文和请求 ID 放在可折叠的“详细信息”里，请求 ID 可以复制。只能落到 `invalid_argument`、`conflict` 的通用文案或不认识的错误码时，详细信息默认展开，因为这时原文比通用文案具体。
- 登录页的 `unauthenticated` 显示“用户名或密码错误”，其他地方显示“登录已过期或尚未登录”（P2-7）。
- 后台任务增加可选的 `timing` 对象（`kind`、`every_seconds`、`at`、`weekday`、`time_zone`），门户据此拼出本地化的周期；`kind` 是可扩展枚举，门户遇到不认识的取值或旧版本服务端没有 `timing` 时显示原来的 `schedule`。审计日志的动作和结果的本地化由 H3 的审计页改动负责，这里不重复。

## 后果

- 都是新增的可选字段，`make api-compat` 不报不兼容；旧版本门户忽略新字段，新门户遇到旧服务端时退回按错误码显示。
- 新增一种需要门户专门解释的失败时，在服务端加一个 `Reason` 常量和规范里的取值，再在两份语言文件里加文案；不加也不影响功能，只会退回通用文案。
- 协议接口（Maven、npm、Go 客户端看到的错误）不变。
