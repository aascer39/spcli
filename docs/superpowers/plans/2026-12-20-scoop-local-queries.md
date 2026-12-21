# Scoop Local Queries Implementation Plan

> 执行：Claude Code 按任务顺序实现；审核：委派方独立复核，不等待用户审批，不提交或推送。

**Goal:** 加快 `scoop-sp` 高频查询，区分无异常和未能检查，不替换 `scoop`。

**Architecture:** CLI 负责输出和参数，`internal/scoop` 共享单次查询的配置、应用和清单读取逻辑。写操作沿用原实现。不做后台服务、持久化缓存或全局拦截。

**Tech Stack:** Go (go.mod), Cobra, Windows PowerShell 5.1 / PowerShell 7, GitHub Actions。复用现有依赖。

**Spec:** 本文及 `README.md`。参考 Scoop `fdd8f6a7` 的 `libexec/scoop-{list,status}.ps1`、`lib/{core,manifest,buckets,versions}.ps1`。独立客户端不承诺 PowerShell 对象兼容。

## Global Constraints

- 只修改本仓库相关代码、测试、README 和 CI。勿触碰 `.winc_tree.txt`、profile、shim、真实安装、配置或缓存。测试仅使用临时目录和替身进程；禁止真实 fetch、安装、更新、清理。
- 每步先加回归测试再实现，用 `go test -count=1 ./internal/scoop ./internal/cli` 验证。保持写命令代理行为。禁止为加速静默忽略错误或重试写操作。

## Review Focus

全局同名、旧布局、损坏或不可读文件、URL 来源、无代理时启动子进程。纯本地查询不得因 root/proxy 探测启动 Scoop。

## 1. 本地读取与状态

- [x] 修改 `internal/cli/root.go`、`internal/scoop/{scoop,status}.go`，在 `internal/scoop/apps.go` 提取 `(*Scoop).ListApps() ([]InstalledApp, error)` 与 status 共用的应用发现、版本和安装信息读取。兼容 BOM、旧文件名、global、NO_JUNCTION、portable 配置及 ROOT_PATH，尊重显式 root。
- [x] `internal/scoop/status_test.go` 和 CLI 测试覆盖：有 `bucket/` 时仅递归查其中清单，仅剩 `deprecated/` 时标 deprecated + removed；旧布局根目录仍可用；主 apps 目录不可读不能报正常，缺省全局目录不存在可接受。损坏元数据、解析/网络失败区别于确认移除。保留 held 过滤和版本规则。
- [x] `internal/cli/status.go` 增加 `--offline`：跳过 Git 和远程/UNC 清单，标为 unknown；`--local` 仅跳过 Git。`--json` 保持机器可读，异常可见且不混入提示。禁止远程检查失败报 up to date。替身验证无子进程和网络请求。

## 2. 原生 list 与显式回退

- [x] 将 `internal/cli/install.go` 的 `newListCmd()` 移至 `internal/cli/list.go`，支持 `list [query]`（不区分大小写的 Go 正则，无效表达式退出 2）、`--json`（数组，空为 `[]`）、`--outdated`（筛本地 Outdated，不调用 git fetch）。列出 Name/Version/Source/Updated/Info，保留 global、held、deprecated、失败、架构和自动生成来源信息。
- [x] `list/status/search --official` 显式调用官方对应命令，保留官方退出码与支持的参数，禁止拼接 shell 字符串。对 `--json`、`--offline` 等不支持的组合返回用法错误。默认不自动回退。测试 `internal/cli` 查询、错误、参数转发、退出码与 JSON。

## 3. 搜索与验证

- [x] 优化 `internal/scoop/scoop.go` 中 `Search`：按文件名先筛，只解析名称候选；若没有有效命中，再扫描描述。保持排序、bucket 过滤、描述上限和损坏文件处理。`internal/scoop/scoop_test.go` 添加回归测试和 benchmark。
- [x] `.github/workflows/ci.yml` 保留 Ubuntu 并加 Windows。用隔离 fixture 补 Windows junction 测试及可选、只读的官方结构化差异测试，无法执行时明确跳过及原因。更新 `README.md` 帮助、回退限制与验证步骤。
- [x] 运行 `gofmt`（仅改动的 Go 文件）、`go test -count=1 ./...`、`go vet ./...`、`go build ./...`。委派方独立复核 diff，验证输出、错误路径和是否误调外部命令。报告未测项；不修改版本号、不提交。

## 后续批次

以下为下一阶段建议，四个命令均未在首批实现。继续由 Go 处理本地查询，官方 Scoop 负责安装、更新和卸载。建议一次交付一个命令，先核对官方行为和实际耗时，再决定是否扩大支持范围。

> 进度（2026-12-21）：`prefix`、`bucket list`、`which`、`info` 已实现并通过测试。

| 优先级 | 拟新增命令 | 用户需求 | 排序依据 |
| --- | --- | --- | --- |
| P1 | `scoop-sp prefix <app>` | 获取可直接用于脚本的安装路径 | 查询单个应用即可，优先复用现有路径和版本解析逻辑 |
| P1 | `scoop-sp bucket list` | 查看本机所有已注册 bucket | 可复用目录枚举和清单布局判断，无需同步仓库 |
| P2 | `scoop-sp which <command>` | 定位 Scoop shim 实际指向的文件 | 先验证 Windows 命令解析顺序和不同 shim 格式 |
| P2 | `scoop-sp info <app>` | 同时查看安装状态与清单信息 | 先约定同名应用的来源选择和联网边界 |

### P1 · `prefix`

