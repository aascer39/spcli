package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

func newInfoCmd() *cobra.Command {
	var official, noUpdate bool
	cmd := &cobra.Command{
		Use:         "info <app|bucket/app>",
		Short:       "查看应用的安装状态与本地清单信息",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{"localQuery": "true"},
		Long: `查看应用的安装状态与本地清单信息。

文本模式按需同步 bucket，再读取本地清单。--no-update 或 --json 仅查询本地信息。
- 支持应用名（bucket/app 可显式指定清单来源）；
- 已安装应用优先按安装元数据中的 bucket 或 url 选择清单，避免把其他
  bucket 的同名清单当作已安装版本的更新依据；
- 未安装时按 bucket 名称顺序选择第一个有效清单，并列出同名候选；
- UNC 根目录、UNC 全局目录或 UNC 清单路径（\\ 与 // 两种写法）在任何
  文件系统或代理配置读取前跳过，安装或清单状态标为未知；
- 输出区分未安装、安装状态未知、清单缺失、清单读取失败与远程清单未读取。

需要官方完整行为（含远程信息）时使用 --official（不支持 --json）。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			spec := args[0]
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if err := st.runner.Stream("scoop", "info", spec); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop info 失败"))
				}
				return nil
			}
			bucket, app := scoop.SplitAppSpec(spec)
			if app == "" || validatePrefixAppName(app) != nil ||
				(bucket != "" && !scoop.IsUNCPath(bucket) && validatePrefixAppName(bucket) != nil) {
				return fail(2, fmt.Errorf("无效的应用名 %q", spec))
			}
			if !noUpdate && !st.jsonOut && !scoop.IsUNCPath(spec) {
				refreshBuckets(bucket)
			}
			res := st.sc.Info(spec)
			if st.jsonOut {
				return ui.JSON(os.Stdout, res)
			}
			printInfo(res)
			return nil
		},
	}
	cmd.Flags().BoolVar(&noUpdate, "no-update", false, "只读取本地清单，跳过 bucket 同步")
	cmd.Flags().BoolVar(&official, "official", false, "显式调用官方 scoop info")
	return cmd
}

func printInfo(r scoop.InfoResult) {
	name := r.App
	if r.Deprecated {
		name += " (DEPRECATED)"
	}
	view := terminal()
	view.Section("软件详情")
	view.Field("Name", name)
	if r.Description != "" {
		view.Field("Description", r.Description)
	}
	switch {
	case r.InstallUnknown:
		view.Field("Installed", "未知: "+r.InstallError)
	case r.Installed:
		scope := "user"
		if r.Global {
			scope = "global"
		}
		view.Field("Installed", fmt.Sprintf("%s (%s)", r.InstalledVersion, scope))
	default:
		view.Field("Installed", "未安装")
	}
	if r.Installed && !r.InstallUnknown {
		if r.Source != "" {
			view.Field("Source", r.Source)
		}
		if r.Architecture != "" {
			view.Field("Architecture", r.Architecture)
		}
		view.Field("Hold", r.Hold)
		if r.Failed {
			view.Field("Failed", true)
		}
		if r.URL != "" && r.Bucket != "" {
			view.Field("URL", r.URL)
		}
	}
	switch r.ManifestStatus {
	case "ok":
		src := r.ManifestSource
		if src == "" {
			src = "-"
		}
		view.Field("Manifest", fmt.Sprintf("%s %s", src, r.ManifestVersion))
		if r.ManifestPath != "" {
			view.Field("Manifest Path", r.ManifestPath)
		}
		if r.Homepage != "" {
			view.Field("Website", r.Homepage)
		}
		deps := "-"
		if len(r.Depends) > 0 {
			deps = strings.Join(r.Depends, ", ")
		}
		view.Field("Dependencies", deps)
	case "missing":
		if r.ManifestSource != "" {
			view.Field("Manifest", r.ManifestSource+" (未找到清单)")
		} else {
			view.Field("Manifest", "未找到清单")
		}
	case "error":
		view.Field("Manifest", "读取失败: "+r.ManifestError)
	default:
		view.Field("Manifest", "未知: "+r.ManifestError)
	}
	if len(r.Candidates) > 1 {
		view.Field("Candidates", strings.Join(r.Candidates, ", "))
	}
}
