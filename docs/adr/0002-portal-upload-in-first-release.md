# 0002 门户上传提前到第一个版本

- 状态：已接受；上传接口路径被 0015 修改为 `POST /api/v1/repositories/{name}/upload`
- 日期：2026-12-31

## 背景

功能设计把门户上传放在二期。产品负责人要求第一个版本就能在门户上传 Maven 组件。

## 决定

- 第一个版本提供 Maven 的门户上传，接口是 `POST /api/v1/repositories/{name}/maven/upload`（multipart）。
- 只接受 release 版本，快照仍通过 `mvn deploy` 发布。
- 需要 groupId、artifactId、version、packaging，可以上传多个文件并为每个文件指定 classifier 和 extension；没有上传 POM 时可选择生成一个最小 POM。
- 上传走与客户端发布相同的引擎路径，适用同样的权限（写权限）、版本策略和禁止覆盖规则；group 仓库写入其写入成员。
- 表单字段必须出现在文件之前，服务端流式处理，不把文件整体读入内存。
- 门户请求必须带 `X-Pkg-Client` 请求头，配合 SameSite=Strict 的会话 Cookie 防跨站请求。

## 后果

其他格式的门户上传仍按原计划在二期评估。
