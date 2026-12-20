# 测试报告：spcli source 上游 bucket 切换（缺陷修复复测）

**结论**：定向复测通过。原缺陷 BUG-01、BUG-02 已修复并通过回归；复测中新发现 BUG-03（`--json` 与 `--update` 同用会污染 JSON 输出，P2 待确认）。

## 范围与环境

- 类型：定向复测；原报告：`docs/testing/reports/2026-12-20-125813-source-upstream-switch.md`
- 需求与验收依据：原报告 SRC-01～SRC-16 及原缺陷 BUG-01、BUG-02；README 退出码约定
- 基线：`c534071`；待测版本：`c534071` + 本地未提交修复（`internal/cli/source.go`、`internal/cli/root.go`、`internal/cli/root_test.go`），本地构建 `bin/spcli.exe`
- 环境别名：本机 Windows 11 + 隔离 Scoop root（`D:\Projects\spcli\.tmptest\root`）+ 假 `scoop.exe`；应用版本 `spcli 0.1.0`
- 执行人：Claude Code；起止时间：2026-12-20 13:03 ～ 13:04
- 必测范围：BUG-01 修复（`--json source --all <bucket>` 的 dry-run / 取消 / 执行 / 幂等）、BUG-02 修复（参数与 flag 错误退出码）、相邻回归（单应用切换、`--all` 非 JSON、`--update`、字段保留、legacy 文件、缺元数据错误）及全量单测；排除：真实网络 `scoop update` 重装
- 数据准备：与首轮相同的隔离 fixture（重新创建）；测试后已删除 `.tmptest`

## 执行证据

| 层次 | 命令或人工步骤 | 收集 / 实跑 / 跳过 | 结果及脱敏证据 |
| --- | --- | --- | --- |
| 静态检查 | `go vet ./...` | 实跑 | 无输出，退出码 0 |
| 单测（含新增） | `go test -count=1 -v ./...` | 实跑 | 35 个用例通过，6 个含测试包 ok（新增 `internal/cli/root_test.go` 2 例） |
| CLI 集成（缺陷复测） | 隔离环境运行 `spcli --json source --all aascer ...` | 实跑 | 见下表 |
| CLI 集成（回归） | 单应用切换、非 JSON `--all` 取消/执行、`--update`、其他命令参数校验 | 实跑 | 见下表 |

| 验收编号 | 优先级 / 必测 | 角色与前置 | 动作与预期 | 实际结果及证据 | 状态 | 缺陷编号 |
| --- | --- | --- | --- | --- | --- | --- |
| SRC-14a | P1 / 必测（原失败项） | 隔离 fixture，foo/legacy/urlonly 待切换 | `--json source --all aascer --dry-run` 输出含 `dry_run:true` 与 plans 的 JSON，且不修改文件 | 输出 JSON（3 个 plans、3 个 skipped）；foo 文件保持 `{"bucket":"main","architecture":"64bit","url":"https://example.com/foo.json","hold":true,"custom":"keep"}` | 通过 | BUG-01 |
| SRC-14b | P1 / 必测（原失败项） | 同上，输入 `n` | `--json source --all aascer` 取消：输出 `cancelled:true` JSON，文件不变 | 输出含 `"cancelled": true` 与 plans；foo 保持 main 未修改，退出码 0 | 通过 | BUG-01 |
| SRC-14c | P1 / 必测（原失败项） | 同上 | `--json source --all aascer -y` 实际落盘并输出 `applied` | JSON `"applied":["foo","legacy","urlonly"]`；foo 变为 `{"architecture":"64bit","bucket":"aascer","custom":"keep","hold":true}`（url 删除、字段保留）；legacy 写回 `install.json`；urlonly 变为 bucket=aascer | 通过 | BUG-01 |
| SRC-14d | P1 / 必测（原失败项） | 已全部切换 | 再次 `--json source --all aascer -y`：`applied` 为空 | 输出 `"applied": []`、skipped 3 项，退出码 0 | 通过 | BUG-01 |
| SRC-16a | P2 / 必测（原失败项） | 无 | `spcli source a b c` 应退出码 2 | 输出 `错误: accepts at most 2 arg(s), received 3`，退出码 2 | 通过 | BUG-02 |
| SRC-16b | P2 / 必测（原失败项） | 无 | 未知 flag / 未知子命令应退出码 2 | `spcli --bogus`→`unknown flag: --bogus` 退出码 2；`spcli nosuchcmd`→`unknown command "nosuchcmd"` 退出码 2 | 通过 | BUG-02 |
| REG-01 | P1 / 必测 | 隔离 fixture | 非 JSON `--all` 取消（输入 n）不落盘；`-y` 后正确落盘并打印 ✓ | 取消后 foo 保持 main；`-y` 后 foo/legacy/urlonly 均变为 aascer 且字段保留 | 通过 | |
| REG-02 | P1 / 必测 | 隔离 fixture | 单应用 `source nu main` / `source nu aascer`、`source foo aascer`、legacy `source legacy aascer`、缺失/无清单错误 | nu 双向切换成功；foo bucket=aascer 且 url 删除、hold/custom 保留；legacy 写回 `install.json`；`source nu nope` 退出码 2；`source nomd` 退出码 5 | 通过 | |
| REG-03 | P1 / 必测 | 假 scoop 记录参数 | `--json source --all aascer -y --update` 应调用 `scoop update foo legacy urlonly` | 假 scoop 日志记录 `update foo legacy urlonly`，退出码 0；但 fake scoop 的 stdout 输出混入 JSON 之后（见 BUG-03） | 通过（发现 BUG-03） | BUG-03 |
| REG-04 | P2 / 抽样 | 全局参数包装影响面 | `spcli install`、`spcli search` 缺参退出码 2；`source nu --dry-run` 正常 | 分别输出 requires at least 1 arg / accepts 1 arg，退出码 2；`source nu --dry-run` 正常显示应用信息 | 通过 | |

