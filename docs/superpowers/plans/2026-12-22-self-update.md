# scoop-sp 自我更新 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新增 `scoop-sp self-update`，从 GitHub Releases 校验并替换当前 exe。

**Architecture:** 纯逻辑放 `internal/selfupdate`（版本比较、资产名、checksums、zip 提取、原子替换），CLI 薄封装复用 `internal/github.Client` 拉取 Release 与下载资产。

**Tech Stack:** Go 1.27、`archive/zip`、`crypto/sha256`、现有 `internal/github`、cobra。

**Spec:** `docs/superpowers/specs/2026-12-22-self-update-design.md`

## Global Constraints

- 仅支持 Windows；测试在 Windows 与 Ubuntu 都运行，平台与 exe 路径必须可注入。
- 测试只使用本机 HTTP 测试服务器、临时目录与临时 exe，禁止真实网络与真实文件。
- 不改变现有 `update` 命令行为；`--json` 时 stdout 只能输出 JSON。
- 失败时不得留下被破坏的现有 exe；校验失败不得触碰现有 exe。

## Review Focus

- Release 缺少 zip 或 checksums 资产、checksums 中没有目标文件名。
- 当前版本为开发版本（空或非 `X.Y.Z`）时仍能更新。
- 非交互终端未加 `--yes` 时取消且不修改 exe；`--json` 未加 `--yes` 不修改 exe。
- zip 内缺少 `scoop-sp.exe` 或内容不是可执行文件。
- 上一次更新遗留的 `.old` 文件存在时仍能完成替换。

---

### Task 1: `internal/selfupdate` 纯逻辑

**Files:**
- Create: `internal/selfupdate/selfupdate.go`
- Test: `internal/selfupdate/selfupdate_test.go`

**Interfaces:**
- Produces:
  - `NormalizeVersion(v string) string`
  - `IsNewer(latest, current string) bool`
  - `AssetNames(version, arch string) (zipName, checksumsName string)`
  - `ParseChecksums(data string) map[string]string`
  - `ExtractExecutable(zipPath, entryName, destDir string) (string, error)`
  - `ReplaceExecutable(target, newExe string) (leftoverOld string, err error)`

- [x] 写表驱动测试：版本比较（`v0.1.9` vs `v0.1.10`、相等、开发版本）、资产名、checksums 解析（双空格、`*` 前缀、CRLF）、zip 提取（成功、缺少条目、非 `MZ`）、替换（成功清理旧文件、已有 `.old`、目标缺失失败）。
- [x] 实现 `internal/selfupdate/selfupdate.go`。
- [x] 运行 `go test -count=1 ./internal/selfupdate` 通过。

### Task 2: CLI 命令

**Files:**
- Create: `internal/cli/selfupdate.go`
- Modify: `internal/cli/root.go`
- Test: `internal/cli/selfupdate_test.go`

**Interfaces:**
- Consumes: Task 1 的 `internal/selfupdate` 函数；`internal/github.Client`。
- Produces: `newSelfUpdateCmd()`；测试注入变量 `selfUpdateAPIBase`、`selfUpdateGOOS`、`selfUpdateGOARCH`、`selfUpdateExecutable`、`selfUpdateRepo`。

- [x] 写 CLI 测试（httptest 服务器）：`--check` 文本/JSON、`--yes` 替换 exe、`--json` 不带 `--yes` 不替换、已是最新、校验失败、缺资产、非 Windows、多余参数退出码 2、Scoop 路径提示、遗留 `.old`。
- [x] 实现命令与注册，`--json` 输出 `{current, latest, available, updated, asset?, path, note?}`。
- [x] 运行 `go test -count=1 ./internal/cli` 通过。

### Task 3: 文档与验证

**Files:**
- Modify: `README.md`

- [x] 更新功能列表、命令树、示例、退出码说明与“自我更新”小节。
- [x] 运行 `gofmt`（改动文件）、`go test -count=1 ./...`、`go vet ./...`、`go build ./...`。
- [x] 提交实现（不改版本号，不推送）。
