package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/ui"
)

func newWhichCmd() *cobra.Command {
	var official bool
	cmd := &cobra.Command{
		Use:         "which <command>",
		Short:       "定位 Scoop shim 实际指向的文件",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{"localQuery": "true"},
		Long: `定位命令在 PATH 中解析到的文件；如果命中 Scoop shim，则解析其目标文件。

支持的 shim 格式（只读取首行目标声明）：
  - <name>.exe + <name>.shim（读取 path = "..."）
  - <name>.cmd（读取首行 @rem 目标）
  - <name>.ps1（读取首行 # 目标）
  - 仅用户 shims 目录下的 scoop-*.ps1 别名（全局 shims 不提供别名）

不会从任意引号参数或脚本正文猜测目标。命令名大小写不敏感；未写扩展名时
.ps1 优先于 PATHEXT 可执行文件，显式写出的可执行扩展名（如 tool.exe）
优先于追加 .ps1 的同名文件。普通可执行文件会按 PATH 顺序直接返回。
目标缺失、损坏或无法可靠解析时返回退出码 2 并给出原因。
未覆盖的 shim 格式（如自定义脚本）请显式使用 --official。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			command := args[0]
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if err := st.runner.Stream("scoop", "which", command); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop which 失败"))
				}
				return nil
			}
			if command == "" {
				return fail(2, fmt.Errorf("命令不能为空"))
			}
			res, err := st.sc.Which(command)
			if err != nil {
				return fail(2, err)
			}
			if st.jsonOut {
				return ui.JSON(os.Stdout, map[string]any{
					"command": res.Command,
					"path":    res.Path,
					"shim":    res.Shim,
					"kind":    res.Kind,
				})
			}
			fmt.Println(res.Path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&official, "official", false, "显式调用官方 scoop which")
	return cmd
}
