# 测试报告：spcli source 上游 bucket 切换（BUG-03 修复复测）

**结论**：定向复测通过。BUG-03 已修复：`--json` 模式下 `scoop update` 的输出改走 stderr，stdout 保持单一合法 JSON；相关 JSON 场景与退出码回归均通过。

## 范围与环境

- 类型：定向复测；原报告：
  - `docs/testing/reports/2026-12-20-125813-source-upstream-switch.md`
  - `docs/testing/reports/2026-12-20-130407-source-upstream-switch-retest.md`
- 需求与验收依据：BUG-03 复现步骤（`--json` + `--update` 输出流污染）及原报告 SRC-14、SRC-16、REG-03
- 基线：`c534071`；待测版本：`c534071` + 本地未提交修复（`internal/cli/source.go` 新增 `runScoopUpdate`，JSON 模式下把 scoop 的 stdout/stderr 重定向到 stderr）
- 环境别名：本机 Windows 11 + 隔离 Scoop root（`D:\Projects\spcli\.tmptest\root`）+ 假 `scoop.exe`（输出可识别文本、可模拟失败）；应用版本 `spcli 0.1.0`
- 执行人：Claude Code；起止时间：2026-12-20 13:11 ～ 13:12
- 必测范围：BUG-03 的批量与单应用 JSON 场景、`--update` 失败退出码、非 JSON `--update` 正常输出、`--json --all` 落盘回归、参数退出码回归、全量单测；排除：真实网络 `scoop update` 重装
- 数据准备：与首轮相同的隔离 fixture（重新创建）；测试后已删除 `.tmptest`

## 执行证据

| 层次 | 命令或人工步骤 | 收集 / 实跑 / 跳过 | 结果及脱敏证据 |
| --- | --- | --- | --- |
| 静态检查 | `go vet ./...` | 实跑 | 无输出，退出码 0 |
| 单测（回归） | `go test -count=1 ./...` | 实跑 | 35 个用例通过，6 个含测试包 ok |
| CLI 集成（缺陷复测） | 隔离环境，stdout/stderr 分别重定向后运行 `--json ... --update` | 实跑 | 见下表 |
| CLI 集成（回归） | `--json --all` 落盘、参数/flag/未知子命令退出码 | 实跑 | 见下表 |

| 验收编号 | 优先级 / 必测 | 角色与前置 | 动作与预期 | 实际结果及证据 | 状态 | 缺陷编号 |
| --- | --- | --- | --- | --- | --- | --- |
| BUG03-01 | P1 / 必测 | fixture，foo/legacy/urlonly 待切换；假 scoop 会向 stdout 打印 | `--json source --all aascer -y --update`：stdout 只有合法 JSON，scoop 输出在 stderr，退出码 0 | stdout 经 Python `json.load` 解析成功，`applied=["foo","legacy","urlonly"]`、`failed=[]`；stdout 中 `fake scoop` 出现次数 0；stderr 为 `fake scoop update: foo legacy urlonly`；scoop 日志记录 `update foo legacy urlonly` | 通过 | BUG-03 |
| BUG03-02 | P1 / 必测 | fixture，nu 待切换 | `--json source nu main --update`：stdout 为合法单应用 JSON，scoop 输出在 stderr | stdout 解析成功，`nu aascer main true`；stdout 无 `fake scoop`；stderr 为 `fake scoop update: nu` | 通过 | BUG-03 |
| BUG03-03 | P1 / 必测 | 非 JSON 模式 | `source nu aascer --update` 仍正常透传 scoop 输出到终端 | 终端显示切换提示与 `fake scoop update: nu`，退出码 0 | 通过 | |
| BUG03-04 | P1 / 必测 | 假 scoop 模拟失败 | `--json source nu main --update` 失败时退出码 7，stdout 仍为合法 JSON | 退出码 7；stdout `json.load` 成功；stderr 含 `fake scoop update: nu` 与 `错误: scoop update nu 失败` | 通过 | BUG-03 |
| REG-01 | P1 / 必测 | 重新初始化 fixture | `--json source --all aascer -y`（不带 `--update`）仍实际落盘 | stdout 解析成功，`applied=["foo","legacy","urlonly"]`；foo 为 `{"architecture":"64bit","bucket":"aascer","custom":"keep","hold":true}` | 通过 | |
| REG-02 | P2 / 必测 | 无 | 参数 / flag / 未知子命令退出码 2 | `source a b c`、`--bogus`、`nosuchcmd` 均退出码 2 | 通过 | |

按验收编号合计：总计 6 = 通过 6 + 失败 0 + 阻塞 0 + 未执行 0。

## 缺陷与复测

| 编号 / 类型 / 严重度 | 最小复现及首次失败证据 | 影响 | 修复版本 | 回归范围、结果与证据 |
| --- | --- | --- | --- | --- |
| BUG-03 / 输出流污染 / P2 | 首轮复测：`spcli --json source --all aascer -y --update` 在 JSON 后向 stdout 打印 `fake scoop update: ...`。修复：新增 `runScoopUpdate`，`st.jsonOut` 为真时临时把 `runner.Stdout/Stderr` 指向 `os.Stderr`，调用后恢复；单应用与批量 `--update` 共用该函数 | 修复后 stdout 始终只有 JSON，scoop 进度/错误输出走 stderr | 本地未提交修复（基于 `c534071`） | BUG03-01～04 全部通过；REG-01/02 通过；35 个单测通过 |

## 遗留事项

- 未执行真实 `scoop update` 下载重装（避免污染真实环境）；修复只改变输出流向，不改变调用参数与退出码语义。
- 修复尚未提交；提交并发布新版本后，本机 Scoop 安装的 `spcli` 才能用上该命令及修复。
- 测试临时目录 `.tmptest` 已清理。
