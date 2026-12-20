# 测试报告：spcli source 上游 bucket 切换

**结论**：不通过。依据：必测项 SRC-14（`--json` 与 `--all` 组合）静默不落盘，已确认缺陷 BUG-01；另有低影响退出码不一致 BUG-02。其余 14 项验收点通过，`go vet` 与 33 个单测全部通过。

## 范围与环境

- 类型：需求级功能测试（首次提测）；原报告：无
- 需求与验收依据：`README.md`「切换上游 bucket（source）」、`internal/cli/source.go`、`internal/scoop/installinfo.go`、提交 `c534071`
- 基线：`74d1808`；待测版本：`c534071`；本地差异：无源码差异，测试用 `bin/spcli.exe` 由 `c534071` 本地构建（`Version=0.1.0`）
- 环境别名：本机 Windows 11 + 隔离 Scoop root（`D:\Projects\spcli\.tmptest\root`）+ 假 `scoop.exe`（记录调用参数、可模拟失败）；应用版本 `spcli 0.1.0`
- 执行人：Claude Code；起止时间：2026-12-20 12:57 ～ 12:58
- 必测范围：列表、查看、单应用切换、URL 来源切换、legacy `install.json`、dry-run、`--all`、`--update`、`--json`、别名与参数校验；排除：真实网络 `scoop update` 重装（用假 scoop 验证调用与退出码透传）
- 数据准备：临时 root 含 buckets `aascer`/`main`/`extras`（extras 为旧式根目录清单布局），apps：`nu`（aascer，junction）、`foo`（main + url + hold + custom，junction）、`urlonly`（仅 url）、`legacy`（仅 `install.json`）、`only-main`（仅 main 有清单）、`nomd`（无元数据）、`badjson`（损坏 JSON）、`spcli`（aascer）。测试后已恢复：临时目录整体删除。

## 执行证据

| 层次 | 命令或人工步骤 | 收集 / 实跑 / 跳过 | 结果及脱敏证据 |
| --- | --- | --- | --- |
| 静态检查 | `go vet ./...` | 实跑 | 无输出，退出码 0 |
| 单测（回归） | `go test -count=1 -v ./...` | 实跑 | 33 个用例通过，5 个含测试包 ok（clean/config/github/manifest/scoop） |
| CLI 集成 | `./bin/spcli.exe --config .tmptest/config.toml <args>` 隔离环境 | 实跑 | 见下表，输出已核对文件落盘结果 |
| 真实环境冒烟 | 真实 root 下 `source nu main` → `source --all aascer -y` | 实跑 | `nu` 元数据 `aascer→main→aascer`，字段保留；无残留修改 |

