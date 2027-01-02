# 0031 README 在发布时渲染并严格过滤

- 状态：已接受；Go 模块 README 的相对链接和图片改由 0064 指向模块 zip 里的文件
- 日期：2027-01-01

## 背景

README 是包作者写的任意 Markdown，可以夹带 HTML。门户和管理接口同源，渲染结果里只要漏掉一个脚本或事件属性，就能用查看者的会话调用管理接口。功能设计没有涉及 README。

## 决定

- **在服务端渲染，只渲染一次**：发布、导入和重建时用 goldmark（GFM 表格、删除线、自动链接、任务列表，允许原始 HTML）转成 HTML，再用 bluemonday 按白名单过滤，结果存进 `version_details.readme_html`。请求时不渲染。门户只把存好的 HTML 插进页面，不在浏览器里解析 Markdown。
- **白名单**：只保留排版标签（标题、段落、列表、表格、代码、引用、图片、链接、`details`/`summary` 等）。去掉 `script`、`style`、`iframe`、`object`、`form`、`input`、`svg` 等标签和全部 `on*`、`style` 属性。链接只允许 `http`、`https`、`mailto` 和页内锚点，都加 `rel="nofollow noreferrer noopener"` 和 `target="_blank"`；图片只允许 https。标题的 `id` 加前缀 `readme-`，页内锚点一起改写，避免与门户自己的元素冲突。任务列表的复选框换成字符 ☑ ☐。
- **相对链接**：有源码仓库地址时，链接改写成 `<仓库>/blob/HEAD/<路径>`，图片改写成 `<仓库>/raw/HEAD/<路径>`，这是 GitHub、GitLab 和 Gitea 共同支持的写法；npm 的 `repository.directory`（monorepo）会拼进路径；跳出仓库根目录的路径和没有仓库地址时的相对链接去掉链接、只留文字，图片直接去掉。Go 模块没有源码仓库字段，相对链接都会去掉。
- **大小上限 256 KiB**：超过时在 UTF-8 字符边界、尽量在换行处截断后渲染，记 `readme_truncated`，门户显示提示。
- **新的依赖**：`github.com/yuin/goldmark`（CommonMark 实现，无 cgo，原来已是间接依赖）和 `github.com/microcosm-cc/bluemonday`（HTML 白名单过滤，带入 `aymerick/douceur`、`gorilla/css`）。两者都是 Go 生态里渲染不可信 Markdown 的常用组合。
- **测试**：`internal/pkgmeta` 的单元测试用约 60 个 XSS 向量（脚本、事件属性、`javascript:`/`data:`/`vbscript:` 链接及其实体编码和大小写变体、SVG、`style`、表单、`meta refresh`、`base`、畸形标签等）检查输出里不出现危险片段。
- 门户没有内联脚本，之后的 CSP（工作流 C）可以用严格策略；图片只允许 https，CSP 的 `img-src` 需要允许 `https:`。

## 后果

- 过滤规则调整后，已存的 README 不会自动更新，需要运行 reindex 重新渲染。
- `blob/HEAD` 对个别代码托管平台可能不适用，链接会失效但不会带来安全问题。
- 截断的 README 可能在代码块中间结束，渲染结果会自动闭合标签。
