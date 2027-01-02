# 0062 发布类型只由 format.Versions 判断

- 状态：已接受
- 日期：2027-01-02

## 背景

ADR 0022 给 `format.Versions` 加了 `ReleaseType`，清理策略用它区分正式版、预发布和快照；ADR 0030 又给 `format.Details` 加了 `Prerelease`，门户用它标记预发布版本、挑选包详情页的“最新正式版”。两个方法各有一份实现，Maven 上两者的规则不同：`ReleaseType` 按分隔符切词识别 `alpha`、`beta`、`rc`、`cr`、`preview`、`pre`、`ea`、`dev` 和带数字的 `a`、`b`、`m`，`Prerelease` 按 Maven 的版本解析结果识别 `alpha`、`beta`、`milestone`、`rc`、`snapshot`。同一个版本可能在门户上显示为正式版，却被清理策略当作预发布删除。

## 决定

- 去掉 `format.Details.Prerelease`，发布类型只由 `format.Versions.ReleaseType` 判断。门户的预发布标记是 `ReleaseType` 不等于正式版（快照也显示为预发布），包详情页的最新正式版跳过这些版本。
- Maven 的 `ReleaseType` 合并两套规则：先判断快照（`-SNAPSHOT` 后缀，不区分大小写，或者时间戳快照），再按版本解析结果和切词规则判断预发布，任一规则命中就是预发布。npm 和 Go 仍按语义化版本的预发布部分，Go 的伪版本属于预发布。

## 后果

- 门户和清理策略对同一个版本给出相同的分类。Maven 上原来只被一边识别的限定符（如 `1.0-preview`、`1.0-snapshot`）现在两边一致。
- 新增格式只需要实现一次发布类型判断。
