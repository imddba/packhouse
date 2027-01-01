# 0041 安全响应头与内容安全策略

- 状态：已接受
- 日期：2027-01-01

## 背景

上线方案 3.4 要求门户有 CSP、`X-Content-Type-Options` 和 `frame-ancestors`，这是 README 渲染（ADR 0031）的前提。原来门户只设了一条宽松的 CSP（允许内联样式，图片不允许 https），管理接口没有任何安全头。

## 决定

所有响应由一个中间件按路由类别加头：

| 类别 | CSP | 其他 |
| --- | --- | --- |
| 门户（`/` 下的页面和静态文件） | `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'` | `X-Frame-Options: DENY`、`Cross-Origin-Opener-Policy: same-origin`、`Permissions-Policy` 关闭摄像头、麦克风、定位、支付和 USB |
| 管理接口、`/healthz`、`/readyz`、`/metrics` | `default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'` | `X-Frame-Options: DENY` |
| 包文件（`/repository/`） | `sandbox`，不变 | Nexus 透传时在复制 Nexus 的响应头之后再设置，不会被覆盖 |

全部响应都带 `X-Content-Type-Options: nosniff` 和 `Referrer-Policy: same-origin`。`http.base_url` 是 https 时加 `Strict-Transport-Security: max-age=31536000`，不带 `includeSubDomains`，以免影响公司域名下的其他站点。

- **不需要 `unsafe-inline`**：Vite 的生产构建只输出外链的模块脚本和样式表，门户代码不写内联 `style` 属性，也不用会插入 `<style>` 的组件库。React 通过 DOM 设置的样式不受 `style-src` 限制。用 `make build` 的二进制和无头 Chromium 打开登录、首页、仓库、搜索、包详情（带 https 图片的 README）、Token 和管理页，没有 CSP 违规，样式和 README 图片正常。
- **`img-src` 允许 `https:`**：README 里的徽章和截图来自外部站点。README 过滤时只保留 https 图片（ADR 0031）。
- **`form-action 'self'`**：门户的表单都用 JS 提交；单点登录用普通链接跳到身份提供方，不受这条限制。
- 开发时的 Vite 开发服务器不经过后端的中间件，不带这些头；改动门户后用 `make build` 的二进制确认。

## 后果

- 以后引入需要内联样式或 `eval` 的前端库时，要么换库，要么修改本 ADR。
- 外部图片会让查看者的浏览器访问图片所在的站点；`Referrer-Policy: same-origin` 和链接上的 `noreferrer` 保证不泄露门户地址。
