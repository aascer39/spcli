package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

func newPrefixCmd() *cobra.Command {
	var official bool
	cmd := &cobra.Command{
		Use:         "prefix <app>",
		Short:       "输出已安装软件的安装路径",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{"localQuery": "true"},
		Long: `输出已安装软件的安装路径，便于在脚本中使用。

先查找用户安装（<root>\apps\<app>\current），找不到再查找全局安装。
开启 NO_JUNCTION 时按 Scoop 的 currentdir 规则返回当前版本目录，
但 scoop 自身始终返回 current 路径。
目标路径必须是目录；应用目录被文件占用或路径不可读时返回退出码 5，
不会继续猜测或回退到全局安装。缺少安装元数据时按未找到处理。
找不到应用或路径不可读时返回非零退出码，诊断信息写入标准错误。

使用 --official 显式调用官方 scoop prefix（不支持 --json）。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			app := args[0]
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if err := st.runner.Stream("scoop", "prefix", app); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop prefix 失败"))
				}
				return nil
			}
			if err := validatePrefixAppName(app); err != nil {
				return fail(2, err)
			}
			res, err := st.sc.Prefix(app)
			if err != nil {
				if errors.Is(err, scoop.ErrAppNotFound) {
					return fail(1, fmt.Errorf("找不到软件 %s 的安装路径", app))
				}
				return fail(5, err)
			}
			if st.jsonOut {
				return ui.JSON(os.Stdout, map[string]any{
					"app":    app,
					"path":   res.Path,
					"global": res.Global,
				})
			}
			fmt.Println(res.Path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&official, "official", false, "显式调用官方 scoop prefix")
	return cmd
}

func validatePrefixAppName(app string) error {
	if app == "" || app == "." || app == ".." || strings.ContainsAny(app, `/\`) || scoopSanitized(app) != app {
		return fmt.Errorf("无效的应用名 %q", app)
	}
	return nil
}

func scoopSanitized(app string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', '?', ':', '*', '<', '>', '|':
			return -1
		}
		return r
	}, app)
}
