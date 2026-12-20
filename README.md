# scoop-sp

`scoop-sp` 是一个用 Go 编写的 Scoop 辅助命令行工具，封装 `scoop`、`git` 与 GitHub，用来管理个人 bucket（默认 `aascer-bucket`）。

它不重复实现 Scoop 的功能：安装、清理、版本检查仍然交给 `scoop` 与仓库自带的 `bin/checkver.ps1`，`scoop-sp` 负责统一交互、编排流程、校验结果与同步仓库。

## 功能

- `help` / `version`：查看用途、子命令与版本
- `alias install`：把 `sp` 别名写入 PowerShell 5.1 / 7 profile（Scoop 安装时自动执行）
- `install`：一键安装软件（优先个人 bucket，支持 `bucket/app`、本地清单路径、URL）
- `uninstall`（别名 `remove` / `rm`）：卸载软件（封装 `scoop uninstall`，支持 `-g`、`--purge`、`--yes`）
- `hold` / `unhold`：锁定/解除锁定软件，阻止或恢复 `scoop update` 更新（支持 `-g`）
- `search` / `list` / `status` / `update`：搜索、已安装列表、过期检查与更新；`search`、`list`、`status` 默认由 Go 直接读取本地 bucket 清单、apps 目录、安装元数据计算，不启动 PowerShell/Scoop；`status` 默认并行对 Scoop 与所有 bucket 执行 `git fetch`，支持 `--local` 仅跳过 Git、`--offline` 同时跳过 Git 与远程/UNC 清单（相关状态标为 `unknown`）；三者均支持 `--official` 显式回退官方 `scoop` 命令
- `clean`：清理 Scoop 下载缓存与旧版本目录，支持 `--dry-run` 预览
- `manifest`：校验清单、运行 `checkver -Update` 补全版本与哈希、同步 README 软件表、提交并推送到个人 bucket 仓库；`manifest add --github owner/repo` 可从 GitHub 最新 Release 自动生成清单；`manifest add <bucket>/<app>` 从上游 bucket 拉取清单并记录上游来源，`manifest sync` 检查并同步上游修改
- `bucket`：同步本地仓库 clone 与本机 Scoop bucket
- `source`（别名 `upstream`）：查看或切换已安装软件的上游 bucket，无需重装
- `doctor`：检查 scoop / git / pwsh / gh / 代理 / bucket / schema 状态
- `config`：查看和修改配置

## 安装

通过 Scoop 安装（需要已添加个人 bucket）：

```pwsh
scoop bucket add aascer https://github.com/aascer39/aascer-bucket.git
scoop install aascer/scoop-sp
```

安装后验证：

```pwsh
scoop-sp version
scoop-sp doctor
sp version          # 清单的 post_install 会自动写入 PowerShell 别名，新开窗口生效
```

