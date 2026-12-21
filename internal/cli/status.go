package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

// statusGit is a seam for isolated status tests; production uses the CLI runner.
var statusGit = func(dir string, args ...string) (string, error) {
	return st.runner.RunDir(dir, "git", args...)
}

var statusRetryDelay = 200 * time.Millisecond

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

			var scoopOutdated, bucketOutdated bool
			var remoteErrors []string
			remoteChecked := false
			remoteErr := ""
			if !local && !offline {
				if _, ok := st.runner.LookPath("git"); !ok {
					remoteErr = "未找到 git，无法检查远程更新"
				} else {
					remoteChecked = true
					scoopOutdated, bucketOutdated, remoteErrors = checkRemoteUpdates()
					remoteErr = strings.Join(remoteErrors, "\n")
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
						"networkFailure":  len(remoteErrors) > 0,
						"error":           remoteErr,
					},
					"apps": rows,
				})
			}

			if remoteChecked {
				printRemoteUpdateSummary(scoopOutdated, bucketOutdated, len(remoteErrors) > 0)
				for _, msg := range remoteErrors {
					fmt.Fprintf(os.Stderr, "%s %s\n", ui.Yellow(st.color, "WARN"), msg)
				}
			} else if remoteErr != "" {
				fmt.Fprintf(os.Stderr, "%s %s\n", ui.Yellow(st.color, "WARN"), remoteErr)
			}
			suppressOK := scoopOutdated || bucketOutdated || len(remoteErrors) > 0 || remoteErr != ""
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
	errMsg      string
}

type gitFailureKind int

const (
	gitFailureUnknown gitFailureKind = iota
	gitFailureTransient
	gitFailureAuth
	gitFailureLocal
	gitFailureMissingOrigin
)

const (
	fetchAuthCategory             = "认证失败，请检查 Git 凭据与仓库访问权限"
	fetchLocalCategory            = "本地仓库错误，请检查仓库状态与文件权限"
	fetchMissingOriginCategory    = "远程 origin 未配置或无法访问，请检查 origin 配置"
	fetchTransientCategory        = "网络临时故障，请检查网络或代理后重试"
	fetchTransientRetriedCategory = "网络临时故障（已重试一次），请检查网络或代理后重试"
	fetchUnknownCategory          = "未知错误，请手动运行 git fetch 排查"
	branchDetachedCategory        = "当前处于 detached HEAD，无法确定跟踪分支，请切换到分支后重试"
	branchFailedCategory          = "无法读取当前分支，请检查本地仓库状态"
	compareFailedCategory         = "无法比较远程分支，请检查远程分支是否存在或运行 scoop update"
)

// http5xxPattern matches explicit HTTP 5xx git/curl error phrases with word
// boundaries, avoiding generic text or URL substrings.
var http5xxPattern = regexp.MustCompile(`(?i)\b(?:http(?:/[0-9.]+)?|returned error:)\s*5\d{2}\b`)

var authMarkers = []string{
	"authentication failed",
	"could not read username",
	"could not read password",
	"terminal prompts disabled",
	"host key verification failed",
	"repository not found",
	"invalid username or password",
	"permission denied (publickey)",
	"access denied",
	"returned error: 401",
	"returned error: 403",
	"http 401",
	"http 403",
	"401 unauthorized",
	"403 forbidden",
	"support for password authentication was removed",
}

var localMarkers = []string{
	"not a git repository",
	"no such file or directory",
	"unable to lock",
	"cannot lock",
	"index.lock",
	"unable to create",
	"could not create",
	"cannot create",
	"bad config",
	"invalid gitfile format",
	"dubious ownership",
	"read-only file system",
	"corrupt",
	"disk full",
	"no space left",
	"permission denied",
}

var transientMarkers = []string{
	"curl 28",
	"curl 56",
	"timed out",
	"connection reset",
	"connection was reset",
	"reset by peer",
	"recv failure",
	"connection aborted",
	"premature eof",
	"unexpected eof",
	"early eof",
	"remote end hung up unexpectedly",
	"connection refused",
	"network is unreachable",
	"could not resolve host",
	"temporary failure in name resolution",
	"http/2 stream",
	"stream reset",
	"bad gateway",
	"service unavailable",
	"gateway timeout",
	"internal server error",
}

