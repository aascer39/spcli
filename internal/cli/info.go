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
	var official bool
	cmd := &cobra.Command{
		Use:         "info <app|bucket/app>",
		Short:       "查看应用的安装状态与本地清单信息",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{"localQuery": "true"},
		Long: `查看应用的安装状态与本地清单信息。

默认仅读取本地信息，不请求远程清单、下载大小或上游版本：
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
			res := st.sc.Info(spec)
			if st.jsonOut {
				return ui.JSON(os.Stdout, res)
			}
			printInfo(res)
			return nil
		},
	}
	cmd.Flags().BoolVar(&official, "official", false, "显式调用官方 scoop info")
	return cmd
}

func printInfo(r scoop.InfoResult) {
	name := r.App
	if r.Deprecated {
		name += " (DEPRECATED)"
	}
	fmt.Printf("Name:             %s\n", name)
	if r.Description != "" {
		fmt.Printf("Description:      %s\n", r.Description)
	}
	switch {
	case r.InstallUnknown:
		fmt.Printf("Installed:        未知: %s\n", r.InstallError)
	case r.Installed:
		scope := "user"
		if r.Global {
			scope = "global"
		}
		fmt.Printf("Installed:        %s (%s)\n", r.InstalledVersion, scope)
	default:
		fmt.Printf("Installed:        未安装\n")
	}
	if r.Installed && !r.InstallUnknown {
		if r.Source != "" {
			fmt.Printf("Source:           %s\n", r.Source)
		}
		if r.Architecture != "" {
			fmt.Printf("Architecture:     %s\n", r.Architecture)
		}
		fmt.Printf("Hold:             %v\n", r.Hold)
		if r.Failed {
			fmt.Printf("Failed:           true\n")
		}
		if r.URL != "" && r.Bucket != "" {
			fmt.Printf("URL:              %s\n", r.URL)
		}
	}
	switch r.ManifestStatus {
	case "ok":
		src := r.ManifestSource
		if src == "" {
			src = "-"
		}
		fmt.Printf("Manifest:         %s %s\n", src, r.ManifestVersion)
		if r.ManifestPath != "" {
			fmt.Printf("Manifest Path:    %s\n", r.ManifestPath)
		}
		if r.Homepage != "" {
			fmt.Printf("Website:          %s\n", r.Homepage)
		}
		deps := "-"
		if len(r.Depends) > 0 {
			deps = strings.Join(r.Depends, ", ")
		}
		fmt.Printf("Dependencies:     %s\n", deps)
	case "missing":
		if r.ManifestSource != "" {
			fmt.Printf("Manifest:         %s (未找到清单)\n", r.ManifestSource)
		} else {
			fmt.Println("Manifest:         未找到清单")
		}
	case "error":
		fmt.Printf("Manifest:         读取失败: %s\n", r.ManifestError)
	default:
		fmt.Printf("Manifest:         未知: %s\n", r.ManifestError)
	}
	if len(r.Candidates) > 1 {
		fmt.Printf("Candidates:       %s\n", strings.Join(r.Candidates, ", "))
	}
}