按验收编号合计：总计 10 = 通过 10 + 失败 0 + 阻塞 0 + 未执行 0。

## 缺陷与复测

| 编号 / 类型 / 严重度 | 最小复现及首次失败证据 | 影响 | 修复版本 | 回归范围、结果与证据 |
| --- | --- | --- | --- | --- |
| BUG-01 / 业务缺陷（CLI 参数组合） / P1 | 首轮：`spcli --json source --all aascer -y` 退出码 0 但未改文件。修复：`runSourceAll` 去掉提前 return，抽出 `applySourceAll` 在 JSON 模式下同样执行确认与写入，输出 `applied`/`failed`/`plans`/`skipped`，dry-run 与取消分别输出 `dry_run`/`cancelled` | 修复后 `--json` 批量切换真实落盘且 stdout 只输出 JSON（无 `--update` 时） | 本地未提交修复（基于 `c534071`） | SRC-14a/b/c/d 全部通过；REG-01/02/03 通过 |
| BUG-02 / 退出码约定不一致 / P2 | 首轮：`spcli source a b c` 退出码 1。修复：新增 `wrapUsageErrors` 统一包装所有子命令的 `Args` 与 `FlagErrorFunc` 返回 exit 2；`Execute` 对 `unknown command` 返回 2 | 用法 / 参数 / flag 错误统一退出码 2 | 本地未提交修复（基于 `c534071`） | SRC-16a/b 通过（exit 2）；REG-04 通过 |
| BUG-03 / 输出流污染 / P2（新发现，待确认） | `spcli --json source --all aascer -y --update`：JSON 结束后假 scoop 的 `fake scoop update: foo legacy urlonly` 输出到 stdout；真实 scoop 同样会向 stdout 打印进度 | 依赖 stdout 解析 JSON 的调用方在 `--json` + `--update` 组合下解析失败 | 未修复 | 待修复后复测 REG-03，并检查单应用 `--json source <app> <bucket> --update` 同样场景 |

## 遗留事项

- BUG-03 建议修复方式：`st.jsonOut` 为真时把 `scoop update` 的 stdout/stderr 重定向到 stderr，保证 stdout 只有 JSON。
- 未执行真实 `scoop update` 下载重装（避免污染真实环境）；元数据契约仍以 Scoop 源码中 `install.url` 优先于 `bucket` 的行为为据。
- `--json source --all` 无待切换项时 `plans` 为 `null` 而不是 `[]`，属输出形态小瑕疵，未列为缺陷。
- 修复尚未提交；提交并发布新版本后，本机 Scoop 安装的 `spcli` 才能用上该命令及修复。
- 测试临时目录 `.tmptest` 已清理。