| 验收编号 | 优先级 / 必测 | 角色与前置 | 动作与预期 | 实际结果及证据 | 状态 | 缺陷编号 |
| --- | --- | --- | --- | --- | --- | --- |
| SRC-01 | P0 / 必测 | 已安装多来源应用 | `spcli source` 列出全部应用；bucket/url 正确，缺失与损坏元数据不崩溃并显示 `-` | 表格列出 8 个应用；`nomd`、`badjson` 显示 `-`，`badjson` 输出告警，退出码 0 | 通过 | |
| SRC-02 | P1 / 必测 | 同上 | `spcli source --json` 输出合法 JSON 数组，含 bucket/url/arch/hold/missing | JSON 8 项，字段正确；`nomd` 含 `missing:true`（损坏 JSON 项未标 missing，不影响解析） | 通过 | |
| SRC-03 | P1 / 必测 | 应用 `nu` | `spcli source nu` 显示来源、架构、元数据路径、候选 bucket 并标记当前 | 显示 `Source: aascer`、`D:\...\apps\nu\1.0.0\scoop-install.json`、`aascer (当前), main`；`source legacy --json` 正确读取 `install.json` | 通过 | |
| SRC-04 | P1 / 必测 | 未安装/缺元数据/损坏元数据 | `spcli source <app>` 报错且退出码 5 | `nosuchapp`→未安装；`nomd`→缺少安装元数据；`badjson`→解析失败；均退出码 5 | 通过 | |
| SRC-05 | P1 / 必测 | 目标 bucket 不存在或无清单 | `spcli source nu nope` / `source nu extras` 退出码 2 | 分别报 bucket 不存在（列出已安装 bucket）与没有清单，均退出码 2 | 通过 | |
| SRC-06 | P0 / 必测 | `foo`：main + url + hold + custom，current 为 junction | `spcli source foo aascer` 后 bucket=aascer、url 删除、hold/custom/arch 保留，写入版本目录且 junction 保持 | 文件为 `{"architecture":"64bit","bucket":"aascer","custom":"keep","hold":true}`；`apps\foo\1.0.0\scoop-install.json` 更新，`current` 仍指向 `1.0.0` | 通过 | |
| SRC-07 | P1 / 必测 | `foo` 已为 aascer | 再次 `spcli source foo aascer` 提示无需切换、不改文件 | 输出 `已经来自 aascer，无需切换`，退出码 0 | 通过 | |
| SRC-08 | P1 / 必测 | `urlonly` 仅有 url | `spcli source urlonly aascer` 写入 bucket 并删除 url | 文件为 `{"architecture":"64bit","bucket":"aascer"}` | 通过 | |
| SRC-09 | P1 / 必测 | `legacy` 仅有 `install.json` | `spcli source legacy aascer` 写回 `install.json`，不新建 scoop-install.json | 目录仍只有 `install.json`，内容 bucket=aascer、architecture=32bit | 通过 | |
| SRC-10 | P1 / 必测 | `nu` 为 aascer | `source nu main --dry-run` 只预览 | 输出 `预览: nu aascer -> main`，文件保持 `{"bucket":"aascer","architecture":"64bit"}` | 通过 | |
| SRC-11 | P1 / 必测 | 假 scoop 记录参数 | `source nu main --update` 调用 `scoop update nu`；失败时透传退出码 | 日志记录 `update nu`；`FAKE_SCOOP_FAIL=1` 时输出 fake 失败并退出码 7（元数据已完成切换） | 通过 | |
| SRC-12 | P1 / 必测 | `--all` 参数 | `--all` 无参数或多参数退出码 2；无效 bucket 退出码 2 | 三种情况均报错退出码 2 | 通过 | |
| SRC-13 | P0 / 必测 | 多个待切换应用 | `--all aascer --dry-run` 预览；输入 `n` 取消；`-y` 应用；重复执行幂等；跳过缺元数据/无清单应用 | 预览列出 foo/legacy/urlonly 并跳过 badjson/nomd/only-main；dry-run 与取消后文件未变；`-y` 三项落盘（url 删除、字段保留）；重复执行提示无需要切换 | 通过 | |
| SRC-14 | P1 / 必测 | 重置 fixture 后 | `spcli --json source --all aascer -y` 应实际切换并输出结果 | 输出 plans JSON、退出码 0，但 foo/legacy 文件均未修改（仍为 main）——静默空操作 | 失败 | BUG-01 |
| SRC-15 | P2 / 抽样 | `nu` | 别名 `spcli upstream nu` 与 `source` 行为一致 | 输出与 `source nu` 一致，退出码 0 | 通过 | |
| SRC-16 | P2 / 抽样 | 多余参数 | 按 README 退出码表，用法/参数错误应为 2 | `spcli source a b c` 输出 `accepts at most 2 arg(s), received 3`，退出码 1 | 失败 | BUG-02 |

按验收编号合计：总计 16 = 通过 14 + 失败 2 + 阻塞 0 + 未执行 0。

## 缺陷与复测

| 编号 / 类型 / 严重度 | 最小复现及首次失败证据 | 影响 | 修复版本 | 回归范围、结果与证据 |
| --- | --- | --- | --- | --- |
| BUG-01 / 业务缺陷（CLI 参数组合） / P1 | 隔离环境执行 `spcli --json source --all aascer -y`：退出码 0，打印 plans，但 `apps/foo/1.0.0/scoop-install.json` 仍为 `{"bucket":"main",...}`。代码位置：`internal/cli/source.go` `runSourceAll` 在 `if st.jsonOut` 分支提前 return，未执行确认与写入 | 用户以为已批量切换，实际元数据未变；后续 `scoop update` 仍走旧上游 | 未修复（待确认） | 待修复后复测 SRC-14 及 SRC-13（非 JSON 路径） |
| BUG-02 / 退出码约定不一致 / P2 | 隔离环境执行 `spcli source a b c`：输出 cobra 参数错误，退出码 1，而 README 退出码表规定用法/参数错误为 2 | 脚本依赖退出码区分用法错误时可能误判 | 未修复（待确认） | 待修复后复测 SRC-16；其余命令可能存在同类行为，需统一评估 |

## 遗留事项

- 未执行真实 `scoop update` 重装验证（会触发网络下载与覆盖已装软件）；仅验证元数据契约与 Scoop 源码行为一致，并验证 `--update` 调用与退出码透传。
- `--update` 失败时上游元数据已切换（先写文件后更新），用户重试 `scoop update <app>` 即可，属于已知残留风险。
- 本机通过 Scoop 安装的 `spcli` 仍为 v0.1.0，不含 `source` 命令；本次测试使用本地构建的 `bin/spcli.exe`。
- 未覆盖只读文件/权限不足、并发执行、真实 junction 权限差异等异常场景。
- BUG-01 修复建议：`runSourceAll` 中仅将 JSON 输出作为最终展示，不要提前 return；或 `--json` 与变更类 `--all` 组合时先执行变更再输出结果（保持与单应用 `--json` 一致）。
