package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/ui"
)

func newHoldCmd() *cobra.Command {
	var global bool
	cmd := &cobra.Command{
		Use:   "hold <app>...",
		Short: "锁定软件，阻止 scoop update 更新",
		Long: `锁定已安装软件，使其不参与 scoop update / scoop-sp update --all。

  scoop-sp hold nu           锁定 nu
  scoop-sp hold nu uv        锁定多个软件
  scoop-sp hold -g nu        锁定全局安装的软件

实际由 scoop hold 执行；已锁定的软件会在 scoop-sp source 中显示 Hold=yes。`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHoldAction("hold", args, global)
		},
	}
	cmd.Flags().BoolVarP(&global, "global", "g", false, "锁定全局安装的软件")
	return cmd
}

func newUnholdCmd() *cobra.Command {
	var global bool
	cmd := &cobra.Command{
		Use:   "unhold <app>...",
		Short: "解除软件锁定，允许 scoop update 更新",
		Long: `解除 scoop hold 设置的锁定，让软件重新参与更新。

  scoop-sp unhold nu         解除 nu 的锁定
  scoop-sp unhold nu uv      解除多个软件的锁定
  scoop-sp unhold -g nu      解除全局安装软件的锁定

实际由 scoop unhold 执行。`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHoldAction("unhold", args, global)
		},
	}
	cmd.Flags().BoolVarP(&global, "global", "g", false, "解除全局安装软件的锁定")
	return cmd
}

func runHoldAction(action string, args []string, global bool) error {
	targets, missing := filterInstalledApps(args, global)
	c := st.color
	for _, app := range missing {
		fmt.Fprintf(os.Stderr, "%s %s 未安装，跳过\n", ui.Yellow(c, "!"), app)
	}
	if len(targets) == 0 {
		return fail(2, fmt.Errorf("没有可操作的软件（未安装: %s）", strings.Join(missing, ", ")))
	}
	scoopArgs := []string{action}
	if global {
		scoopArgs = append(scoopArgs, "-g")
	}
	scoopArgs = append(scoopArgs, targets...)
	if err := st.runner.Stream("scoop", scoopArgs...); err != nil {
		return fail(execx.ExitCode(err), fmt.Errorf("scoop %s 失败", action))
	}
	return nil
}

// filterInstalledApps splits args into locally installed apps and missing ones.
// For global apps the local app directory is not authoritative, so all args are
// returned as targets.
func filterInstalledApps(args []string, global bool) (targets, missing []string) {
	if global {
		return args, nil
	}
	installed := make(map[string]bool)
	for _, app := range st.sc.InstalledApps() {
		installed[app] = true
	}
	for _, app := range args {
		if installed[app] {
			targets = append(targets, app)
		} else {
			missing = append(missing, app)
		}
	}
	return targets, missing
}
