# 0016 门户的格式目录与格式注册表

- 状态：已接受
- 日期：2027-01-01

## 背景

ADR 0015 把后端的格式知识收进格式模块，门户仍然按格式写分支：仓库页用 `repo.format === "go"` 在 Go 和 Maven 的客户端配置之间选择，仓库表单按格式显示 Maven 的版本策略和 Go 的校验和数据库，上传页、组件页、命名空间页、仓库列表也各有按格式的判断，格式相关的辅助函数散在 `src/features/maven.ts`、`src/features/gomod.ts`、`src/features/upload.ts` 和 `src/pages/upload-go.tsx`，文案混在共享的语言文件里。技术选型 9.5 节的前端目录只有 `pages`、`features`、`components`、`lib`，没有放格式代码的位置；9.5 节同时规定文案放在 `web/src/locales/`。新增一种格式要改五六个页面，也没有检查能发现漏改。

## 决定

- 新增 `web/src/formats/`，每种格式一个目录（`maven/`、`go/`），目录名等于格式名。目录里放该格式的全部门户代码：客户端配置面板、上传表单和表单构造、仓库表单里的格式设置字段和 `settings` 成员的读写、使用示例、命名空间前缀的提示，以及测试。
- `formats/types.ts` 定义 `FormatDescriptor`：`name`、`label`、`upstreamPlaceholder`、`allowedNamesHintKey`、`SetupPanel`，可选的 `UploadForm`、`acceptsUpload`（hosted 仓库能否从门户上传，如 Maven 的 snapshot 仓库不能）、`policyKey`（仓库列表和仓库页显示的策略）、`usageSnippet`、`namespace`（前缀占位和提示）、`settings`（`toValues`、`toSettings`、`Fields`）。设置的类型取自生成的 `FormatSettings`。
- `formats/index.ts` 是唯一的注册点：`formats = { maven, go }`。页面只通过 `formatOf(name)` 取描述，未知格式（后端已经支持、门户还没有目录的格式）得到通用描述：客户端配置只显示仓库地址，没有上传表单、使用示例、命名空间和格式设置，仓库表单仍能创建该格式的仓库。仓库表单的格式下拉框用 `system/info` 返回的格式，接口没有返回时用注册表里的格式。上传目标、命名空间的格式列表、仓库表单的设置默认值都从注册表派生。
- 格式文案放在各格式目录的 `locales/en.json`、`locales/zh-CN.json`，`src/i18n.ts` 用 `import.meta.glob` 自动加载成与格式同名的 i18next 命名空间，共享文案仍在 `web/src/locales/` 的默认命名空间里，并作为回退命名空间，格式组件用 `useTranslation("<格式>")` 时也能取到共享文案；页面引用格式文案时用 `<格式>:<键>`。`src/i18n.test.ts` 检查共享文案和每个格式的文案中英文键一致，并检查每个注册的格式都有两种语言的文案。
- `src/formats/guard.test.ts` 扫描 `src/formats` 以外的非测试源码，出现注册格式名的字符串字面量或 `format === "..."` 这类比较时失败，防止页面重新长出格式分支。
- 门户上传的请求、进度和结果展示是共享的：`features/upload.ts` 的 `usePortalUpload` 和 `components/upload-done.tsx` 的 `UploadFooter`，格式的上传表单只负责字段和构造 multipart 表单。

## 后果

- 新增一种格式的门户工作是：新建 `web/src/formats/<格式>/`（描述、组件、文案、测试），在 `formats/index.ts` 注册，清单见 `docs/adding-a-format.md`。不改页面。
- 技术选型 9.5 节的目录说明增加 `src/formats/<格式>`；格式文案不再放在 `web/src/locales/`。
- 界面和行为不变。
