# 本地查询性能复审与修正方案

> 交给 Claude Code 执行。目标是操作简单、查询快。用户只需运行一次 `scoop-sp status`，确认 Scoop 或 bucket 过期后默认自动更新，再显示最新的软件状态。保留这个流程，不增加开关、确认提示或手动步骤。按任务 1 至 5 逐项先写回归测试、再修改、再验证。不要提交、推送或改版本号。

## 执行记录 · 2026-12-22

已保留默认自动更新。Claude Code 实现了过期判断和查询缓存，我在联调时改用替身进程写回清单，补充了 Git、搜索和跨平台验证。下方原审查记录中的行号与耗时对应修改前的工作区。

Windows 上独立构建三个版本，使用同一临时目录，每个场景预热一次，交替测量九次，比较 JSON 结果并取中位数。单位为毫秒。以下三列在同一轮测得。

| 查询场景 | v0.1.8 | 本次修改前 | 本次修改后 |
| --- | ---: | ---: | ---: |
| `list`，80 个应用 | 46.64 | 37.48 | 36.76 |
| `status --local`，直接命中 | 51.75 | 41.23 | 39.33 |
| `list`，另有 300 份弃用清单 | 69.89 | 53.68 | 37.59 |
| `status --local`，另有 300 份弃用清单 | 78.83 | 57.65 | 44.62 |
| `status --local`，嵌套及弃用清单 | 211.97 | 61.44 | 48.39 |
| `bucket list`，4 个本地 Git 仓库 | 273.41 | 35.37 | 35.60 |
| `search tool0000`，名称命中 | 35.34 | 35.27 | 35.05 |
| `search uniquephrase`，单条描述命中 | 47.71 | 46.43 | 45.20 |
| `search utility`，描述命中超过 50 条 | 46.73 | 48.14 | 39.05 |
| `search absentkeyword`，无匹配 | 45.26 | 45.79 | 44.73 |

默认文本模式另用 Git 和 Scoop 替身，在一个 Scoop 仓库和两个 bucket 上交替测试 17 轮。无更新、三处同时落后、更新后再查，调用 `scoop update` 的次数依次为 0、1、0。总耗时中位数从 53.16、78.98、51.26 ms 变为 52.23、79.22、52.23 ms，基本持平。新版过期场景从启动到最后一次 Git 替身记录约 61.22 ms，更新替身写入约 12.95 ms，随后计算与输出约 4.78 ms。各阶段分别取中位数。未测真实网络和官方更新速度。

- 已验证普通 bucket 不会独自触发更新，更新失败不重试。替身进程确认收到指定的 Scoop 根目录，首次输出使用更新后的版本。只有应用过期时不会自动升级软件。
- 已验证缓存与逐项查找对长 s 等价匹配、读取错误和重复名称的处理一致。同一 bucket 的弃用目录每次查询只遍历一次。对照复现中的 Git include 覆盖及嵌套长 s 清单结果均已恢复。
- 20 万条记录的合成 Git 索引单次查找分配从约 5.6 MB 降至 1.7 KB。普通提交保留直接读取，复杂配置、worktree 和 delta 回退给 Git。搜索改为先判断转义、仅排除确定不匹配的 ASCII 文件，按批读取并在已有 50 条有效结果时停止。
- Windows 全套测试 227 项通过、2 项官方 Scoop 对照跳过。关键回归重复 5 次通过。Windows 与 Linux amd64 均通过构建和 vet，Linux 测试二进制由 Windows 交叉编译，在 WSL Ubuntu 24.04 运行通过。当前环境缺少 gcc，未完成竞态检测。未提交、推送或修改版本号。

## 原审核结论

审查基线为 `7a923e8`（v0.1.8），对照 2026-12-22 的未提交工作区，包括未跟踪的 `internal/scoop/gitobj.go` 和 `gitobj_test.go`。用户已明确要求保留默认自动更新，该要求优先于基线 README 和[原查询计划](2026-12-20-scoop-local-queries.md)中的旧行为。下文行号均指复审时的工作区。

**保留默认自动更新和已有的加速。** 优先修正过期判断，避免无更新时启动 Scoop。保留有界并发、按原下标写结果和单次查询索引，修复 Git 来源错误与嵌套清单误报移除。搜索预筛收益尚不明确。

