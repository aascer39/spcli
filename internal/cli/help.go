package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/ui"
)

func renderHelp(cmd *cobra.Command, _ []string) {
	out := cmd.OutOrStdout()
	c := ui.ColorEnabled("auto")
	if !cmd.HasParent() {
		fmt.Fprintf(out, "%s  %s  ·  %s\n", ui.Bold(c, "scoop-sp"), ui.Cyan(c, Version), cmd.Short)
	} else {
		fmt.Fprintf(out, "%s  ·  %s\n", ui.Bold(c, cmd.CommandPath()), cmd.Short)
		if cmd.Long != "" && cmd.Long != cmd.Short {
			fmt.Fprintln(out, "\n"+strings.TrimSpace(cmd.Long))
		}
	}

	// Keep Cobra's generated aliases, command list, examples and flag defaults.
	headings := map[string]string{
		"Usage:":                  "用法",
		"Aliases:":                "别名",
		"Examples:":               "常用示例",
		"Available Commands:":     "可用命令",
		"Additional help topics:": "更多帮助",
		"Flags:":                  "选项",
		"Global Flags:":           "全局选项",
	}
	fmt.Fprintln(out)
	commands := false
	for _, line := range strings.Split(strings.TrimRight(cmd.UsageString(), "\n"), "\n") {
		if title, ok := headings[line]; ok {
			commands = line == "Available Commands:"
			line = ui.Bold(c, ui.Cyan(c, title))
		} else if strings.HasPrefix(line, "Use \"") && strings.Contains(line, " --help") {
			line = ui.Dim(c, "运行 "+cmd.CommandPath()+" <命令> --help 查看详细用法。")
		} else if strings.HasPrefix(line, "  ") {
			text := strings.TrimLeft(line, " ")
			padding := line[:len(line)-len(text)]
			if commands {
				if strings.HasPrefix(text, "completion ") {
					text = "completion  生成 Shell 自动补全脚本"
				} else if strings.HasPrefix(text, "help ") {
					text = "help        查看命令帮助"
				}
			}
			text = strings.Replace(text, "help for "+cmd.Name(), "显示命令帮助", 1)
			key, detail, found := strings.Cut(text, "  ")
			if found {
				text = ui.Bold(c, key) + "  " + detail
			}
			line = padding + text
		}
		fmt.Fprintln(out, line)
	}
}