var missingOriginMarkers = []string{
	"does not appear to be a git repository",
	"no such remote",
	"could not read from remote repository",
}

func containsAny(text string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func classifyGitFailure(out string) gitFailureKind {
	text := strings.ToLower(out)
	switch {
	case containsAny(text, authMarkers):
		return gitFailureAuth
	case containsAny(text, localMarkers):
		return gitFailureLocal
	case containsAny(text, transientMarkers) || http5xxPattern.MatchString(text):
		return gitFailureTransient
	case containsAny(text, missingOriginMarkers):
		return gitFailureMissingOrigin
	default:
		return gitFailureUnknown
	}
}

func fetchFailureCategory(kind gitFailureKind, retried bool) string {
	switch kind {
	case gitFailureAuth:
		return fetchAuthCategory
	case gitFailureLocal:
		return fetchLocalCategory
	case gitFailureMissingOrigin:
		return fetchMissingOriginCategory
	case gitFailureTransient:
		if retried {
			return fetchTransientRetriedCategory
		}
		return fetchTransientCategory
	default:
		return fetchUnknownCategory
	}
}

func formatRepoError(repo, operation, category string) string {
	return fmt.Sprintf("%s %s 失败：%s", repo, operation, category)
}

// checkRemoteUpdates fetches the Scoop repo and every local bucket in parallel
// and reports whether any of them has commits behind origin. Errors are
// collected in deterministic repo order (Scoop, then sorted buckets).
func checkRemoteUpdates() (scoopOutdated, bucketOutdated bool, errs []string) {
	names := []string{"Scoop"}
	dirs := []string{filepath.Join(st.sc.AppsDir(), "scoop", "current")}
	for _, b := range st.sc.Buckets() {
		names = append(names, "bucket "+b)
		dirs = append(dirs, st.sc.BucketDir(b))
	}
	results := make([]repoCheck, len(dirs))
	var wg sync.WaitGroup
	for i := range dirs {
		wg.Go(func() {
			results[i] = inspectRepo(names[i], dirs[i])
		})
	}
	wg.Wait()
	for i, r := range results {
		if r.errMsg != "" {
			errs = append(errs, r.errMsg)
		}
		if r.needsUpdate {
			if i == 0 {
				scoopOutdated = true
			} else {
				bucketOutdated = true
			}
		}
	}
	return scoopOutdated, bucketOutdated, errs
}

// inspectRepo mirrors Scoop's Test-UpdateStatus: fetch origin, then compare
// HEAD with origin/<current-branch>. Repos without .git are treated as
// outdated, matching Scoop's behavior.
func inspectRepo(repo, dir string) repoCheck {
	var res repoCheck
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		res.needsUpdate = true
		return res
	}
	out, err := statusGit(dir, "fetch", "-q", "origin")
	if err != nil {
		kind := classifyGitFailure(out)
		retried := false
		if kind == gitFailureTransient {
			retried = true
			time.Sleep(statusRetryDelay)
			out, err = statusGit(dir, "fetch", "-q", "origin")
			if err != nil {
				if retryKind := classifyGitFailure(out); retryKind != gitFailureUnknown {
					kind = retryKind
				}
			}
		}
		if err != nil {
			res.errMsg = formatRepoError(repo, "fetch", fetchFailureCategory(kind, retried))
			return res
		}
	}
	branch, err := currentBranch(dir)
	if err != nil {
		res.errMsg = formatRepoError(repo, "branch", branchFailedCategory)
		return res
	}
	if branch == "" {
		res.errMsg = formatRepoError(repo, "branch", branchDetachedCategory)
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
	commits, err := statusGit(dir, "log", "HEAD..origin/"+branch, "--oneline")
	if err != nil {
		res.errMsg = formatRepoError(repo, "compare", compareFailedCategory)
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
// An empty branch with a nil error means a detached HEAD.
func currentBranch(dir string) (string, error) {
	if data, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD")); err == nil {
		line := strings.TrimSpace(string(data))
		if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok && ref != "" {
			return ref, nil
		}
		if line != "" && !strings.HasPrefix(line, "ref: ") {
			return "", nil
		}
	}
	out, err := statusGit(dir, "branch", "--show-current")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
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