### Windows 实测

Go 1.27.5，windows/amd64，分别用 `go build ./cmd/scoop-sp` 对应源码生成两份独立程序。Python 直接启动进程并解析 JSON，各预热 1 次，交替运行各 9 次取中位数，计入进程启动和输出捕获。下表中两版各轮 JSON 均一致，针对错误场景另作对照。单位为毫秒，越低越好。

| 同一临时目录里的查询，均加 `--json` | v0.1.8 | 工作区 |
| --- | ---: | ---: |
| `list`，80 个应用 | 58.85 | 49.38 |
| `status --local`，80 个直接命中 | 71.32 | 56.23 |
| `list`，另有 300 份弃用清单 | 99.99 | 77.55 |
| `status --local`，另有 300 份弃用清单 | 106.23 | 71.86 |
| `status --local`，把 80 份清单移到嵌套目录，保留弃用清单 | 257.99 | 83.21 |
| `bucket list`，4 个本地 Git 仓库，HEAD 为松散对象 | 372.72 | 52.81 |
| `search tool0000`，名称命中 | 56.96 | 55.81 |
| `search uniquephrase`，仅描述命中 | 67.66 | 67.15 |
| `search absentkeyword`，无结果 | 69.19 | 66.27 |

复现时在临时根目录创建 `buckets/main/bucket/tool0000.json` 至 `tool0999.json`，版本 2，描述为 `basic utility` 后接 200 个 A，仅第一份将前缀替换为 `uniquephrase`。前 80 个应用的 `apps/<name>/current/scoop-manifest.json` 写版本 1，`apps/<name>/1/scoop-install.json` 写来源 main。先测直接命中和搜索，再加 `buckets/main/deprecated/old{0..299}.json`，最后将前 80 份活动清单移入 `bucket/nested/`。扩展至 4 个 bucket 时各提交一份 sample.json，仅在临时仓库本地操作。

单独将这 4 个小仓库打包后，工作区中位数为 88.63 ms，临时副本仅让 packed 对象回退到 Git 时为 183.25 ms。保留常见 packed commit 的快速读取有价值。这组样本没有证明需要手写完整 delta 解析。各组不可跨场景相减归因，也不能代替冷启动、真实安装或官方 PowerShell 对比。

## 执行边界

- 先检查 `git status --short`、`git diff HEAD` 和未跟踪文件。保留已有工作，在临时目录保存当前源码快照作第二基线。可用 `git archive 7a923e8` 导出发布版，勿重置工作区、覆盖用户文件或清理未跟踪文件。
- 仅改相关 Go 代码、测试、CLI 帮助和 README。测试隔离 `SCOOP`、`SCOOP_GLOBAL`、`SCOOP_SP_CONFIG`、XDG 配置及代理，使用临时目录、替身进程和本机测试服务器。禁止真实 fetch、更新、安装及修改用户配置、profile、shim 或缓存。不要改 `.winc_tree.txt`。
- 在重新运行 Git 仓库测试前，清除子进程继承的 Git 仓库、索引、对象目录及配置覆盖环境变量，隔离系统和全局配置，禁用签名和用户 hooks。只在临时仓库创建提交。重点检查 `internal/scoop/gitobj_test.go:42–68`。

## 任务 1 · 保留一条命令自动更新，减少无效调用

**已复现的误判。** `internal/cli/status.go:400–402` 把对 `.git` 的任何 stat 错误都标为过期。临时测试中 Scoop 与 origin 相同，仅增加一个无 `.git` 的普通 bucket，就触发了一次 `scoop update`。这个目录下次仍缺少 `.git`，再次查询还会付出同样的启动成本。修正 `inspectRepo` 的判断，保留第 77–84 行的自动更新流程。

