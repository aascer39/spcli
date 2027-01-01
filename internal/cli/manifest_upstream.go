package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/github"
	"github.com/aascer39/spcli/internal/manifest"
	"github.com/aascer39/spcli/internal/repo"
	"github.com/aascer39/spcli/internal/ui"
	"github.com/aascer39/spcli/internal/upstream"
)

var bucketAppRe = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]*)/([a-z0-9][a-z0-9+._-]*)$`)

func parseBucketApp(s string) (bucket, app string, ok bool) {
	m := bucketAppRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// looksLikePath distinguishes local paths from bucket/app references.
func looksLikePath(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if strings.HasSuffix(low, ".json") || strings.HasPrefix(low, ".") ||
		strings.HasPrefix(low, "/") || strings.HasPrefix(low, "~") || strings.ContainsAny(s, `\`) {
		return true
	}
	if st, err := os.Stat(s); err == nil && !st.IsDir() {
		return true
	}
	return false
}

// resolveUpstreamRepo determines which GitHub repository backs a bucket.
func resolveUpstreamRepo(bucket, override string) (github.RepoRef, error) {
	if strings.TrimSpace(override) != "" {
		return github.ParseRepoRef(override)
	}
	if ref, ok := upstream.OfficialRepo(bucket); ok {
		return ref, nil
	}
	dir := st.sc.BucketDir(bucket)
	if out, err := st.runner.RunDir(dir, "git", "remote", "get-url", "origin"); err == nil && strings.TrimSpace(out) != "" {
		remote := strings.TrimSpace(out)
		if ref, perr := github.ParseRepoRef(remote); perr == nil {
			return ref, nil
		}
		return github.RepoRef{}, fmt.Errorf("bucket %s 的远端不是 GitHub 仓库: %s（可用 --repo owner/repo 指定）", bucket, remote)
	}
	return github.RepoRef{}, fmt.Errorf("无法确定 bucket %s 的上游仓库（非内置 bucket 且本机没有对应 bucket），请使用 --repo owner/repo 指定", bucket)
}

// fetchUpstreamManifest downloads a manifest from the upstream bucket repository.
func fetchUpstreamManifest(bucket, app, repoOverride, refOverride string) (upstream.Source, []byte, error) {
	ref, err := resolveUpstreamRepo(bucket, repoOverride)
	if err != nil {
		return upstream.Source{}, nil, err
	}
	branch := strings.TrimSpace(refOverride)
	if branch == "" {
		branch = upstream.DefaultRef
	}
	data, path, err := upstream.FetchManifest(st.runner.Proxy, ref, branch, app)
	if err != nil {
		return upstream.Source{}, nil, err
	}
	return upstream.NewSource(bucket, ref, branch, path, data), data, nil
}

func runCheckverToStderr(app string) error {
	if !st.jsonOut {
		return runCheckver(app)
	}
	oldOut, oldErr := st.runner.Stdout, st.runner.Stderr
	st.runner.Stdout, st.runner.Stderr = os.Stderr, os.Stderr
	defer func() {
		st.runner.Stdout, st.runner.Stderr = oldOut, oldErr
	}()
	return runCheckver(app)
}

func newManifestTrackCmd() *cobra.Command {
	var repoOverride, refOverride, name, syncMode string
	var noPush bool
	cmd := &cobra.Command{
		Use:   "track <bucket>/<app>",
		Short: "为已有清单记录上游 bucket 来源，纳入同步跟踪",
		Long: `为个人 bucket 中已经存在的清单记录上游来源。