- **范围**。按官方 `libexec/scoop-prefix.ps1` 的顺序先查用户安装，再查全局安装。正常布局返回 `current` 路径，`NO_JUNCTION` 下按官方 `currentdir` 规则选取版本目录。单独覆盖 `scoop` 自身，避免沿用列表中排除它的规则。
- **输出**。默认成功时标准输出仅含一行可用路径，便于脚本接收。找不到应用或路径不可读时返回非零退出码，诊断写入标准错误，避免输出猜测的路径。
- **验收**。对照用户与全局同名、仅全局安装、失效 junction、多版本、中文和带空格路径。核对路径、退出码和标准错误，确认查询不扫描全部应用、不启动 Scoop 或 PowerShell。

### P1 · `bucket list`

- **范围**。在 `internal/cli/bucket.go` 新增独立的 `list` 子命令。复用 `internal/scoop` 的 bucket 目录和清单布局逻辑，只给 `list` 启用本地查询。保留 `bucket status` 的远端检查与 `bucket sync` 的同步行为。
- **输出**。参考官方 `lib/buckets.ps1` 的 `list_buckets`，按名称稳定列出 `Name`、`Source`、`Updated`、`Manifests`。区分 Git 仓库和普通目录。仅使用本地信息，无法确认来源或更新时间时标记未知，不用目录时间冒充提交时间。
- **验收**。覆盖空目录、不可读目录、无 Git、现代 `bucket/`、旧式根目录和嵌套清单。核对清单计数，排除 `.git/` 和已弃用清单。记录旧布局与官方统计口径的差异。空列表的 JSON 为 `[]`，读取失败应有明确错误。验证不会执行 `fetch`、`pull` 或 `scoop update`。

### P2 · `which`

- **先补测试**。以官方 `libexec/scoop-which.ps1` 和 `Get-CommandPath` 为对照，在临时 `PATH` 与 `shims` 目录中构造 `.exe` 配套 `.shim`、`.cmd`、`.ps1`、用户与全局同名、普通可执行文件遮蔽、目标缺失及损坏文件等样本。
- **范围**。按实际查找顺序解析有测试覆盖的 shim 格式。只读取文件和元数据，不执行待查命令或 shim 脚本。无法可靠解析时给出原因，允许用户显式选择 `--official`。
- **验收**。核对解析出的目标文件、带引号和空格的路径、大小写及失败退出码。用带调用记录的替身确认解析期间没有运行目标程序。无法覆盖的格式在帮助和 README 中列明。

### P2 · `info`

- **本地信息优先**。先支持应用名和 `bucket/app`，复用安装记录与本地清单读取逻辑。分别展示安装版本、清单版本、来源、用户或全局范围、架构、锁定状态、描述、主页和依赖。多 bucket 同名时明确显示选中的来源，避免将其他来源的清单当作已安装版本的更新依据。
- **远程信息单独评估**。默认不请求远程清单、下载大小或上游版本。确有需求时再设计显式联网选项，复用超时、响应大小限制和代理配置。远程请求失败时保留本地结果，注明哪些信息无法确认。需要官方完整行为时可显式使用 `--official`。
- **验收**。覆盖已安装、仅有清单、同名多来源、URL 安装、自动生成清单、已弃用、清单缺失与损坏元数据。通过本地 HTTP 测试服务器和共享路径读取替身确认默认查询没有远程访问，文本及 JSON 都能区分未安装、未知与读取失败。

### 共同验收与交付

1. 以首批参考的 Scoop `fdd8f6a7` 为起点，记录实际对照版本。在隔离目录中先建立官方行为样本，比较关键字段、顺序、标准输出、标准错误及退出码。说明有意保留的差异，不承诺复现 PowerShell 管道对象。
2. 延用 `--json` 和显式 `--official` 约定。原生查询不因根目录探测、代理配置或解析失败自动启动 Scoop。官方模式只转发支持的参数并保留退出码，不兼容的组合在启动前返回 `2`。补测参数包含空格、特殊字符和前导 `-` 的情况。
3. 在 Windows 和 Ubuntu 运行 `go test -count=1 ./...`、`go vet ./...` 和 `go build ./...`。Windows 单独验证 junction、shim 和官方脚本对照，记录 PowerShell 5.1 与 7 的覆盖情况。无法执行的项目列明原因。
4. 在同一台机器、同一组应用与 bucket 上比较新构建的二进制和官方命令。分别记录 PowerShell 直接调用与 CMD 启动耗时，预热后至少测五次取中位数。首批回归参考目标为 `list` 和 `status --local` 各 50 ms、名称搜索 100 ms。新命令单独建立基线，不将单次绝对耗时作为 CI 断言。
5. 每个命令验收后更新 CLI 帮助、README 命令树、示例、退出码与已知差异，再根据实测收益和使用反馈安排下一项。

### 暂缓事项

| 事项 | 当前处理 | 重新评估条件 |
| --- | --- | --- |
| 用 Go 重写 `install`、`update`、`uninstall` | 继续调用官方 Scoop，保留现有参数和失败处理，不自动重试写操作 | 有明确性能瓶颈，并能在隔离环境验证依赖、哈希校验、安装脚本、持久化数据、全局权限及失败恢复 |
| 全局拦截 `scoop` | 保留 `scoop-sp` 显式入口，不替换官方 shim，不改写 PATH 或 PowerShell profile | 收集日常使用反馈后，再评估跨终端参数透传、自定义命令与别名、递归回退、升级兼容和一键停用方案 |
| 持久化缓存与后台服务 | 优先使用单次查询内的数据复用 | 实测确认磁盘读取仍是瓶颈，并能覆盖外部更新、并发写入、缓存失效和异常恢复 |
