package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/config"
	"github.com/aascer39/spcli/internal/ui"
)

func configFilePath() string {
	if st.cfgPath != "" {
		return st.cfgPath
	}
	return config.Path()
}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "查看和修改 scoop-sp 配置",
		Long:  "查看或修改 scoop-sp 的配置文件。配置文件默认位于 " + config.Path() + "。",
	}

	var force bool
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "生成默认配置文件",
		RunE: func(cmd *cobra.Command, args []string) error {
			path := configFilePath()
			if _, err := os.Stat(path); err == nil && !force {
				fmt.Printf("配置文件已存在: %s（加 --force 覆盖）\n", path)
				return nil
			}
			cfg := config.Default()
			if err := cfg.Save(path); err != nil {
				return fail(5, err)
			}
			terminal().Success("已生成配置文件: %s", path)
			return nil
		},
	}
	initCmd.Flags().BoolVar(&force, "force", false, "覆盖已有配置文件")

	pathCmd := &cobra.Command{
		Use:         "path",
		Annotations: map[string]string{"skipInit": "true"},
		Short:       "显示配置文件路径",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(configFilePath())
		},
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出全部配置项",
		RunE: func(cmd *cobra.Command, args []string) error {
			if st.jsonOut {
				m := map[string]string{}
				for _, k := range config.Keys() {
					v, _ := st.cfg.Get(k)
					m[k] = v
				}
				return ui.JSON(os.Stdout, m)
			}
			view := terminal().WithLabels(config.Keys())
			view.Section("当前配置")
			for _, k := range config.Keys() {
				v, _ := st.cfg.Get(k)
				view.Field(k, v)
			}
			return nil
		},
	}

	getCmd := &cobra.Command{
		Use:   "get <key>",
		Short: "读取一个配置项",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := st.cfg.Get(args[0])
			if err != nil {
				return fail(2, err)
			}
			fmt.Println(v)
			return nil
		},
	}

	setCmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "修改一个配置项",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.cfg.Set(args[0], args[1]); err != nil {
				return fail(2, err)
			}
			if err := st.cfg.Save(configFilePath()); err != nil {
				return fail(5, err)
			}
			fmt.Printf("%s = %s\n", args[0], args[1])
			return nil
		},
	}

	cmd.AddCommand(initCmd, pathCmd, listCmd, getCmd, setCmd)
	return cmd
}