| 场景 | 每次命令调用 `scoop update` 的次数 | 用户看到的结果 |
| --- | ---: | --- |
| 默认文本模式，检查成功，Scoop 或一个及以上 bucket 落后 | 1 | 自动刷新 Scoop 和 bucket，用更新后的清单计算软件状态 |
| 仓库均为最新，或仅已安装的软件有新版本 | 0 | 直接显示软件状态，列出可更新的软件 |
| 普通非 Git bucket | 自身不触发 | 跳过该目录的 Git 比较，仍读取本地清单，其他仓库照常检查和更新 |
| 远程检查失败或不完整 | 0，沿用现有策略 | 保留已确认的过期信息，提示未能检查的项目，继续显示可用的本地结果 |
| 自动更新失败 | 1，不重试 | 提示失败，保留过期提示，按现有清单展示结果 |
| 原生 `--json`、`--local` 或 `--offline` | 0 | 保持各自的检查范围和输出格式 |

- [ ] 保留 `internal/cli/status_test.go` 中两个 `TestStatusAutoUpdate*` 用例，使用 `installFakeTools` 和 `stubStatusGit` 补齐上表。模拟 Scoop 和多个 bucket 同时落后，替身更新时改变测试清单版本，断言只调用一次 `scoop update`，首次输出就反映新版本。随后模拟引用已同步，第二次查询应零调用。不得自动升级已安装的软件。
- [ ] 区分存在的普通目录、Scoop 目录缺失和权限失败。后两者应给出诊断。显式配置的 root 与环境不同时，验证更新子进程使用本次查询的安装目录，避免更新另一套 Scoop。不修改用户全局环境。
- [ ] 保留并行远程检查和引用相等时跳过 `git log` 的快速路径。需要比较时只查是否存在至少一个新提交，例如 `git log -1 --format=%H HEAD..origin/<branch>`，仅以有效的提交结果判断落后。避免把 stderr 警告当作提交。不要为了确认更新再发起一轮远程检查。每次命令只在更新决策完成后计算一次软件状态。
- [ ] 同步 README 第 14、235、239 行和 CLI 帮助。说明原生查询由 Go 完成，仅在默认文本模式确认过期且检查成功后自动调用 `scoop update`。`--json` 仍可 fetch 并报告过期标志，`--local` 跳过 Git，`--offline` 还跳过 HTTP 和 UNC。`--official` 维持原有转发。

## 任务 2 · 修复索引匹配并接通缓存

**已复现。** `internal/scoop/status.go:499–551` 的旧路径使用 `strings.EqualFold`，新索引用 `strings.ToLower`。安装 `test-s` 版本 1，仅创建嵌套 `test-ſ.json`（长 s，U+017F）版本 2。基线返回 `outdated=true`，当前返回 `removed=true`。另在 `apps.go:246`，调用的包装器经 `status.go:392–399` 固定传入 nil。在 81 个同源应用上用原子计数器包裹 `localWalkDir`，现有 `ListApps` 遍历弃用目录 81 次，临时副本只改为传缓存后为 1 次。

- [ ] 先对缓存与非缓存路径做表驱动对照。覆盖长 s、普通大小写、同名嵌套项、现代和旧布局、根链接、匹配前后发生遍历错误。直接路径优先、第一次有效匹配、错误先于匹配时返回错误，均须保持。核对 `status`、`list --outdated` 与 `info`。
- [ ] 活动清单索引和弃用集合统一使用与 `EqualFold` 等价的键。可按 rune 取 `unicode.SimpleFold` 循环中的最小值，普通 ASCII 字母也必须映射到同一代表值。不要直接改搜索的子串语义。
- [ ] 在 `readInstalledApp` 传入当前查询的 cache 给 `hasDeprecatedManifestCached`，保留 `Info` 的 nil 单次查找。验证同 bucket 每次查询最多遍历一次，第二次查询可见文件变化，URL 来源仍只用 main 检查弃用。无弃用目录时也缓存缺失结果。
- [ ] 检查 `apps.go:153–203`。当前同一互斥锁覆盖目录遍历，依赖检查又可并发重复计算。按键在锁内取得或注册条目，锁外用每键一次初始化共享结果和错误。用通道控制两个不同 bucket 的读取，证明慢目录不会阻塞另一目录，同键并发只构建一次。避免用固定延时判断正确性。

## 任务 3 · 对不确定的 Git 结果回退

