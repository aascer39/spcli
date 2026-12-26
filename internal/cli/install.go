package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

func isRemoteOrPath(arg string) bool {
	if strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://") {
		return true
	}
	if strings.HasSuffix(strings.ToLower(arg), ".json") {
		return true
	}
	if strings.ContainsAny(arg, `/\`) {
		if st, err := os.Stat(arg); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// A bare name can resolve to any registered bucket. A batch of explicit
// bucket/app specs only needs those buckets, regardless of duplicate names.
func refreshForTargets(args []string) {
	var names []string
	for _, arg := range args {
		if isRemoteOrPath(arg) {
			continue
		}
		name, _ := scoop.SplitAppSpec(arg)
		if name == "" {
			refreshBuckets()
			return
		}
		names = append(names, name)
	}
	if len(names) > 0 {
		refreshBuckets(names...)
	}
}

func newInstallCmd() *cobra.Command {
	var global, noUpdate, verify bool
	cmd := &cobra.Command{
		Use:   "install <app|bucket/app|manifest.json|url>...",
		Short: "一键安装软件",
		Long: `一键安装软件。

裸软件名默认优先在个人 bucket 中查找（可通过 bucket.prefer_personal 关闭），
也可以显式指定 bucket/app、本地清单路径或清单 URL。`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			personal := st.cfg.Bucket.Name
			var targets []string
			var appNames []string
			if !noUpdate {
				refreshForTargets(args)
			}

			for _, arg := range args {
				switch {
				case isRemoteOrPath(arg):
					targets = append(targets, arg)
				case strings.ContainsAny(arg, `/\`):
					targets = append(targets, arg)
					if _, app := scoop.SplitAppSpec(arg); app != "" {
						appNames = append(appNames, app)
					}
				default:
					if st.cfg.Bucket.PreferPersonal && personal != "" {
						if _, ok := st.sc.ManifestPath(personal, arg); ok {
							targets = append(targets, personal+"/"+arg)
							appNames = append(appNames, arg)
							continue
						}
					}
					targets = append(targets, arg)
					appNames = append(appNames, arg)
				}
			}

			scoopArgs := []string{"install"}
			if global {
				scoopArgs = append(scoopArgs, "-g")
			}
			scoopArgs = append(scoopArgs, targets...)
			if err := st.runner.Stream("scoop", scoopArgs...); err != nil {
				return fail(execx.ExitCode(err), fmt.Errorf("scoop install 失败"))
			}

			if verify {
				for _, app := range appNames {
					path, err := st.runner.Run("scoop", "which", app)
					if err != nil || path == "" {
						fmt.Fprintf(os.Stderr, "%s 未找到 %s 的 shim\n", ui.Yellow(st.color, "!"), app)
						continue
					}
					fmt.Printf("%s %s -> %s\n", ui.Green(st.color, "✓"), app, path)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&global, "global", "g", false, "全局安装")
	cmd.Flags().BoolVar(&noUpdate, "no-update", false, "跳过安装前的 bucket 同步")
	cmd.Flags().BoolVar(&verify, "verify", false, "安装后检查 shim 是否生成")
	return cmd
}

func newSearchCmd() *cobra.Command {
	var bucket string
	var official, noUpdate bool
	cmd := &cobra.Command{
		Use:         "search <keyword>",
		Short:       "按需同步 bucket 并搜索软件",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{"localQuery": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if bucket != "" {
					return fail(2, fmt.Errorf("--official 不支持 --bucket"))
				}
				if err := st.runner.Stream("scoop", "search", args[0]); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop search 失败"))
				}
				return nil
			}
			if !noUpdate && !st.jsonOut {
				refreshBuckets(bucket)
			}
			results := st.sc.Search(args[0], bucket)
			if st.jsonOut {
				type row struct {
					Name        string `json:"name"`
					Bucket      string `json:"bucket"`
					Version     string `json:"version"`
					Description string `json:"description"`
				}
				rows := make([]row, 0, len(results))
				for _, m := range results {
					rows = append(rows, row{m.Name, m.Bucket, m.Version, m.Description})
				}
				return ui.JSON(os.Stdout, rows)
			}
			if len(results) == 0 {
				terminal().Empty("没有找到匹配的软件")
				return nil
			}
			rows := make([][]string, 0, len(results))
			for _, m := range results {
				rows = append(rows, []string{m.Name, m.Bucket, m.Version, shortText(m.Description, 60)})
			}
			terminal().Table("搜索结果", []string{"Name", "Bucket", "Version", "Description"}, rows)
			terminal().Next("运行 scoop-sp info <名称> 查看详情，或用 scoop-sp install <bucket>/<名称> 安装。")
			return nil
		},
	}
	cmd.Flags().BoolVar(&noUpdate, "no-update", false, "跳过自动同步 bucket 清单")
	cmd.Flags().StringVar(&bucket, "bucket", "", "只搜索指定 bucket")
	cmd.Flags().BoolVar(&official, "official", false, "调用官方 scoop search（不支持 --bucket / --json；默认使用本地 Go 搜索）")
	return cmd
}

// A manifest refresh must target the installation the native query reads.
func syncScoopManifests() error {
	runner := *st.runner
	runner.Env = append(runner.Env, "SCOOP="+st.sc.Root)
	return runner.Stream("scoop", "update")
}

func newUpdateCmd() *cobra.Command {
	var all, noUpdate bool
	cmd := &cobra.Command{
		Use:   "update [app...]",
		Short: "更新 Scoop / bucket / 软件",
		Long: `更新命令：
  scoop-sp update            同步 Scoop 和 bucket 后显示本地软件状态
  scoop-sp update --all      更新所有已安装软件
  scoop-sp update nu uv      更新指定软件

如果个人 bucket（本地仓库或 Scoop bucket 目录）中的 scoop-sp 版本比当前新，
更新完成后会自动执行 scoop-sp 自我更新；失败只打印警告。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && len(args) == 0 {
				args = []string{"*"}
			}
			var err error
			if len(args) == 0 {
				err = syncScoopManifests()
			} else {
				if !noUpdate {
					refreshForTargets(args)
				}
				err = st.runner.Stream("scoop", append([]string{"update"}, args...)...)
			}
			if err != nil {
				return fail(execx.ExitCode(err), fmt.Errorf("scoop update 失败"))
			}
			if len(args) == 0 && !st.jsonOut {
				statuses, err := st.sc.LocalStatusesWithOptions(scoop.StatusOptions{Offline: true})
				if err != nil {
					fmt.Fprintf(os.Stderr, "%s 清单已同步，读取软件状态失败：%v\n", ui.Yellow(st.color, "WARN"), err)
				} else {
					printLocalStatus(statuses, false)
				}
			}
			maybeAutoSelfUpdate()
			return nil
		},
	}
	cmd.Flags().BoolVar(&noUpdate, "no-update", false, "跳过自动同步 bucket 清单")
	cmd.Flags().BoolVar(&all, "all", false, "更新所有已安装软件")
	return cmd
}

// ensureManifestPath resolves an app name to a local manifest path in the bucket clone.
func manifestPathInRepo(name string) string {
	return filepath.Join(st.repo.Dir, "bucket", name+".json")
}
