package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

func newStatusCmd() *cobra.Command {
	var local, offline, official bool
	cmd := &cobra.Command{
		Use:         "status",
		Short:       "查看可更新的软件（并行检查远程更新，本地状态由 Go 直接读取）",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{"localQuery": "true"},
		Long: `查看可更新的软件。

默认并行对 Scoop 自身与所有本地 bucket 执行 git fetch，检查远程更新；
本地已安装软件的状态直接在 Go 中读取 apps 目录、安装元数据与清单计算，
不再启动 PowerShell（scoop status --local 约需 1.4 秒，现在约几十毫秒）。

使用 --local 跳过 Git 远程检查，但仍按安装元数据读取本地/远程清单。
使用 --offline 跳过 Git 与远程/UNC 清单，相关软件标记为 unknown。
使用 --official 显式调用官方 scoop status（不支持 --json / --offline）。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if offline {
					return fail(2, fmt.Errorf("--official 不支持 --offline"))
				}
				scoopArgs := []string{"status"}
				if local {
					scoopArgs = append(scoopArgs, "--local")
				}
				if err := st.runner.Stream("scoop", scoopArgs...); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop status 失败"))
				}
				return nil
			}

			var scoopOutdated, bucketOutdated, netFail bool
			remoteChecked := false
			remoteErr := ""
			if !local && !offline {
				if _, ok := st.runner.LookPath("git"); !ok {
					remoteErr = "未找到 git，无法检查远程更新"
				} else {
					remoteChecked = true
					scoopOutdated, bucketOutdated, netFail = checkRemoteUpdates()
					if netFail {
						remoteErr = "无法检查远程更新"
					}
				}
			}

			statuses, err := st.sc.LocalStatusesWithOptions(scoop.StatusOptions{Offline: offline})
			if err != nil {
				return fail(5, err)
			}

			if st.jsonOut {
				type statusRow struct {
					Name                string   `json:"name"`
					InstalledVersion    string   `json:"installedVersion"`
					LatestVersion       string   `json:"latestVersion"`
					MissingDependencies []string `json:"missingDependencies"`
					Outdated            bool     `json:"outdated"`
					Failed              bool     `json:"failed"`
					Hold                bool     `json:"hold"`
					Deprecated          bool     `json:"deprecated"`
					Removed             bool     `json:"removed"`
					Unknown             bool     `json:"unknown"`
					Error               string   `json:"error,omitempty"`
					Global              bool     `json:"global,omitempty"`
					Architecture        string   `json:"architecture,omitempty"`
					Source              string   `json:"source,omitempty"`
				}
				rows := make([]statusRow, 0, len(statuses))
				for _, s := range statuses {
					deps := s.MissingDeps
					if deps == nil {
						deps = []string{}
					}
					rows = append(rows, statusRow{
						Name:                s.Name,
						InstalledVersion:    s.InstalledVersion,
						LatestVersion:       s.LatestVersion,
						MissingDependencies: deps,
						Outdated:            s.Outdated,
						Failed:              s.Failed,
						Hold:                s.Hold,
						Deprecated:          s.Deprecated,
						Removed:             s.Removed,
						Unknown:             s.Unknown,
						Error:               s.Error,
						Global:              s.Global,
						Architecture:        s.Architecture,
						Source:              s.Source,
					})
				}
				return ui.JSON(os.Stdout, map[string]any{
					"remote": map[string]any{
						"checked":         remoteChecked,
						"local":           local,
						"offline":         offline,
						"scoopOutdated":   scoopOutdated,
						"bucketsOutdated": bucketOutdated,
						"networkFailure":  netFail,
						"error":           remoteErr,
					},
					"apps": rows,
				})
			}

			if remoteChecked {
				printRemoteUpdateSummary(scoopOutdated, bucketOutdated, netFail)
				if netFail {
					fmt.Fprintf(os.Stderr, "%s 无法检查远程更新\n", ui.Yellow(st.color, "WARN"))
				}
			} else if !local && !offline && remoteErr != "" {
				fmt.Fprintf(os.Stderr, "%s %s\n", ui.Yellow(st.color, "WARN"), remoteErr)
			}
			suppressOK := scoopOutdated || bucketOutdated || netFail || remoteErr != ""
			printLocalStatus(statuses, suppressOK)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&local, "local", "l", false, "只检查本地已安装软件，跳过 Git 远程检查")
	cmd.Flags().BoolVar(&offline, "offline", false, "跳过 Git 与远程/UNC 清单，相关状态标记为 unknown")
	cmd.Flags().BoolVar(&official, "official", false, "显式调用官方 scoop status")
	return cmd
}

func printLocalStatus(statuses []scoop.AppStatus, suppressOK bool) {
	c := st.color
	rows := make([][]string, 0, len(statuses))
	for _, s := range statuses {
		latest := ""
		if s.Outdated {
			latest = s.LatestVersion
		}
		var info []string
		if s.Failed {
			info = append(info, "Install failed")
		}
		if s.Hold {
			info = append(info, "Held package")
		}
		if s.Deprecated {
			info = append(info, "Deprecated")
		}
		if s.Removed {
			info = append(info, "Manifest removed")
		}
		if s.Unknown {
			info = append(info, "Unknown")
		}
		if s.Error != "" {
			info = append(info, "Error: "+s.Error)
		}
		if s.Global {
			info = append(info, "Global install")
		}
		if s.Architecture != "" {
			info = append(info, "Architecture: "+s.Architecture)
		}
		rows = append(rows, []string{
			s.Name,
			s.InstalledVersion,
			latest,
			strings.Join(s.MissingDeps, " | "),
			strings.Join(info, ", "),
		})
	}
	if len(rows) == 0 {
		if !suppressOK {
			fmt.Printf("%s Everything is ok!\n", ui.Green(c, "✓"))
		}
		return
	}
	ui.Table(os.Stdout, []string{"Name", "Installed Version", "Latest Version", "Missing Dependencies", "Info"}, rows)
}

type repoCheck struct {
	needsUpdate bool
	networkFail bool
}

// checkRemoteUpdates fetches the Scoop repo and every local bucket in parallel
// and reports whether any of them has commits behind origin.
func checkRemoteUpdates() (scoopOutdated, bucketOutdated, networkFailure bool) {
	dirs := []string{filepath.Join(st.sc.AppsDir(), "scoop", "current")}
	for _, b := range st.sc.Buckets() {
		dirs = append(dirs, st.sc.BucketDir(b))
	}
	results := make([]repoCheck, len(dirs))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Go(func() {
			results[i] = inspectRepo(dir)
		})
	}
	wg.Wait()
	for i, r := range results {
		if r.networkFail {
			networkFailure = true
		}
		if r.needsUpdate {
			if i == 0 {
				scoopOutdated = true
			} else {
				bucketOutdated = true
			}
		}
	}
	return scoopOutdated, bucketOutdated, networkFailure
}

// inspectRepo mirrors Scoop's Test-UpdateStatus: fetch origin, then compare
// HEAD with origin/<current-branch>. Repos without .git are treated as
// outdated, matching Scoop's behavior.
func inspectRepo(dir string) repoCheck {
	var res repoCheck
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		res.needsUpdate = true
		return res
	}
	if _, err := st.runner.RunDir(dir, "git", "fetch", "-q", "origin"); err != nil {
		res.networkFail = true
		return res
	}
	branch := currentBranch(dir)
	if branch == "" {
		res.networkFail = true
		return res
	}
	// Fast path: when HEAD and origin/<branch> point at the same commit there
	// is nothing to compare, so skip spawning `git log`.
	if headRef, ok := headRefFromHEAD(dir); ok {
		gitDir := filepath.Join(dir, ".git")
		if headSHA := gitRefSHA(gitDir, headRef); headSHA != "" &&
			gitRefSHA(gitDir, "refs/remotes/origin/"+branch) == headSHA {
			return res
		}
	}
	commits, err := st.runner.RunDir(dir, "git", "log", "HEAD..origin/"+branch, "--oneline")
	if err != nil {
		res.networkFail = true
		return res
	}
	res.needsUpdate = strings.TrimSpace(commits) != ""
	return res
}

func headRefFromHEAD(dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(string(data))
	ref, ok := strings.CutPrefix(line, "ref: ")
	return ref, ok && ref != ""
}

// gitRefSHA resolves a ref by reading loose ref files and packed-refs
// directly, avoiding a git subprocess.
func gitRefSHA(gitDir, ref string) string {
	if data, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(ref))); err == nil {
		if sha := strings.TrimSpace(string(data)); len(sha) == 40 {
			return sha
		}
	}
	data, err := os.ReadFile(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		sha, name, ok := strings.Cut(line, " ")
		if ok && name == ref {
			return sha
		}
	}
	return ""
}

// currentBranch reads .git/HEAD directly to avoid spawning git for every repo,
// falling back to `git branch --show-current` for worktrees or unusual layouts.
func currentBranch(dir string) string {
	if data, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD")); err == nil {
		line := strings.TrimSpace(string(data))
		if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok && ref != "" {
			return ref
		}
	}
	branch, err := st.runner.RunDir(dir, "git", "branch", "--show-current")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(branch)
}

func printRemoteUpdateSummary(scoopOutdated, bucketOutdated, networkFailure bool) {
	c := st.color
	switch {
	case scoopOutdated:
		fmt.Printf("%s Scoop out of date. Run 'scoop update' to get the latest changes.\n", ui.Yellow(c, "WARN"))
	case bucketOutdated:
		fmt.Printf("%s Scoop bucket(s) out of date. Run 'scoop update' to get the latest changes.\n", ui.Yellow(c, "WARN"))
	case !networkFailure:
		fmt.Printf("%s Scoop is up to date.\n", ui.Green(c, "✓"))
	}
}