发布包由 GitHub Actions 在推送 `v*` 标签时构建，产物包括
`scoop-sp_<version>_windows_amd64.zip`、`arm64`、`386` 以及
`scoop-sp_<version>_checksums.txt`，可在 [Releases](https://github.com/aascer39/spcli/releases) 查看。

## 构建

需要 Go 1.27+（Windows）。

```pwsh
go build -trimpath -ldflags "-s -w -X github.com/aascer39/spcli/internal/cli.Version=0.1.6" -o bin/scoop-sp.exe ./cmd/scoop-sp
```

运行测试：

```pwsh
go vet ./...
go test ./...
```

## 配置

配置文件默认位于 `%APPDATA%\scoop-sp\config.toml`（若旧版 `%APPDATA%\spcli\config.toml` 存在且新路径不存在会自动沿用），可用 `--config` 或环境变量 `SCOOP_SP_CONFIG` 指定。

```toml
[scoop]
root = ""                                # 留空自动探测（scoop prefix scoop）

[bucket]
name = "aascer"
repo = "https://github.com/aascer39/aascer-bucket.git"
branch = "master"
local_path = "D:\\Projects\\aascer-bucket"
prefer_personal = true                   # install 时同名清单优先用个人 bucket

[network]
proxy = "http://127.0.0.1:7890"          # 留空则读环境变量或 scoop config proxy

[github]
use_gh = true

[ui]
lang = "zh"
color = "auto"
```

常用配置命令：

```pwsh
scoop-sp config init
scoop-sp config set bucket.local_path D:\Projects\aascer-bucket
scoop-sp config set network.proxy http://127.0.0.1:7890
scoop-sp config list
scoop-sp config get bucket.branch
```

环境变量覆盖：`SCOOP_SP_CONFIG`、`SCOOP_SP_BUCKET_DIR`、`SCOOP_SP_BUCKET_NAME`、`SCOOP_SP_PROXY`（兼容旧版 `SPCLI_*`）。

## 命令

```text
scoop-sp
├── help [command]
├── version
├── alias install
├── doctor
├── install <app|bucket/app|manifest.json|url>...  [-g] [--no-update] [--verify]
├── uninstall <app>...  [-g] [--purge] [--yes]
├── hold <app>...  [-g]
├── unhold <app>...  [-g]
├── search <keyword> [--bucket <name>] [--json] [--official]
├── list [query] [--outdated] [--json] [--official]
├── status [--local|--offline] [--json] [--official]
├── update [app...] [--all]
├── clean [cache|apps|all] [--dry-run] [--yes] [--keep N]
├── manifest
│   ├── add <manifest.json|url|bucket/app> [--from-bucket <bucket>/<app>] [--github <owner/repo>] [--name N] [--repo owner/repo] [--ref R] [--sync-mode full|script-only] [--no-track] [--no-push] [--verify]
│   ├── update [app...] [--all] [--no-push]
│   ├── sync [app...] [--all] [--check] [--dry-run] [--force] [--no-push]
│   ├── track <bucket>/<app> [--repo owner/repo] [--ref R] [--name N] [--sync-mode full|script-only] [--no-push]
│   ├── validate [app...]
│   └── list [--upstream]
├── bucket
│   ├── sync [--no-push]
│   └── status
├── source [app] [bucket] [--all <bucket>] [--dry-run] [--update] [--yes]
└── config
    ├── init [--force]
    ├── path
    ├── list
    ├── get <key>
    └── set <key> <value>
```

常用示例：

```pwsh
scoop-sp doctor
scoop-sp install nu
scoop-sp install aascer/uv --verify
scoop-sp install .\bucket\trzsz.json
scoop-sp uninstall nu
scoop-sp uninstall nu --purge --yes
scoop-sp hold nu
scoop-sp unhold nu
scoop-sp search nu
scoop-sp search nu --json
scoop-sp search nu --official
scoop-sp list
scoop-sp list '^nu$'
scoop-sp list --outdated
scoop-sp list --json
scoop-sp status
scoop-sp status --local
scoop-sp status --offline --json
scoop-sp status --official --local
scoop-sp clean all --dry-run
scoop-sp clean cache --keep 5 --yes
scoop-sp manifest add .\mytool.json
scoop-sp manifest add extras/magpie-ai
scoop-sp manifest add extras/magpie-ai --sync-mode script-only
scoop-sp manifest add --from-bucket main/uv
scoop-sp manifest add --github sharkdp/fd
scoop-sp manifest add --github https://github.com/junegunn/fzf --name fzf
scoop-sp manifest update --all
scoop-sp manifest sync --all --check
scoop-sp manifest sync --all
scoop-sp manifest track extras/magpie-ai
scoop-sp manifest track extras/magpie-ai --sync-mode script-only
scoop-sp manifest validate
scoop-sp bucket sync
scoop-sp source
scoop-sp source nu
scoop-sp source nu aascer
scoop-sp source --all aascer --dry-run
```

## 上游同步（manifest add / track / sync）

从上游 bucket 复制清单时，`scoop-sp` 会记录上游仓库、文件路径、原始内容哈希和基线快照到个人 bucket 仓库的 `.spcli/upstream/<app>.json`：

```pwsh
scoop-sp manifest add extras/magpie-ai          # 从官方 extras 拉取并记录上游
scoop-sp manifest add extras/magpie-ai --sync-mode script-only
scoop-sp manifest add extras/some-app --name someapp --repo owner/repo
scoop-sp manifest track main/nu                 # 为已有清单补记上游来源
scoop-sp manifest track extras/magpie-ai --sync-mode script-only
scoop-sp manifest list --upstream               # 查看跟踪状态与同步模式
```

后续可以检查并同步上游修改：

```pwsh
scoop-sp manifest sync --all --check            # 只检查上游是否变化
scoop-sp manifest sync --all --dry-run          # 预览同步结果
scoop-sp manifest sync --all                    # 同步全部已跟踪应用
scoop-sp manifest sync magpie-ai winc           # 同步指定应用
scoop-sp manifest sync magpie-ai --force        # 忽略冲突，强制采用上游清单
scoop-sp manifest sync --all --no-push          # 只提交本地，不推送
```

- 内置官方 bucket 映射：`main`、`extras`、`versions`、`java`、`sysinternals`、`nerd-fonts`；其它 bucket 可通过 `--repo owner/repo` 指定，或从本机已添加 bucket 的 git remote 推断。
- 上游只修改 `version`、`url`、`hash` 等自动字段时直接采用新清单；本地有自定义字段（例如 `notes`）时保留本地修改；本地与上游同时修改同一非自动字段会报告冲突（退出码 4），默认不覆盖，需人工处理或 `--force`。
- 同步模式 `script-only`（默认）：只同步 `pre_install`、`installer`、`shortcuts`、`persist`、`checkver`、`autoupdate` 等安装脚本与元数据，保留本地 `version`、具体 `url`/`hash`。上游仅修改版本字段时不会触发同步，版本由本清单自己的 `checkver`/`autoupdate` 或 `manifest update` 更新；`full` 会完整同步上游清单。
- 例如 `magpie-ai` 配置为 `script-only`，安装脚本来自 `ScoopInstaller/Extras`，版本跟踪 Magpie latest 通道。
- 同步后自动运行 `checkver -Update`、校验清单并同步 README，然后提交推送；默认 commit 信息为 `chore(bucket): sync upstream manifests (<apps>)`。
- 配合个人 bucket 仓库的 `.github/workflows/upstream-sync.yml` 可每 3 天自动检查上游修改，也支持 `workflow_dispatch` 手动触发。

## manifest add 流程

1. 加锁并拉取本地 bucket 仓库（工作区不干净会中止）。
2. 读取或生成清单：
   - 本地文件 / URL / `--from-bucket` 复制；
   - `--github owner/repo`：读取最新 Release，自动选择 Windows `.zip` / `.exe` 资产，识别 `64bit` / `32bit` / `arm64`、`extract_dir` 与主程序 `bin`，并计算 SHA256。
3. 写入 `bucket/<name>.json`，做结构校验与 Scoop `schema.json` 校验。
4. 运行 `pwsh .\bin\checkver.ps1 -App <name> -Update` 补全最新版本、下载地址与哈希。
5. 更新 README 中 `<!-- apps:start -->` 与 `<!-- apps:end -->` 之间的软件表。
6. 可选 `--verify` 本地试装。
7. `git add`、`git commit -m "feat(bucket): add <name>"`、推送到配置的分支；推送后执行 `scoop update` 同步本机 bucket。

`--github` 生成的清单会带 `checkver: "github"` 与按架构的 `autoupdate`（URL、含版本号的 `extract_dir` / `bin` 会替换为 `$version`），后续可由 Excavator 自动维护；如果 tag 带自定义前缀（例如 `jq-1.8.2`），会自动生成带 `regex` 的 checkver 对象。目前自动生成支持 `.zip` 和 `.exe`；安装器型 `.exe`（Setup/Installer）会被跳过，遇到 `.msi`、`.7z` 或压缩包内没有 `.exe` 时会报错并提示手动编写清单。

任何一步失败都会回滚本次写入的文件，不会影响仓库其他内容。

## 本地查询与官方回退

`list`、`search`、`status` 默认走 Go 原生本地查询，不启动 `scoop` / PowerShell，也不因 root 或 proxy 探测调用 `scoop`：

- `list [query]`：仅读取本地 apps 目录与安装元数据（不加载更新清单、不执行 Git/HTTP/UNC 读取），列出已安装软件（Name / Version / Source / Updated / Info），保留 global、held、deprecated、failed、unknown、架构与来源信息；来源为 `<root>/workspace/<app>.json` 时显示 `<auto-generated>`。`query` 是按名称匹配、不区分大小写的 Go 正则，无效表达式退出码 2；`--json` 输出数组（无结果时输出 `[]`）；无匹配、无更新与无已安装软件在文本输出中分别提示。`--outdated` 使用离线模式（跳过 Git 与远程/UNC 清单），只保留本地判定为可更新的软件。
- `search <keyword>`：先在文件名中筛选并只解析名称候选清单；没有有效名称命中时再扫描描述（最多 50 条）。排序、bucket 过滤和损坏清单跳过行为与之前一致。
- `status`：默认并行 `git fetch` 检查 Scoop 与 bucket；`--local` 仅跳过 Git，仍按安装元数据读取清单；`--offline` 同时跳过 Git 与远程/UNC 清单，并把相关软件标记为 `unknown`（不会误报为已是最新）。`--json` 输出 `{remote, apps}` 结构，异常（`unknown`、`error`、`networkFailure`）包含在 JSON 中，不混入提示文本。主 apps 目录不可读会返回错误，缺省的全局 apps 目录不存在则忽略。原生查询优先读取可移植的 `<root>/config.json`，其次才是 XDG 配置（含代理、`NO_JUNCTION`、`GLOBAL_PATH`）。
- 缺失/不可读的安装元数据、null/损坏/空版本清单、远程网络失败与“确认已移除”是不同状态：前者标为 `unknown`/`failed` 并附带 `error`，不会当作健康、假定 `main` bucket 或伪装成 `manifest removed`。
- `--official` 是显式回退：`search --official`、`list --official` 和 `status --official` 会把支持的参数以参数列表形式直接转发给官方 `scoop`，保留其退出码，不拼接 shell 字符串。默认不会自动回退。`--official` 与 `--json`、`list --official --outdated`、`search --official --bucket`、`status --official --offline` 等官方命令不支持的组合返回用法错误（退出码 2）且不调用 `scoop`。官方命令支持哪些参数由本机 Scoop 版本决定。
- 独立客户端不承诺与 PowerShell 的 `scoop` 对象输出完全兼容；`scoop-sp` 不会替换或拦截官方 `scoop`，写操作（install/update/uninstall/hold/clean 等）仍代理给原实现。

**下一阶段规划（尚未实现）**

优先增加 `prefix` 和 `bucket list`，随后评估 `which` 和 `info`。安装、更新、卸载继续交给官方 Scoop，暂缓全局拦截 `scoop`。各命令的范围、兼容性风险和验收条件见[本地查询计划的后续批次](docs/superpowers/plans/2026-12-20-scoop-local-queries.md#后续批次)。

## 验证

```pwsh
gofmt -l internal            # 应无输出（或仅对改动的 Go 文件执行 gofmt -w）
go test -count=1 ./...
go vet ./...
go build ./...
```

- Windows 上会运行隔离 fixture 的 NTFS junction 测试（非 Windows 会明确跳过并给出原因）。
- 可选的官方结构化差异测试默认跳过；需要本机 Windows + Scoop 时，可显式运行只读比较（读取 `scoop export`，不写入真实 Scoop）：

```pwsh
$env:SPCLI_TEST_OFFICIAL_DIFF = '1'
go test -count=1 ./internal/scoop -run TestOfficialScoopStructuredDiff
```

## 切换上游 bucket（source）

每个已安装软件的来源记录在 `apps\<app>\current\scoop-install.json`（旧版本可能是 `install.json`）的 `bucket` 字段。`scoop-sp source` 只改这份元数据，不重新安装：

```pwsh
scoop-sp source                      # 列出所有已安装软件及其上游
scoop-sp source nu                   # 查看 nu 的上游、元数据路径和提供清单的 bucket
scoop-sp source nu aascer            # 把 nu 的上游切换到 aascer（参数为目标 bucket）
scoop-sp source --all aascer         # 批量切换目标 bucket 中有清单的已安装软件
scoop-sp source nu aascer --update   # 切换后立即 scoop update nu，从新上游更新/重装
```

行为说明：

- 目标 bucket 必须已存在且包含 `<app>.json`，否则退出码 2。
- 切换时写入 `bucket` 并删除 `url` 字段（否则 `scoop update` 会优先使用旧 URL），`architecture`、`hold` 等其他字段保持不变。
- 已经是目标 bucket（且没有 `url`）时为无操作。
- 缺少安装元数据的软件（如 `scoop` 自身）在列表中显示 `-`，批量切换时跳过。
- `--dry-run` 只预览；`--all` 默认会请求确认，加 `--yes` 跳过；支持全局 `--json`。

## 清理范围

- `clean cache`：`<scoop root>\cache` 下的下载缓存，`--keep N` 保留最近 N 个。
- `clean apps`：执行 `scoop cleanup *` 删除旧版本目录；预览模式会列出非 current 的版本目录与体积。
- `clean all`：两者都做。
- 不会触碰 `persist/`、`shims/` 与 `buckets/` 中的文件。

## 退出码

| 退出码 | 含义 |
| --- | --- |
| 0 | 成功 |
| 1 | 一般错误 |
| 2 | 用法 / 参数错误 |
| 3 | 外部工具缺失或执行失败 |
| 4 | 清单校验或 checkver 失败 |
| 5 | 网络 / Git / 文件操作失败 |

## 目录结构

```text
spcli/
├── cmd/scoop-sp/main.go          # 入口
├── internal/
│   ├── cli/                   # cobra 命令
│   ├── config/                # 配置加载与保存
│   ├── execx/                 # 外部命令执行（代理注入、日志、流式输出）
│   ├── scoop/                 # Scoop 路径探测、清单读取、搜索
│   ├── manifest/              # 清单校验、schema 校验、README 软件表同步
│   ├── repo/                  # 个人 bucket 仓库的 clone/pull/commit/push 与锁
│   ├── clean/                 # 缓存与旧版本清理计划
│   └── ui/                    # 表格、JSON、确认与颜色
└── go.mod
```
