# 0007 Maven 协议要求的 MD5 与 SHA-1

- 状态：已接受
- 日期：2026-12-31

## 背景

gosec 把 `crypto/md5` 和 `crypto/sha1` 视为弱算法。Maven 客户端发布和下载时使用 `.md5`、`.sha1` 校验文件，ETag 也习惯使用 SHA-1。

## 决定

`internal/engine/hash.go` 计算 MD5 和 SHA-1 只为协议兼容，在 `.golangci.yml` 中对该文件排除 G401、G501、G505。内容寻址、完整性判断和重复检测一律使用 SHA-256。

## 后果

其他文件引入 MD5 或 SHA-1 时仍会被检查拦下。
