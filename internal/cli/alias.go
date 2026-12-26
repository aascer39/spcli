package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/ui"
)

const (
	aliasMarker = "Set-Alias -Name sp -Value scoop-sp"
	aliasBlock  = "\n# scoop-sp alias\nif (Get-Command scoop-sp -ErrorAction SilentlyContinue) {\n    Remove-Item Alias:sp -Force -ErrorAction SilentlyContinue\n    Set-Alias -Name sp -Value scoop-sp\n}\n"
)

func newAliasCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alias",
		Short: "配置 sp 命令别名",
		Long: `配置 sp 命令别名。

  scoop-sp alias install   把 sp 别名写入 PowerShell 5.1 / 7 的用户 profile

Scoop 清单的 bin 会生成 sp.exe（cmd 与 Git Bash 可用）；但 PowerShell 内置的
sp 是 Set-ItemProperty 的别名，需要写入 profile 覆盖。安装 scoop-sp 时清单的
post_install 会自动执行该命令。`,
	}
	cmd.AddCommand(newAliasInstallCmd())
	return cmd
}

func newAliasInstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "install",
		Short: "把 sp 别名写入 PowerShell profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			docs := documentsDir()
			if docs == "" {
				return fail(5, fmt.Errorf("无法确定“文档”目录，无法写入 PowerShell profile"))
			}
			profiles := []string{
				filepath.Join(docs, "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1"),
				filepath.Join(docs, "PowerShell", "Microsoft.PowerShell_profile.ps1"),
			}
			c := st.color
			for _, p := range profiles {
				changed, err := ensureProfileAlias(p)
				if err != nil {
					return fail(5, fmt.Errorf("写入 %s 失败: %w", p, err))
				}
				if changed {
					fmt.Printf("%s 已写入 sp 别名: %s\n", ui.Green(c, "✓"), p)
				} else {
					fmt.Printf("%s sp 别名已存在: %s\n", ui.Cyan(c, "i"), p)
				}
			}
			terminal().Hint("新开 PowerShell 窗口后即可使用 sp")
			return nil
		},
	}
}

// documentsDir resolves the user's Documents folder (honoring OneDrive or
// localized folder redirection) via Windows PowerShell.
func documentsDir() string {
	if out, err := st.runner.Run("powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; [Environment]::GetFolderPath('MyDocuments')"); err == nil {
		if p := strings.TrimSpace(strings.Split(out, "\n")[0]); p != "" {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, "Documents")
}

// ensureProfileAlias appends the sp alias block to a PowerShell profile if it
// is not already present, creating the file (and parent directory) if needed.
func ensureProfileAlias(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if strings.Contains(string(data), aliasMarker) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	content := string(data)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += aliasBlock
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return false, err
	}
	return true, nil
}
