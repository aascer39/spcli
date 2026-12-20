package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/ui"
)

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "检查运行环境（scoop / git / pwsh / gh / 代理 / bucket）",
		RunE: func(cmd *cobra.Command, args []string) error {
			c := st.color
			failures := 0
			report := func(ok bool, label, detail, hint string) {
				if ok {
					fmt.Printf("%s %-8s %s\n", ui.Green(c, "✓"), label, detail)
				} else {
					failures++
					fmt.Printf("%s %-8s %s\n", ui.Red(c, "✗"), label, detail)
					if hint != "" {
						fmt.Printf("  %s %s\n", ui.Yellow(c, "→"), hint)
					}
				}
			}

			// scoop
			if _, ok := st.runner.LookPath("scoop"); ok {
				report(true, "scoop", fmt.Sprintf("root=%s", st.sc.Root), "")
			} else {
				report(false, "scoop", "未在 PATH 中找到 scoop", "先安装 Scoop: https://scoop.sh")
			}

			// pwsh
			if p, ok := st.runner.LookPath("pwsh"); ok {
				report(true, "pwsh", p, "")
			} else {
				report(false, "pwsh", "未找到 PowerShell 7（pwsh）", "checkver 更新需要 pwsh")
			}

			// git
			if _, ok := st.runner.LookPath("git"); ok {
				ver, _ := st.runner.Run("git", "--version")
				report(true, "git", ver, "")
			} else {
				report(false, "git", "未找到 git", "scoop install git")
			}

			// gh
			if st.cfg.Github.UseGH {
				if _, ok := st.runner.LookPath("gh"); ok {
					if _, err := st.runner.Run("gh", "auth", "status"); err == nil {
						report(true, "gh", "已登录", "")
					} else {
						report(false, "gh", "未登录", "gh auth login")
					}
				} else {
					report(false, "gh", "未找到 gh", "scoop install gh && gh auth login")
				}
			}

			// proxy
			if st.runner.Proxy != "" {
				report(true, "proxy", st.runner.Proxy, "")
			} else {
				fmt.Printf("%s %-8s %s\n", ui.Yellow(c, "-"), "proxy", "未配置（直连）")
			}

			// bucket
			personal := st.cfg.Bucket.Name
			if st.sc.HasBucket(personal) {
				report(true, "bucket", fmt.Sprintf("%s 已添加到 Scoop（%d 个清单）", personal, len(st.sc.ManifestNames(personal))), "")
			} else {
				report(false, "bucket", fmt.Sprintf("Scoop 中未找到 %s bucket", personal),
					fmt.Sprintf("scoop bucket add %s %s", personal, st.cfg.Bucket.Repo))
			}

			// local clone
			if st.repo.Exists() {
				dirty, _ := st.repo.IsDirty()
				state := "干净"
				if dirty {
					state = "有未提交改动"
				}
				report(true, "repo", fmt.Sprintf("%s（分支 %s，%s）", st.repo.Dir, st.repo.CurrentBranch(), state), "")
			} else {
				report(false, "repo", fmt.Sprintf("本地仓库不存在: %s", st.repo.Dir), "scoop-sp bucket sync")
			}

			// schema
			if sp := st.sc.SchemaPath(); sp != "" {
				report(true, "schema", sp, "")
			} else {
				fmt.Printf("%s %-8s %s\n", ui.Yellow(c, "-"), "schema", "未找到 Scoop schema.json，将只做基础校验")
			}

			if failures > 0 {
				return fail(3, fmt.Errorf("%d 项检查未通过", failures))
			}
			return nil
		},
	}
}

func absPath(p string) string {
	if p == "" {
		return p
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func shortText(s string, max int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

var _ = os.Stdout
