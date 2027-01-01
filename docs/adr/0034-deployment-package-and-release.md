# 0034 部署包、安装目录和发布命令

- 状态：已接受
- 日期：2027-01-01

## 背景

1.0 方案 4.6 规定了部署包的内容和 `make release`，技术选型 5.6 规定了发布步骤。两者有几处不一致，也有几处没有规定细节：技术选型要求 `dist/` 里有容器镜像和 Helm chart、默认只构建 amd64、产物不上传 GitHub、次版本和主版本发布前还要通过 T4；方案 8.2 第 7、8 题建议用 tar 包加脚本、支持任何带 systemd 240 以上的发行版。

## 决定

- **部署包**：`packhouse-<版本>-linux-<架构>.tar.gz`，顶层目录同名，里面是 `bin/packhouse`、`systemd/packhouse.service`、`config/packhouse.yaml`、`config/packhouse.env.example`（0600）、`scripts/{install,upgrade,rollback,check,lib}.sh`、`README.md`（部署手册）和 `CHANGELOG.md`；另有 `packhouse-<版本>-checksums.txt`（SHA-256）。仓库里的来源是 `deploy/systemd/` 下同名的子目录。amd64 和 arm64 都构建，交叉编译几乎不增加时间，不再设 `PLATFORMS` 参数。容器镜像和 Helm chart 不进 `dist/`（ADR 0021）。
- **二进制**：GoReleaser 构建，`CGO_ENABLED=0`、`-trimpath`，构建前执行 `pnpm --dir web build` 嵌入门户；版本号写进 `buildinfo.Version`，不带 `v`（标签带 `v`）。
- **安装目录**：`/opt/packhouse/releases/<版本>/` 放解压后的部署包，`current`、`previous` 两个符号链接指向正在运行的和上一个版本，单元文件的 `ExecStart` 用 `current`。升级只切换链接，回滚是把两者互换，保留最近 3 个版本。配置在 `/etc/packhouse/`，密钥文件 `root:root` 0600 由 systemd 读取。
- **脚本执行子命令**：`migrate`、`bootstrap` 用 `runuser -u packhouse` 以服务用户执行，密钥从 packhouse.env 解析后通过环境变量传入，不出现在命令行里。
- **单元文件**：专用用户、`ProtectSystem=strict` 等沙箱选项、`SystemCallFilter=@system-service` 且被拦截的系统调用返回 `EPERM` 而不是结束进程、`LimitNOFILE=65536`、`TimeoutStopSec=90`（样例配置 `drain_delay` 15 秒加 `shutdown_timeout` 60 秒再留 15 秒）。只用 systemd 240 已有的选项。
- **升级的多台协作**：第一台 `upgrade.sh` 执行迁移，其余台用 `--skip-migrate`，它用新增的 `packhouse migrate --check` 确认表结构已经迁移过再替换；误在多台执行迁移也安全，见 ADR 0035。
- **发布命令**：`make release` 检查工作区干净、在 main 上且与 origin/main 一致，并用 `gh` 确认 HEAD 上 `ci.yml`（T1）和 `release.yml`（T3，手动触发）都已成功，`FORCE=1` 可以跳过 CI 检查。然后用 git-cliff 算版本号（`VERSION=` 可以指定）并重新生成 `CHANGELOG.md`，提交 `chore(release): vX.Y.Z`，打附注标签，GoReleaser 构建到 `dist/`（`--skip=publish`）。它**不推送**，最后打印 `git push origin main vX.Y.Z`，由发布人确认后执行。`make release-snapshot` 不打标签，构建 `<下一个修订号>-snapshot.<提交>` 版本的部署包，用于试用和部署测试。
- **T4 不是发布条件**：ADR 0021 决定 1.0 不做 T4，所以次版本和主版本发布也只要求 T3。
- **产物上传 GitHub**：推送版本标签后，`release.yml` 再跑一遍 T3，通过后由 GoReleaser 把部署包和校验和文件附到 GitHub 的 Release，发布说明是 git-cliff 生成的这个版本的变更。偏离技术选型 5.6“产物不放 GitHub”：运维从 GitHub 下载部署包比从某台开发机拷贝可靠，而且产物由 CI 在干净环境里构建。本机 `dist/` 里的产物只用于核对。

## 后果

- 运维只需要部署包和本文档；升级、回滚都是一条命令，数据库只由升级的第一台迁移。
- 一个版本的部署包里带着自己的脚本，旧版本的 `upgrade.sh` 负责校验和解压新版本，新版本的 `rollback.sh` 负责切回旧版本，脚本的改动要兼容上一个版本的安装目录。
- `make release` 依赖 `gh` 登录；不能访问 GitHub 时只能用 `FORCE=1`，发布人要自己确认 T1、T3 已通过。