**已复现。** `internal/scoop/buckets.go:298–333` 读取本地 origin 后忽略后续 include。在 `.git/config` 先写默认 URL，再用 `[include]` 引入覆盖 URL 的文件。基线与本机 Git 返回覆盖值，工作区仍显示默认值。当前注释承诺的回退没有发生。

- [ ] 对照临时仓库的 `git config remote.origin.url` 和 `git log --format=%aI -n 1`。加入 include、includeIf、续行、非常规转义、重复配置、worktree、作者与提交者时间不同的用例。只对明确支持的简单配置走快速路径，不能判定时只回退受影响的字段。失败置对应 unknown，无网络操作，不用目录时间代替作者时间。
- [ ] `gitobj.go:100–115` 仅在松散引用确实不存在时读取 packed-refs。用替身模拟最新引用不可读而旧 packed 引用仍存在，断言不会返回旧时间。补充时间带偏移检查。
- [ ] 收窄 `gitobj.go:206–455` 的对象读取范围。建议仅直接读取松散及非 delta 的普通 commit，对 delta、未知格式、超限和不完整读取直接回退到本地 Git。现有 REF_DELTA 路径重新调用 `readGitObject` 会重置深度，且结果长度在追加后才核验。无需为一个作者时间维护通用对象还原逻辑。
- [ ] `findPackOffset` 当前整份读取每个 idx，多仓库并发时内存随索引总量增长。先测大索引和多个 pack 的分配量，再采用受限的按偏移读取或超限回退。限制压缩输入和解压输出。用确定的普通 packed commit、需回退的对象和不可用 Git 分别验证，不依赖 repack 恰好选择哪种编码。

## 任务 4 · 简化并发与验证搜索收益

- [ ] 复用 `apps.go:97` 的 `runParallel` 调度 `buckets.go:51–70` 和 `scoop.go:485–525`，保留按下标写入、稳定排序和按名称返回首个错误。暂不提高 8 个 worker 的上限。测试空集合、单项、多个失败和乱序完成。
- [ ] 现有 `BenchmarkSearchNameMatch` 不进入描述预筛。补描述命中、无匹配、中文、JSON 转义、反斜杠密集和超过 50 条的 benchmark 与结果对照。当前 `containsFold` 位于反斜杠判断之前，必需解码的文件也支付扫描成本。分别比较无预筛、先检查反斜杠和现有顺序。
- [ ] 只有在多轮结果稳定、分配与耗时支持时保留复杂预筛，否则简化。保持名称优先、损坏文件跳过、描述上限 50 和原顺序。不要从本次不到 3 ms 的差值直接得出稳定提速结论。

## 任务 5 · 验收与交付

每步运行相关包的测试。最后仅格式化本次改动的 Go 文件，在 Windows 和可用的 Linux 环境中执行以下检查。

```powershell
go test -count=1 ./internal/scoop ./internal/cli
go test -count=1 ./...
go vet ./...
go build ./...
go test -race -count=1 ./internal/scoop ./internal/cli
go test ./internal/scoop -run '^$' -bench 'Benchmark(ListApps|ListStatuses|ListBuckets|Search)' -benchmem -count=5
git diff --check
git status --short
```

- [ ] 单独验证默认文本模式。上面的 `--json` 实测未覆盖自动更新。用替身分别测无更新、多个仓库同时过期、更新后再次查询，记录远程检查、更新、本地计算的耗时和调用次数。以修改前工作区为对照，Scoop 更新调用次数依次应为 0、1、0。替身耗时只衡量程序自身开销，不代表实际网络或官方更新耗时。
- [ ] 补齐对应 benchmark，目录生成放在计时区外。对照发布版、修改前工作区和修正后版本，在同一 fixture 上先核对输出，再比较中位数、分配、遍历次数和 Git 子进程次数。单列有意修正的差异，耗时不作固定 CI 门槛。
- [ ] 交付改动清单、修正前会失败的回归用例、实测对照表、保留或删除各项优化的依据、未测项及原因。核对两个未跟踪 Go 文件也在交付范围内。

本次复审已在 Windows 通过全量测试、vet 和构建。未运行 Ubuntu 或官方 Scoop 对照。本机 cgo 默认关闭，启用后找不到 gcc，竞态检测需在具备工具链的环境补跑。所有试改和额外计数仅在临时副本进行。
