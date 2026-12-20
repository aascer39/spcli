package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/ui"
)

func newUninstallCmd() *cobra.Command {
	var global, purge, yes bool
	cmd := &cobra.Command{
		Use:     "uninstall <app>...",
		Aliases: []string{"remove", "rm"},
		Short:   "卸载已安装的软件（封装 scoop uninstall）",
		Long: `卸载一个或多个已安装的软件。

  scoop-sp uninstall nu            卸载 nu（Scoop 会询问是否删除 persist 数据）
  scoop-sp uninstall nu uv         依次卸载多个软件
  scoop-sp uninstall nu -g         卸载全局安装的软件
  scoop-sp uninstall nu --purge    同时删除 persist 数据，不再询问
  scoop-sp uninstall nu --yes      卸载前不确认

实际卸载由 scoop uninstall 执行。未安装的软件会跳过并报告。`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := st.color
			targets := args
			if !global {
				installed := make(map[string]bool)
				for _, app := range st.sc.InstalledApps() {
					installed[app] = true
				}
				var kept, missing []string
				for _, app := range args {
					if installed[app] {
						kept = append(kept, app)
					} else {
						missing = append(missing, app)
					}
				}
				for _, app := range missing {
					fmt.Fprintf(os.Stderr, "%s %s 未安装，跳过\n", ui.Yellow(c, "!"), app)
				}
				if len(kept) == 0 {
					return fail(2, fmt.Errorf("没有可卸载的软件（未安装: %s）", strings.Join(missing, ", ")))
				}
				targets = kept
			}

			if !yes && !ui.Confirm(fmt.Sprintf("确认卸载 %s？", strings.Join(targets, ", "))) {
				fmt.Println("已取消")
				return nil
			}

			var failed []string
			for _, app := range targets {
				scoopArgs := []string{"uninstall", app}
				if global {
					scoopArgs = append(scoopArgs, "-g")
				}
				if purge {
					scoopArgs = append(scoopArgs, "--purge")
				}
				if err := st.runner.Stream("scoop", scoopArgs...); err != nil {
					failed = append(failed, app)
					fmt.Fprintf(os.Stderr, "%s 卸载 %s 失败: %v\n", ui.Yellow(c, "!"), app, err)
					continue
				}
				fmt.Printf("%s 已卸载 %s\n", ui.Green(c, "✓"), app)
			}
			if len(failed) > 0 {
				return fail(3, fmt.Errorf("以下软件卸载失败: %s", strings.Join(failed, ", ")))
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&global, "global", "g", false, "卸载全局安装的软件")
	cmd.Flags().BoolVarP(&purge, "purge", "p", false, "同时删除 persist 数据")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "卸载前不确认")
	return cmd
}
