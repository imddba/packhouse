# 0063 会增长的响应取值改为可扩展枚举

- 状态：已接受
- 日期：2027-01-02

## 背景

`/api/v1` 在 1.0 冻结，之后由 `dev/api-compat.sh`（oasdiff）拦截不兼容的改动。试验结果如下：

- 给响应里的 `enum` 加一个值，oasdiff 报 `response-property-enum-value-added`，是错误级别。
- `enum` 和 `x-extensible-enum` 同时写，加值仍然报错。
- 只写 `x-extensible-enum` 时，增删取值都不报。
- 从 `enum` 改成 `x-extensible-enum`，报一次 `response-property-became-not-enum`。

照现在的写法，1.0 之后每新增一个错误码、一种版本提示、一种 Webhook 事件，都会被当成不兼容的改动。

## 决定

- 下列取值集合改用 `x-extensible-enum`，说明里写明可能新增取值、客户端要接受不认识的值：
  - `ErrorCode`，不认识的错误码按 HTTP 状态码处理；
  - `VersionNotice.kind`；
  - `TokenScope`；
  - `WebhookEventType`；
  - `OrphanObject.reason`。
- `SystemInfo.formats`、`Job.name`、`AuditEntry.action` 本来就是字符串，只在说明里写明会随功能新增取值，不列出枚举。
- 请求里的 `TokenScope` 和 `WebhookEventType` 仍由服务端校验，不认识的值返回 `invalid_argument`。
- 其余枚举保持封闭：仓库类型、部署策略、权限动作、任务结果、迁移状态等。它们是领域模型的一部分，新增取值本身就是需要客户端配合的改动，应当被兼容检查拦下。`ProxySettings.auth_type` 既出现在请求里也出现在响应里，同样保持封闭。
- 这次修改 oasdiff 会报一次 `response-property-became-not-enum`，因此提交标为破坏性变更（`!`）。它只放宽了约束，线上的响应内容没有变化。

## 后果

- 生成代码的变化：
  - oapi-codegen 忽略 `x-extensible-enum`，`ErrorCode`、`TokenScope`、`WebhookEventType` 变成 `string` 的别名，原来生成的常量随之消失；
  - 服务端仍用 `apperr`、`model` 里的常量，只在写出响应的地方转换成字符串；
  - openapi-typescript 把这些字段生成为 `string`，门户失去字面量联合类型的检查，所以对不认识的版本提示显示通用的“提示”标签和提示内容。
- 1.0 之后新增上面这些取值不算不兼容改动。新增封闭枚举的取值仍会被兼容检查拦下，需要按破坏性变更处理。
- 新增会增长的响应取值时，沿用本 ADR 的写法。
