# scoop-sp

`scoop-sp` 是一个用 Go 编写的 Scoop 辅助命令行工具，封装 `scoop`、`git` 与 GitHub，用来管理个人 bucket（默认 `aascer-bucket`）。

它不重复实现 Scoop 的功能：安装、清理、版本检查仍然交给 `scoop` 与仓库自带的 `bin/checkver.ps1`，`scoop-sp` 负责统一交互、编排流程、校验结果与同步仓库。

## 功能

- `help` / `version`：查看用途、子命令与版本
- `alias install`：把 `sp` 别名写入 PowerShell 5.1 / 7 profile（Scoop 安装时自动执行）
- `install`：一键安装软件（优先个人 bucket，支持 `bucket/app`、本地清单路径、URL）
- `uninstall`（别名 `remove` / `rm`）：卸载软件（封装 `scoop uninstall`，支持 `-g`、`--purge`、`--yes`）
- `hold` / `unhold`：锁定/解除锁定软件，阻止或恢复 `scoop update` 更新（支持 `-g`）
- `search` / `list` / `status` / `update`：搜索、查看安装列表、检查过期软件与更新。运行 `status` 时，如果确认 Scoop 或 bucket 过期，会自动执行一次 `scoop update`，然后显示可更新的软件。加上 `--json`、`--local` 或 `--offline` 可跳过自动更新。前三个命令均支持 `--official` 调用官方 Scoop。
- `clean`：清理 Scoop 下载缓存与旧版本目录，支持 `--dry-run` 预览
- `self-update`：从 GitHub Releases 检查并更新 `scoop-sp` 自身（校验 SHA256 后按安装方式替换 exe 或切换 Scoop 版本目录），支持 `--check`、`--yes`、`--json`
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
go build -trimpath -ldflags "-s -w -X github.com/aascer39/spcli/internal/cli.Version=0.1.13" -o bin/scoop-sp.exe ./cmd/scoop-sp
```

运行测试：

```pwsh
go vet ./...
go test ./...
```

`version` 和 `config path` 直接输出版本或配置路径，配置文件损坏时也可以使用。运行 `bucket list --verbose` 可在标准错误中查看并行查询的总耗时，以及每个 bucket 的清单统计和元数据读取耗时。可配合 `--json` 使用。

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

### 终端显示

交互终端会显示分区标题和结果数量。表格按中英文字符的显示宽度对齐，空间不足时换行，宽度小于 48 列时逐条显示。Windows 默认读取控制台可见宽度，也可以用环境变量 `COLUMNS` 指定列数。

`ui.color = "auto"` 默认只在终端启用颜色。设置为 `"never"` 可关闭颜色，设置为 `"always"` 可为重定向的文本表格启用颜色。设置非空的 `NO_COLOR` 或 `TERM=dumb` 时关闭颜色。使用 `--json` 获取结构化数据。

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
├── search <keyword> [--bucket <name>] [--json] [--official] [--no-update]
├── list [query] [--outdated] [--json] [--official] [--no-update]
├── status [--local|--offline] [--json] [--official]
├── prefix <app> [--json] [--official]
├── which <command> [--json] [--official]
├── info <app|bucket/app> [--json] [--official] [--no-update]
├── update [app...] [--all] [--no-update]
├── self-update [--check] [--yes]
├── clean [cache|apps|all] [--dry-run] [--yes] [--keep N]
├── manifest
│   ├── add <manifest.json|url|bucket/app> [--from-bucket <bucket>/<app>] [--github <owner/repo>] [--name N] [--repo owner/repo] [--ref R] [--sync-mode full|script-only] [--no-track] [--no-push] [--verify]
│   ├── update [app...] [--all] [--no-push]
│   ├── sync [app...] [--all] [--check] [--dry-run] [--force] [--no-push]
│   ├── track <bucket>/<app> [--repo owner/repo] [--ref R] [--name N] [--sync-mode full|script-only] [--no-push]
│   ├── validate [app...]
│   └── list [--upstream]
├── bucket
│   ├── list [--json] [--official]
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
scoop-sp status             # 按需同步清单，直接查看可更新的软件
scoop-sp update             # 同步 Scoop 和 bucket，随后显示本地软件状态
scoop-sp status --local
scoop-sp status --offline --json
scoop-sp status --official --local
scoop-sp prefix nu
scoop-sp prefix nu --json
scoop-sp which nu
scoop-sp info nu
scoop-sp info main/nu --json
scoop-sp bucket list
scoop-sp bucket list --json
scoop-sp self-update --check
scoop-sp self-update --yes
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
   - `--github owner/repo`：读取最新 Release，自动选择 Windows 便携式 EXE 或 ZIP、7z、tar.gz、tgz 压缩包，识别 `64bit` / `32bit` / `arm64`、`extract_dir` 与主程序 `bin`，并计算 SHA256。
3. 写入 `bucket/<name>.json`，做结构校验与 Scoop `schema.json` 校验。
4. 运行 `pwsh .\bin\checkver.ps1 -App <name> -Update` 补全最新版本、下载地址与哈希。
5. 更新 README 中 `<!-- apps:start -->` 与 `<!-- apps:end -->` 之间的软件表。
6. 可选 `--verify` 本地试装。
7. `git add`、`git commit -m "feat(bucket): add <name>"`、推送到配置的分支；推送后执行 `scoop update` 同步本机 bucket。

`--github` 生成的清单会带 `checkver: "github"` 与按架构的 `autoupdate`（URL、含版本号的 `extract_dir` / `bin` 会替换为 `$version`），后续可由 Excavator 自动维护；如果 tag 带自定义前缀（例如 `jq-1.8.2`），会自动生成带 `regex` 的 checkver 对象。安装器型 EXE（Setup/Installer）会被跳过。MSI 和缺少可执行文件的压缩包需要手动编写清单。

生成清单时只读取压缩包目录或流式扫描文件头，临时下载的文件在生成结束后清理。读取 `.7z` 需要 PATH 中有 `7z` 或 `7zz`（可执行 `scoop install 7zip`）。读取 `.tar.gz` / `.tgz` 使用 Go 内置解码器，解压数据须小于 4 GiB。单个压缩包最多扫描 100,000 个普通文件。

任何一步失败都会回滚本次写入的文件，不会影响仓库其他内容。

## 本地查询与官方回退
### 查询和升级前自动同步

直接运行 `scoop-sp search nu`、`scoop-sp info nu` 或 `scoop-sp list --outdated`，即可按同步后的清单查看结果。`install` 在选择个人 bucket 前同步，`update nu` 和 `update --all` 在升级前同步。多个目标共用一次检查，`search --bucket main`、`info main/nu` 和 `install main/nu` 只检查指定的 bucket。直接安装本地 JSON 或 URL 时跳过检查。

- 并行检查已注册的 Git bucket，只对工作区干净且能快进的仓库应用更新。认证失败、分支分叉或本地有改动时，打印警告并继续使用本地清单。
- 一分钟内，如果当前分支、远端跟踪分支与最近抓取的提交一致，复用检查结果。需要立即检查远端时运行 `scoop-sp status`。
- `--no-update` 跳过工具的自动同步。原生查询使用 `--json` 时也跳过同步。`--official` 由官方 Scoop 处理。普通 `list`、`prefix` 和 `which` 直接查询本机状态。

### 查询范围


`list`、`search`、`status`、`prefix`、`which`、`info` 和 `bucket list` 由 Go 直接读取本地数据，探测根目录和代理时不会启动 Scoop 或 PowerShell。

Scoop 的清单、安装元数据和配置 JSON 支持 UTF-8 以及带 BOM 的 UTF-16 LE / BE。用 `source` 切换来源时，修改后的安装元数据以 UTF-8 写回。

- `list [query]`：仅读取本地 apps 目录与安装元数据（不加载更新清单、不执行 Git/HTTP/UNC 读取），列出已安装软件（Name / Version / Source / Updated / Info），保留 global、held、deprecated、failed、unknown、架构与来源信息；来源为 `<root>/workspace/<app>.json` 时显示 `<auto-generated>`。`query` 是按名称匹配、不区分大小写的 Go 正则，无效表达式退出码 2；`--json` 输出数组（无结果时输出 `[]`）；无匹配、无更新与无已安装软件在文本输出中分别提示。`--outdated` 同步 bucket 后按本地清单判断（跳过远程/UNC 清单），只保留本地判定为可更新的软件。
- `search <keyword>`：递归搜索现代和旧式 bucket 的有效清单，先按文件名筛选，只解析名称候选。没有有效名称命中时，按描述、可执行文件名、bin 别名和快捷方式名称匹配，最多返回 50 条。命令和快捷方式优先取 Scoop 默认架构对应的清单字段，缺省时回退到通用字段。
- `status`：默认并行执行 `git fetch`。检查全部成功且确认 Scoop 或 bucket 过期时，文本模式会自动执行一次 `scoop update`，然后根据新清单计算状态。已安装的软件不会自动升级。普通非 Git bucket 跳过 Git 比较但仍读取本地清单。部分仓库检查失败时，仍会用本次 fetch 的结果单独快进已确认落后、分支未切换且工作区干净的 bucket。无法快进的 bucket 保留本地状态并显示警告。单独使用 `--json` 时仍执行 fetch 并报告 `remote.scoopOutdated` / `remote.bucketsOutdated`，但不自动更新。`--local` 仅跳过 Git，仍按安装元数据读取清单；`--offline` 同时跳过 Git 与远程/UNC 清单，并把相关软件标记为 `unknown`（不会误报为已是最新）。`--json` 输出 `{remote, apps}` 结构，异常（`unknown`、`error`、`networkFailure`）包含在 JSON 中，不混入提示文本。主 apps 目录不可读会返回错误，缺省的全局 apps 目录不存在则忽略。原生查询优先读取可移植的 `<root>/config.json`，其次才是 XDG 配置（含代理、`NO_JUNCTION`、`GLOBAL_PATH`）。
- 缺失/不可读的安装元数据、null/损坏/空版本清单、远程网络失败与“确认已移除”是不同状态：前者标为 `unknown`/`failed` 并附带 `error`，不会当作健康、假定 `main` bucket 或伪装成 `manifest removed`。
- `prefix <app>`：按官方 `scoop prefix` 顺序先查用户安装再查全局安装，成功时标准输出仅一行路径。目标路径必须是目录；开启 `NO_JUNCTION` 时非 `scoop` 应用返回按安装元数据选出的当前版本目录（`scoop` 自身仍返回 `current`），应用目录缺失时继续检查全局安装，但目录被文件占用或读取/stat 失败会返回错误（退出码 5）而不会回退到全局安装；失效 junction 不会输出猜测路径，缺少版本安装元数据时返回未找到而不是退化为应用目录。找不到应用退出码 1，路径不可读或不是目录退出码 5，诊断写入标准错误。`--json` 输出 `{app, path, global}`；`--official` 转发给官方 `scoop prefix`。
- `bucket list`：按名称排序列出本机 bucket（Name / Source / Updated / Manifests），仅读取本地信息，不执行 `fetch`、`pull` 或 `scoop update`。Git 仓库的 Source 取 `remote.origin.url`、Updated 取最后一次提交的作者时间（官方 `fdd8f6a7` 使用 `git log --format=%aI -n 1`，即 author date，不是 committer date）；普通目录的 Source 为本地路径（家目录缩写为 `~`）、Updated 为清单目录修改时间；无法确认时标记为 `unknown`（JSON 中为 `sourceUnknown` / `updatedUnknown`），不会用目录时间冒充提交时间。清单计数排除 `.git/` 与 `deprecated/`；现代布局只统计 `bucket/`，旧式根目录布局会统计根目录清单（官方 `list_buckets` 只统计 `<bucket>/bucket`，旧布局会显示 0；官方还会把已知 bucket 提前，这里统一按名称排序，均为有意的差异）。支持 Windows junction（含 `ModeIrregular` 目录项）与符号链接指向的现代和旧式 bucket 根目录，包括其中的嵌套清单，输出保留原始链接路径；根目录可通过链接访问；嵌套目录链接不递归，名称以 `.json` 结尾且目标为可访问文件的链接计入清单。无法读取的 bucket 根链接会返回错误。空列表 JSON 为 `[]`，目录不可读返回错误。`--official` 转发给官方 `scoop bucket list`。
- `which <command>`：按 PATH 顺序查找命令；命中用户/全局 `shims` 目录时解析 shim 目标。支持 `<name>.exe` + `<name>.shim`（读取首行 `path = "..."`）、`.cmd`（读取首行 `@rem` 目标）、`.ps1`（读取首行 `#` 目标）以及仅用户 `shims` 下的 `scoop-*.ps1` 别名（全局 `shims` 不提供别名）。也可传入 Scoop 生成的 shell shim 路径，读取 `#!/bin/sh` 后紧接的目标注释；不会从任意引号参数或脚本正文猜测目标，未覆盖的 shim 格式会报错。命令名大小写不敏感；未写扩展名时 `.ps1` 优先于 PATHEXT 可执行文件，显式写出的可执行扩展名（例如 `tool.exe`）优先于追加 `.ps1` 的同名文件，与 PowerShell 一致。只读取文件和元数据，不执行待查命令或 shim 脚本；普通可执行文件会按 PATH 顺序直接返回（包括遮蔽 shim 的情况）。目标缺失、shim 缺失/损坏或无法解析时退出码 2 并说明原因；自定义脚本等未覆盖格式请用 `--official`。`--json` 输出 `{command, path, shim, kind}`。默认输出原始路径（官方 `scoop which` 会把家目录缩写为 `~`）。
- `info <app|bucket/app>`：按需同步 bucket 后读取本地信息。展示安装版本、清单版本、来源、用户/全局范围、架构、锁定状态、描述、主页与依赖。已安装应用按安装元数据中的 bucket/url 选择清单（`<root>/workspace/<app>.json` 显示为 `<auto-generated>`），不会把其他 bucket 的同名清单当作已安装版本的更新依据；未安装时按 bucket 名称顺序选择第一个有效清单并列出 `candidates`。`manifestStatus` 区分 `ok`、`missing`（未找到清单）、`error`（清单读取/解析失败）与 `unknown`（远程/UNC 清单默认不读取，或安装元数据不可读）；安装状态同样区分未安装、未知与正常。UNC 根目录、UNC 全局目录以及显式的 UNC 清单路径在清理路径、访问文件系统或初始化代理配置之前跳过（`\\server\share` 与 `//server/share` 两种写法均识别），相应状态返回 `unknown`，不会访问网络共享。Windows 的扩展盘符路径（例如 `\\?\C:\Scoop`）按本地路径读取。`--official` 转发给官方 `scoop info`（含远程信息）。
- `--official` 是显式回退：`search --official`、`list --official`、`status --official`、`prefix --official`、`which --official`、`info --official` 和 `bucket list --official` 会把支持的参数以独立 argv 参数直接转发给官方 `scoop`，保留空格、特殊字符与前导 `-` 的边界，保留其退出码，不拼接 shell 字符串。默认不会自动回退。`--official` 与 `--json`、`list --official --outdated`、`search --official --bucket`、`status --official --offline` 等官方命令不支持的组合返回用法错误（退出码 2）且不调用 `scoop`。官方命令支持哪些参数由本机 Scoop 版本决定。
- 独立客户端不承诺与 PowerShell 的 `scoop` 对象输出完全兼容；`scoop-sp` 不会替换或拦截官方 `scoop`，写操作（install/update/uninstall/hold/clean 等）仍代理给原实现。

