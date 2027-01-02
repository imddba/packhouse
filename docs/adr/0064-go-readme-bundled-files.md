# 0064 Go 模块 README 的相对链接指向模块 zip 里的文件

- 状态：已接受
- 日期：2027-01-02

## 背景

ADR 0031 把 README 的相对链接改写到源码仓库（`<仓库>/blob/HEAD/<路径>`），没有仓库地址时去掉链接、只留文字，图片直接去掉。Go 模块没有源码仓库字段，所以 Go 模块 README 里的相对链接和图片都没有了。内部模块常用相对路径引用 `docs/` 下的文档和架构图，门户上看到的是断掉的文字。

模块 zip 本身就带着这些文件。可以从模块路径推出源码仓库，但内部 Git 服务的网页路径各不相同，推出来的地址不可靠。

## 决定

- **新接口** `GET /api/v1/components/{id}/versions/{version}/files?path=<路径>`：返回这个版本的包里的一个文件，权限和组件接口相同（对包所在路径有读权限，ADR 0061 R13）。只有实现了可选能力 `format.BundledFiles` 的格式支持，目前只有 Go；其他格式返回 404。
- **读取方式**：Go 适配器按需读模块 zip，用 S3 的范围请求读中央目录和目标文件，不把整个 zip 下载下来。`engine.BlockReader` 按 256 KiB 分块读取，缓存最近 8 块。这个接口不计下载次数。单个文件超过 16 MiB 时返回 413。
- **响应头**：
  - 图片（png、jpg、gif、webp、svg）和常见文本文件（Markdown、txt、Go 源码、go.mod、YAML、JSON 等）内联返回，文本一律是 `text/plain; charset=utf-8`；
  - 其他文件用 `Content-Disposition: attachment`；
  - 都带 `Content-Security-Policy: sandbox; default-src 'none'; …` 和 `nosniff`，直接打开 svg 也不会执行脚本；
  - `Cache-Control: private, max-age=300`。
- **渲染**：发布和重建元数据时，Go 适配器把 zip 里的文件列表交给 `pkgmeta.RenderBundledReadme`：
  - 相对链接指向 zip 里存在的文件时，改写成上面的接口地址；
  - 相对图片指向 zip 里存在的图片时，同样改写；
  - 其余情况仍按 ADR 0031 处理：链接只留文字，图片去掉；
  - 跳出模块根目录的路径照旧去掉。
- **过滤规则放宽一处**：`img` 的 `src` 和 `a` 的 `href` 除原来允许的地址外，还允许同源的 `/api/v1/components/<数字>/versions/<版本>/files?path=<路径>`，正则只匹配这一种形式。其他格式的 README 即使用原始 HTML 写了这种地址，也只是同源、只读、按查看者权限返回的请求。

## 后果

- 和 npm 的区别：npm 的 README 仍按 `repository` 字段指向源码仓库。npm 包里也有文件，但 npm 包的 README 通常按 GitHub 的页面写，指向仓库更符合作者的本意。以后其他格式需要时，实现 `format.BundledFiles` 即可。
- 已存的 Go README 不会自动更新，升级后运行一次 reindex 重新渲染。
- 存下的 README 里带着组件 ID。包被删除后重新发布会得到新的 ID，重新发布时 README 也会重新渲染，所以不受影响。
- 每次打开 README 里的图片会向 S3 发几次范围请求。浏览器会按 `max-age` 缓存，代价可以接受。
