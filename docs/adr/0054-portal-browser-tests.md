# 0054 门户的浏览器端到端测试

- 状态：已接受
- 日期：2027-01-01

## 背景

门户的测试是 Vitest 加 MSW 的组件测试，不经过真实的服务和浏览器。1.0 方案 4.4 的安全自查要求验证恶意 README 在浏览器里不会执行脚本，4.7 的 T2 要求门户的主要流程在真实浏览器里跑通。

## 决定

- 用 Playwright（`@playwright/test`，在 `web/package.json` 里固定版本）和 Chromium，测试放在 `web/e2e/`，配置是 `web/playwright.config.ts`。Vitest 只收集 `src/**/*.test.{ts,tsx}`，`pnpm test` 不会运行这些测试。
- `make test-portal-e2e` 用 `test/portal/run.sh` 启动构建好的二进制（嵌入的门户）和独立的数据库，再运行 Playwright。T2 每日构建在 PostgreSQL 上跑一遍，失败时上传 Playwright 报告。浏览器只在 CI 上安装（`playwright install --with-deps chromium`），本机不要求。
- 场景：首次登录强制改密码；搜索和浏览；组件页显示渲染后的 README；门户上传 npm 包；创建 Token 并用它调用接口。
- **恶意 README**：发布一个 README 里含 `<script>`、`javascript:` 链接、`onerror` 等事件属性、带脚本的 SVG、`http:` 图片和 `data:` URL 的包，打开组件页后断言：没有弹出对话框，注入的代码没有设置 `window` 上的标记，没有注入代码引起的控制台错误或 CSP 违规，页面里找不到被禁止的元素和属性，安全的内容（标题、普通链接）仍然显示。

## 后果

- 门户和服务端 README 过滤（ADR 0031）、CSP 的回归会在每日构建里发现。
- 测试依赖界面的英文文案和可访问名称，改文案时要同步修改测试。