**后续规划（已实现）**

`prefix`、`bucket list`、`which`、`info` 四个本地查询命令均已实现。安装、更新、卸载继续交给官方 Scoop，暂缓全局拦截 `scoop`。各命令的范围、兼容性风险和验收条件见[本地查询计划的后续批次](docs/superpowers/plans/2026-12-20-scoop-local-queries.md#后续批次)。

## 验证

```pwsh
gofmt -l internal            # 应无输出（或仅对改动的 Go 文件执行 gofmt -w）
go test -count=1 ./...
go vet ./...
go build ./...
```

- Windows 上会运行隔离 fixture 的 NTFS junction 测试（非 Windows 会明确跳过并给出原因）。
- Windows 上的可选官方对照测试默认跳过。安装 Scoop 后可在临时目录中对照 `export`，以及 `prefix`、`which`、`bucket list` 和 `info` 的关键字段。后四个命令分别使用本机可用的 Windows PowerShell 和 PowerShell 7，缺少对应解释器时跳过。测试只读取官方脚本，不使用真实安装数据。

```pwsh
$env:SPCLI_TEST_OFFICIAL_DIFF = '1'
go test -count=1 ./internal/scoop -run '^TestOfficial(ScoopStructuredDiff|LocalQueries)$' -v
```

## 切换上游 bucket（source）

每个已安装软件的来源记录在当前版本的 `scoop-install.json`（旧版本可能是 `install.json`）中。开启 `NO_JUNCTION` 时，`source` 按安装元数据的修改时间选取版本目录。`scoop-sp source` 只改这份元数据，不重新安装：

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

## 自我更新（self-update）

`scoop-sp self-update` 从 GitHub Releases（`aascer39/spcli`）检查并安装自身的新版本，不依赖 Scoop bucket 清单或 PowerShell：

```pwsh
scoop-sp self-update --check      # 只检查是否有新版本
scoop-sp self-update              # 确认后下载并替换当前 exe
scoop-sp self-update --yes        # 跳过确认直接更新
scoop-sp self-update --yes --json # 输出 JSON
```

- 仅支持 Windows；按当前架构选择 `scoop-sp_<version>_windows_<amd64|arm64|386>.zip`，并下载同版本 `scoop-sp_<version>_checksums.txt` 校验 SHA256，校验失败不会修改现有 exe。
- 从 zip 提取 `scoop-sp.exe` 并校验其为 Windows 可执行文件；通过 Scoop 安装时（`apps\scoop-sp\current\scoop-sp.exe` 且 `current` 为目录联接）会创建 `<version>` 目录、写入更新后的 `scoop-manifest.json` 与 `scoop-install.json`、切换 `current` 联接，版本记录随即生效，无需再运行 `scoop update scoop-sp`。其他安装方式仍原子替换当前 exe（`scoop-sp.exe.old` 保留到下次自动清理）。
- 已是最新时退出码 0，不下载资产。`--check` 只检查不下载；`--json` 不弹确认，未加 `--yes` 时等同检查；非交互终端未加 `--yes` 时取消。
- 无法识别为 Scoop 标准链接布局但位于 `apps\scoop-sp\` 下时，仍替换当前 exe 并提示可运行 `scoop update scoop-sp` 同步版本记录。
- `--json` 输出 `{current, latest, available, updated, asset?, path, note?}`。平台不支持退出码 1，网络/校验/解压/替换失败退出码 5。
- `scoop-sp update`（含 `--all` 和指定应用）成功执行 `scoop update` 后，会检查管理的个人 bucket 仓库本地 clone 与 Scoop bucket 目录中的 `bucket/scoop-sp.json`；任一处的版本比当前版本新时自动执行自我更新，失败只打印警告、不影响原命令退出码。
- 直接运行 `scoop-sp update` 会在同步后用本地清单显示软件状态，无需再运行 `scoop-sp status`。显式指定软件名或 `--all` 时执行相应的软件升级。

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
│   ├── selfupdate/            # 自我更新：版本比较、校验、解压与替换
│   └── ui/                    # 表格、JSON、确认与颜色
└── go.mod
```