记录后 scoop-sp manifest sync 会定期检查上游清单是否修改：
  scoop-sp manifest track extras/magpie-ai
  scoop-sp manifest track extras/magpie-ai --sync-mode script-only
  scoop-sp manifest track extras/some-app --repo owner/scoop-bucket --name someapp`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, app, ok := parseBucketApp(args[0])
			if !ok {
				return fail(2, fmt.Errorf("格式应为 <bucket>/<app>"))
			}
			lock, err := repo.AcquireLock()
			if err != nil {
				return fail(5, err)
			}
			defer lock.Release()
			if err := st.repo.Ensure(); err != nil {
				return fail(5, err)
			}
			if err := st.repo.Pull(); err != nil {
				return fail(5, err)
			}

			mode, merr := upstream.NormalizeSyncMode(syncMode)
			if merr != nil {
				return fail(2, merr)
			}
			src, _, err := fetchUpstreamManifest(bucket, app, repoOverride, refOverride)
			if err != nil {
				return fail(5, fmt.Errorf("获取上游清单失败: %w", err))
			}
			src.SyncMode = mode
			localName := app
			if name != "" {
				localName = name
			}
			if !appNameRe.MatchString(localName) {
				return fail(2, fmt.Errorf("软件名不合法: %q", localName))
			}
			if _, err := os.Stat(manifestPathInRepo(localName)); err != nil {
				return fail(4, fmt.Errorf("bucket/%s.json 不存在，请先添加清单", localName))
			}
			if _, exists, err := upstream.Load(st.repo.Dir, localName); err != nil {
				return fail(5, err)
			} else if exists {
				return fail(4, fmt.Errorf("%s 已有上游跟踪记录，如需同步请执行 scoop-sp manifest sync %s", localName, localName))
			}
			if err := upstream.Save(st.repo.Dir, localName, src); err != nil {
				return fail(5, err)
			}
			metaRel := upstream.MetadataRelPath(localName)
			if err := st.repo.Add(metaRel); err != nil {
				_ = os.Remove(upstream.MetadataPath(st.repo.Dir, localName))
				return fail(5, err)
			}
			if err := st.repo.Commit("chore(bucket): track " + localName + " upstream"); err != nil {
				st.repo.RestorePaths(metaRel)
				return fail(5, err)
			}
			if noPush {
				fmt.Printf("%s 已记录 %s 的上游来源（--no-push，未推送）\n", ui.Green(st.color, "✓"), localName)
				return nil
			}
			if err := st.repo.Push(); err != nil {
				return fail(5, err)
			}
			fmt.Printf("%s 已记录 %s 的上游来源: %s %s\n", ui.Green(st.color, "✓"), localName, src.Repo, src.Path)
			return nil
		},
	}
	cmd.Flags().StringVar(&repoOverride, "repo", "", "上游 bucket 对应的 GitHub 仓库（owner/repo）")
	cmd.Flags().StringVar(&refOverride, "ref", "", "上游仓库分支/引用（默认 HEAD）")
	cmd.Flags().StringVar(&name, "name", "", "个人 bucket 中的软件名（默认与上游一致）")
	cmd.Flags().StringVar(&syncMode, "sync-mode", "", "上游同步模式：script-only（默认，仅同步安装脚本，保留本地版本/URL/哈希）或 full（完整同步）")
	cmd.Flags().BoolVar(&noPush, "no-push", false, "只提交到本地，不推送远端")
	return cmd
}

type syncResult struct {
	App    string `json:"app"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func newManifestSyncCmd() *cobra.Command {
	var all, check, dryRun, force, noPush bool
	cmd := &cobra.Command{
		Use:   "sync [app...]",
		Short: "同步已跟踪上游 bucket 的清单修改",
		Long: `检查已记录上游来源的清单，并在上游清单变化时同步到个人 bucket。

  scoop-sp manifest sync --check              只检查，不修改
  scoop-sp manifest sync --all                同步所有已跟踪应用
  scoop-sp manifest sync magpie-ai winc       同步指定应用
  scoop-sp manifest sync --all --dry-run      预览同步结果
  scoop-sp manifest sync magpie-ai --force    忽略本地冲突，强制采用上游清单

上游只修改版本/URL/哈希时直接采用新清单；本地有自定义字段时保留本地修改，
若上游同时修改了同一非自动字段则报告冲突，默认不覆盖。

syncMode=script-only（默认）的应用只同步安装脚本等非版本字段，保留本地版本/URL/哈希，
上游仅修改版本字段时不会触发同步；使用 --sync-mode full 可完整同步上游清单。`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !all {
				return fail(2, fmt.Errorf("请指定软件名，或使用 --all"))
			}
			if check && dryRun {
				return fail(2, fmt.Errorf("--check 与 --dry-run 不能同时使用"))
			}
			lock, err := repo.AcquireLock()
			if err != nil {
				return fail(5, err)
			}
			defer lock.Release()
			if err := st.repo.Ensure(); err != nil {
				return fail(5, err)
			}
			if err := st.repo.Pull(); err != nil {
				return fail(5, err)
			}

			tracked, err := upstream.LoadAll(st.repo.Dir)
			if err != nil {
				return fail(5, err)
			}
			var targets []string
			if all {
				targets = upstream.Names(tracked)
			} else {
				targets = args
				for _, app := range targets {
					if _, ok := tracked[app]; !ok {
						return fail(4, fmt.Errorf("%s 未被上游跟踪，请先执行 scoop-sp manifest add <bucket>/<app> 或 scoop-sp manifest track <bucket>/<app>", app))
					}
				}
			}
			if len(targets) == 0 {
				terminal().Empty("没有已跟踪上游的清单")
				return nil
			}

			opts := syncOptions{
				check: check, dryRun: dryRun, force: force,
				validate: manifest.NewValidator(st.sc.SchemaPath),
			}
			raws := prefetchUpstreamManifests(targets, tracked)
			results := make([]syncResult, 0, len(targets))
			var synced []string
			conflicts, failures := 0, 0
			for i, app := range targets {
				res, ok := syncOneApp(app, tracked[app], opts, raws[i].raw, raws[i].err)
				results = append(results, res)
				switch res.Status {
				case "synced":
					if ok {
						synced = append(synced, app)
					}
				case "conflict":
					conflicts++
				case "error":
					failures++
				}
			}

			if !check && !dryRun && len(synced) > 0 {
				bucketDir := filepath.Join(st.repo.Dir, "bucket")
				readme := filepath.Join(st.repo.Dir, "README.md")
				if _, err := manifest.SyncReadme(readme, bucketDir); err != nil {
					fmt.Fprintf(os.Stderr, "  %s README 同步跳过: %v\n", ui.Yellow(st.color, "!"), err)
				}
				if err := st.repo.Add("bucket", "README.md", ".spcli"); err != nil {
					return fail(5, err)
				}
				msg := "chore(bucket): sync upstream manifests (" + strings.Join(synced, ", ") + ")"
				if err := st.repo.Commit(msg); err != nil {
					return fail(5, err)
				}
				if noPush {
					fmt.Printf("%s 已同步 %d 个清单并提交（--no-push，未推送）\n", ui.Green(st.color, "✓"), len(synced))
				} else if err := st.repo.Push(); err != nil {
					return fail(5, err)
				} else {
					fmt.Printf("%s 已同步 %d 个清单并推送\n", ui.Green(st.color, "✓"), len(synced))
					if _, ok := st.runner.LookPath("scoop"); ok {
						if err := st.runner.Stream("scoop", "update"); err != nil {
							fmt.Fprintf(os.Stderr, "  %s scoop update 失败（稍后可手动执行）: %v\n", ui.Yellow(st.color, "!"), err)
						}
					}
				}
			}

			if st.jsonOut {
				if err := ui.JSON(os.Stdout, results); err != nil {
					return err
				}
			} else {
				rows := make([][]string, 0, len(results))
				for _, r := range results {
					rows = append(rows, []string{r.App, r.Status, r.Detail})
				}
				terminal().Table("同步结果", []string{"App", "Status", "Detail"}, rows)
			}
			if conflicts > 0 {
				return fail(4, fmt.Errorf("上游同步存在 %d 个冲突，请处理冲突或使用 --force", conflicts))
			}
			if failures > 0 {
				return fail(5, fmt.Errorf("上游同步有 %d 个应用失败", failures))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "同步全部已跟踪应用")
	cmd.Flags().BoolVar(&check, "check", false, "只检查上游是否有变化，不修改文件")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "预览同步结果，不修改文件")
	cmd.Flags().BoolVar(&force, "force", false, "忽略本地修改和冲突，强制采用上游清单")
	cmd.Flags().BoolVar(&noPush, "no-push", false, "只提交到本地，不推送远端")
	return cmd
}

