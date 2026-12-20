package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/ui"
)

func newStatusCmd() *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "查看可更新的软件（并行检查远程更新，本地状态由 Go 直接读取）",
		Long: `查看可更新的软件。

默认并行对 Scoop 自身与所有本地 bucket 执行 git fetch，检查远程更新；
本地已安装软件的状态直接在 Go 中读取 apps 目录、安装元数据与清单计算，
不再启动 PowerShell（scoop status --local 约需 1.4 秒，现在约几十毫秒）。

使用 --local 跳过远程检查，只看本地已安装软件的状态。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if local {
				printLocalStatus(false)
				return nil
			}
			if _, ok := st.runner.LookPath("git"); !ok {
				printLocalStatus(false)
				return nil
			}

			scoopOutdated, bucketOutdated, netFail := checkRemoteUpdates()
			suppressOK := scoopOutdated || bucketOutdated || netFail
			printRemoteUpdateSummary(scoopOutdated, bucketOutdated, netFail)
			printLocalStatus(suppressOK)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&local, "local", "l", false, "只检查本地已安装软件，跳过远程检查")
	return cmd
}

func printLocalStatus(suppressOK bool) {
	c := st.color
	statuses := st.sc.LocalStatuses()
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
		res.networkFail = execx.ExitCode(err) == 128
		return res
	}
	branch := currentBranch(dir)
	if branch == "" {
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
