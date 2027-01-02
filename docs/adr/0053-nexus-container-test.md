# 0053 用真实 Nexus 容器测试迁移

- 状态：已接受
- 日期：2027-01-01

## 背景

Nexus 迁移（功能设计第 11 章，ADR 0014）的集成测试和端到端测试都用假的 Nexus（实现了迁移用到的几个 REST 接口），验证不了真实 Nexus 的接口细节：分页、校验和字段、npm 包文档的格式、首次启动的 EULA 和初始密码、写策略和认证的行为。

## 决定

- 新增 `test/nexus/run.sh`（`make test-nexus`），在 T2 每日构建里用固定版本的 `sonatype/nexus3:3.99.3` 容器在 PostgreSQL 上跑一遍，`NEXUS_IMAGE` 可以换版本，`NEXUS_URL` 可以指向已经在运行的 Nexus。
- 脚本完成首次启动（读取初始密码、改密码、接受 EULA），用 REST 接口创建 Maven hosted、Maven proxy、Maven group 和 npm hosted 仓库，上传几个 Maven 构件（含 `maven-metadata.xml`）和两个 npm 包（含带作用域的包和额外的 dist-tag），先确认 Nexus 列出的 SHA-1 和 SHA-256 与上传的一致。
- 然后对 Packhouse 依次验证：直通模式下读取来自 Nexus、写入带着客户端的 Nexus 凭据转发；连接测试列出 Nexus 的仓库；评估任务和导入任务的计数；导入后逐个文件比对校验和，npm 的 dist-tag 和发布时间与 Nexus 一致；按 Nexus 配置创建的仓库；双读（本地优先，未命中回 Nexus）；只读本地；回滚到直通。
- Nexus 需要约 1.2 GB 堆内存、首次启动要几分钟，只在 CI 上跑（GitHub 托管运行器有 16 GB 内存），本机开发仍用假 Nexus 的测试。脚本的启动等待默认 8 分钟（`NEXUS_START_TIMEOUT`）。
- 假 Nexus 的测试保留，作为 T1 的覆盖。

## 后果

- Nexus 的新版本改变接口时，每日构建会失败，需要调整迁移代码或固定的版本。公司的 Nexus 版本确定后，把固定版本改成与之相同。
- 真实 Nexus 可能先列出 npm 的包文档、后列出它的 tarball，这时导入包文档的那一项因为还没有导入任何版本而失败。迁移任务把同一批次（Nexus 的一页）里因冲突失败的条目推到批末再导入一次，包文档因此在它的 tarball 之后导入（走查 P1-8）；脚本不再容忍失败的条目，也不再重跑导入。包文档和它的 tarball 恰好分在两页时仍会失败，这时再跑一次导入即可。