type syncOptions struct {
	check    bool
	dryRun   bool
	force    bool
	validate func([]byte) ([]string, []string)
}

type fetchedManifest struct {
	raw []byte
	err error
}

// prefetchUpstreamManifests downloads all target manifests concurrently so
// network latency overlaps instead of adding up across apps.
func prefetchUpstreamManifests(targets []string, tracked map[string]upstream.Source) []fetchedManifest {
	raws := make([]fetchedManifest, len(targets))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, app := range targets {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			raws[i].raw, raws[i].err = fetchUpstreamRaw(tracked[app])
		})
	}
	wg.Wait()
	return raws
}

func fetchUpstreamRaw(src upstream.Source) ([]byte, error) {
	ref, err := github.ParseRepoRef(src.Repo)
	if err != nil {
		return nil, fmt.Errorf("上游仓库无效: %v", err)
	}
	branch := src.Ref
	if branch == "" {
		branch = upstream.DefaultRef
	}
	return github.FetchRawFile(st.runner.Proxy, ref, branch, src.Path)
}

func syncOneApp(app string, src upstream.Source, opts syncOptions, raw []byte, fetchErr error) (syncResult, bool) {
	failRes := func(status, format string, args ...any) (syncResult, bool) {
		return syncResult{App: app, Status: status, Detail: fmt.Sprintf(format, args...)}, false
	}
	if fetchErr != nil {
		return failRes("error", "拉取上游清单失败: %v", fetchErr)
	}
	newHash := upstream.Hash(raw)
	if newHash == src.UpstreamSHA256 {
		return syncResult{App: app, Status: "up-to-date", Detail: src.Repo + "/" + src.Path}, true
	}
	scriptOnly := src.SyncMode == upstream.SyncModeScriptOnly
	var scriptMerge upstream.ScriptMergePlan
	changeLabel := "上游已修改"
	if scriptOnly {
		prepared, serr := upstream.PrepareScriptMerge(src.Baseline, raw)
		if serr != nil {
			return failRes("error", "比较上游脚本失败: %v", serr)
		}
		if !prepared.Changed() {
			return syncResult{
				App:    app,
				Status: "up-to-date",
				Detail: fmt.Sprintf("上游仅修改版本字段（script-only 忽略，%s -> %s）", upstream.ShortHash(src.UpstreamSHA256, 8), upstream.ShortHash(newHash, 8)),
			}, true
		}
		scriptMerge = prepared
		changeLabel = "上游安装脚本已修改"
	}
	hashDetail := fmt.Sprintf("%s (%s -> %s)", changeLabel, upstream.ShortHash(src.UpstreamSHA256, 8), upstream.ShortHash(newHash, 8))
	if opts.check {
		status := "changed"
		if scriptOnly {
			status = "script-changed"
		}
		return syncResult{App: app, Status: status, Detail: hashDetail}, true
	}

	localPath := manifestPathInRepo(app)
	local, err := os.ReadFile(localPath)
	if err != nil {
		return failRes("error", "读取本地清单失败: %v", err)
	}
	var merged []byte
	var conflicts []string
	if scriptOnly {
		merged, conflicts, err = scriptMerge.Merge(local, opts.force)
	} else if opts.force {
		merged = append([]byte(nil), raw...)
	} else {
		merged, conflicts, err = upstream.Merge(src.Baseline, local, raw)
	}
	if err != nil {
		return failRes("error", "合并上游清单失败: %v", err)
	}
	if len(conflicts) > 0 {
		return failRes("conflict", "本地与上游同时修改了字段: %s", strings.Join(conflicts, ", "))
	}
	if opts.dryRun {
		return syncResult{App: app, Status: "would-sync", Detail: hashDetail}, true
	}

	metaPath := upstream.MetadataPath(st.repo.Dir, app)
	oldMeta, _ := os.ReadFile(metaPath)
	restore := func() {
		_ = os.WriteFile(localPath, local, 0o644)
		if oldMeta == nil {
			_ = os.Remove(metaPath)
		} else {
			_ = os.WriteFile(metaPath, oldMeta, 0o644)
		}
	}
	if err := os.WriteFile(localPath, merged, 0o644); err != nil {
		restore()
		return failRes("error", "写入本地清单失败: %v", err)
	}
	if err := runCheckverToStderr(app); err != nil {
		restore()
		return failRes("error", "checkver 更新失败: %v", err)
	}
	updated, err := os.ReadFile(localPath)
	if err != nil {
		restore()
		return failRes("error", "读取更新后的清单失败: %v", err)
	}
	if errs, _ := opts.validate(updated); len(errs) > 0 {
		restore()
		return failRes("error", "同步后的清单校验失败: %s", strings.Join(errs, "; "))
	}
	src.UpstreamSHA256 = newHash
	src.Baseline = append([]byte(nil), raw...)
	src.SyncedAt = upstream.Now()
	if err := upstream.Save(st.repo.Dir, app, src); err != nil {
		restore()
		return failRes("error", "写入上游元数据失败: %v", err)
	}
	meta, _ := manifest.ReadMeta(localPath)
	return syncResult{App: app, Status: "synced", Detail: "version " + meta.Version}, true
}
