# 0071 推送前钩子只做快速检查

- 状态：已接受
- 日期：2027-01-02

## 背景

技术选型第 5 节和 7.2 节规定推送前的 Git 钩子运行 `make lint` 和 `make test`，T0 在 2 分钟内完成。实际在 2 核的开发机上，全量 golangci-lint 加 `go test -race ./...` 和全部门户测试每次推送要 8 到 10 分钟；几个编码代理并行推送时互相抢 CPU，golangci-lint 还只允许一个实例运行，推送经常要等十几分钟。

这段时间重复了两次检查：提交前已经跑过 `make verify`（受影响包的 lint、单元测试和集成测试），推送后 CI 的 T1 会在 2 分钟左右并行跑完整的 `make check`，合并前必须通过。

## 决定

- 推送前钩子改为运行 `make verify-push`：改动文件的注释检查、改动的包本身的 golangci-lint 和单元测试（不含依赖它们的包，不跑集成测试）、改了门户时的门户 lint 和与改动相关的门户测试（`vitest --changed`）、改了脚本或工作流时的 shellcheck 和 actionlint、改了规范时的生成代码检查、改了 `deploy/monitoring/` 时的 promtool。
- 改了 `go.mod`、`Makefile`、`mise.toml` 或 golangci 配置时仍检查全部包的 lint 和单元测试。
- `make verify` 增加 `INTEGRATION=0` 和 `WEB_TESTS=changed` 两个选项，`verify-push` 就是 `DEPENDENTS=0 INTEGRATION=0 WEB_TESTS=changed` 的 `make verify`。
- 全量的 `make lint`、`make test` 和集成测试由 CI 的 T1 负责，合并前必须通过，这一点不变。

## 影响

- 一次推送的本机检查从 8 到 10 分钟降到几十秒。
- 依赖改动包的其他包出的问题要到 CI 才发现；提交前的 `make verify` 仍然检查依赖闭包，推送前不再重复。
