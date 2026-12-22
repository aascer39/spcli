# scoop-sp 自我更新设计

日期：2026-12-22

## 目标

新增 `scoop-sp self-update`，让 `scoop-sp` 能从 GitHub Releases 检查并安装自身的新版本，不依赖 Scoop bucket 清单或 PowerShell。现有 `scoop-sp update` 继续只转发 `scoop update`，行为不变。

## 非目标

- 不做启动时自动检查或后台静默更新。
- 不自动更新通过 Scoop 安装的版本记录（不修改 `apps\scoop-sp` 的安装元数据）。
- 不支持预发布版本、回滚到旧版本或自定义更新源。

## 行为

命令：`scoop-sp self-update [--check] [--yes] [--json]`

1. 仅支持 Windows（`GOOS=windows`），否则退出码 1 并说明。
2. 当前版本取 `cli.Version`，最新版本取 `aascer39/spcli` 的 GitHub 最新 Release（复用 `internal/github.Client`，沿用代理与 `gh` 配置）。按 `vX.Y.Z` 数字比较；当前版本不是合法三段版本（例如本地开发构建）时视为可更新。
3. 已是最新：退出码 0，不下载任何资产。
4. 有新版本时按 `runtime.GOARCH` 选择资产：`scoop-sp_<version>_windows_<amd64|arm64|386>.zip`，以及 `scoop-sp_<version>_checksums.txt`。缺少对应资产时退出码 5。
5. `--check` 只报告结果；`--json` 不弹确认，未加 `--yes` 时等同于检查；非交互终端且未加 `--yes` 时取消；其余情况询问确认。
6. 下载校验文件与 zip 到临时目录，按 checksums 文件校验 zip 的 SHA256，不匹配时退出码 5 且不触碰现有 exe。
7. 从 zip 中提取根目录的 `scoop-sp.exe` 到当前 exe 同目录的临时文件，确认文件头为 `MZ` 后替换：
   - 清理上次遗留的 `scoop-sp.exe.old`；
   - 当前 exe 改名为 `scoop-sp.exe.old`；
   - 新文件改名为当前 exe；失败时回滚旧文件；
   - 运行中的旧 exe 无法立即删除时保留 `.old`，下次更新时清理。
8. 若 exe 路径位于 `apps\scoop-sp\` 下，更新后提示可运行 `scoop update scoop-sp` 同步 Scoop 的版本记录。

## 输出

- 文本：报告当前/最新版本、是否有更新、已更新到的版本与路径、Scoop 路径提示、遗留 `.old` 说明。
- `--json`：`{current, latest, available, updated, asset?, path, note?}`，stdout 只输出 JSON。

## 与 `scoop-sp update` 的联动

`scoop-sp update`（含 `--all` 和指定应用）成功执行 `scoop update` 后，检查管理的个人 bucket 仓库本地 clone 与 Scoop bucket 目录中的 `bucket/scoop-sp.json`，取较新的清单版本；若比当前版本新，则自动执行自我更新（等同 `self-update --yes`），失败只打印警告且不影响 `update` 的退出码。

## 退出码

| 退出码 | 场景 |
| --- | --- |
| 0 | 已是最新、检查成功、用户取消或更新成功 |
| 1 | 平台不支持、架构不支持 |
| 2 | 多余参数或未知参数 |
| 5 | 网络/API、资产缺失、校验、解压、替换失败 |

## 结构

- `internal/selfupdate`：版本比较、资产名、checksums 解析、zip 提取、原子替换。
- `internal/cli/selfupdate.go`：命令注册与流程编排，测试注入点（API 地址、平台、exe 路径、Version）。
- `internal/cli/root.go`：注册命令与帮助示例。
- `README.md`：功能列表、命令树、使用说明与退出码说明。
- 测试：`internal/selfupdate/selfupdate_test.go`、`internal/cli/selfupdate_test.go`，使用本机 HTTP 测试服务器与临时 exe，不访问真实网络或文件。
