package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/github"
	"github.com/aascer39/spcli/internal/manifest"
	"github.com/aascer39/spcli/internal/repo"
	"github.com/aascer39/spcli/internal/ui"
	"github.com/aascer39/spcli/internal/upstream"
)

var appNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*$`)

func newManifestCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "manifest",
		Short: "维护个人 bucket 仓库中的清单（add / update / sync / validate / list）",
	}
	cmd.AddCommand(
		newManifestAddCmd(),
		newManifestUpdateCmd(),
		newManifestSyncCmd(),
		newManifestTrackCmd(),
		newManifestValidateCmd(),
		newManifestListCmd(),
	)
	return cmd
}

func runCheckver(app string) error {
	script := filepath.Join(st.repo.Dir, "bin", "checkver.ps1")
	args := []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}
	if app != "" {
		args = append(args, "-App", app)
	}
	args = append(args, "-Update")
	return st.runner.StreamDir(st.repo.Dir, "pwsh", args...)
}

func validateManifest(data []byte, name string) (errs, warns []string) {
	errs, warns = manifest.Validate(data)
	if len(errs) > 0 {
		return errs, warns
	}
	if schemaPath := st.sc.SchemaPath(); schemaPath != "" {
		if ran, serrs := manifest.SchemaValidate(data, schemaPath); ran && len(serrs) > 0 {
			errs = append(errs, serrs...)
		}
	}
	return errs, warns
}

func fetchURL(raw string) ([]byte, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if st.runner.Proxy != "" {
		if pu, err := url.Parse(st.runner.Proxy); err == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{Timeout: 60 * time.Second, Transport: transport}
	resp, err := client.Get(raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

func newManifestAddCmd() *cobra.Command {
	var fromBucket, githubRepo, name, repoOverride, refOverride, syncMode string
	var noPush, verify, noTrack bool
	cmd := &cobra.Command{
		Use:   "add <manifest.json|url|bucket/app>",
		Short: "添加清单到个人 bucket 仓库",
		Long: `把一份清单加入个人 bucket 仓库并推送到远端。

流程：拉取仓库 → 写入 bucket/<name>.json → 校验（结构 + Scoop schema）
→ 运行 checkver -Update 补全版本/哈希 → 同步 README 软件表 → 提交并推送。

可以从上游 bucket 复制清单（自动记录上游跟踪信息，后续可用 manifest sync 检查更新）：
  scoop-sp manifest add extras/magpie-ai
  scoop-sp manifest add extras/magpie-ai --sync-mode script-only
  scoop-sp manifest add --from-bucket main/uv
  scoop-sp manifest add extras/some-app --name someapp --repo owner/repo

也可以直接从 GitHub 仓库的最新 Release 生成清单：
  scoop-sp manifest add --github BurntSushi/ripgrep
  scoop-sp manifest add --github https://github.com/junegunn/fzf --name fzf`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if fromBucket == "" && githubRepo == "" && len(args) == 1 {
				if _, _, ok := parseBucketApp(args[0]); ok && !looksLikePath(args[0]) {
					fromBucket = args[0]
					args = nil
				}
			}
			sources := 0
			if len(args) > 0 {
				sources++
			}
			if fromBucket != "" {
				sources++
			}
			if githubRepo != "" {
				sources++
			}
			if sources == 0 {
				return fail(2, fmt.Errorf("请提供清单文件/URL，或使用 <bucket>/<app>、--from-bucket <bucket/app> 或 --github <owner/repo>"))
			}
			if sources > 1 {
				return fail(2, fmt.Errorf("清单来源只能三选一：位置参数、--from-bucket、--github"))
			}
			mode, merr := upstream.NormalizeSyncMode(syncMode)
			if merr != nil {
				return fail(2, merr)
			}
			if mode != "" && (fromBucket == "" || noTrack) {
				return fail(2, fmt.Errorf("--sync-mode 仅能与从上游 bucket 复制并记录跟踪一起使用"))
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
			bucketDir := filepath.Join(st.repo.Dir, "bucket")
			if err := os.MkdirAll(bucketDir, 0o755); err != nil {
				return fail(5, err)
			}

			var data []byte
			var defaultName string
			var trackedSource *upstream.Source
			if githubRepo != "" {
				ref, perr := github.ParseRepoRef(githubRepo)
				if perr != nil {
					return fail(2, perr)
				}
				client := github.NewClient(st.runner, st.cfg.Github.UseGH, ref, st.runner.Proxy)
				gen, gerr := github.Generate(client, github.GenerateOptions{
					AppName: name,
					Progress: func(msg string) {
						terminal().Step("%s", msg)
					},
				})
				if gerr != nil {
					if errors.Is(gerr, github.ErrUnsupported) {
						return fail(4, fmt.Errorf("从 GitHub 生成清单失败: %w", gerr))
					}
					return fail(5, fmt.Errorf("从 GitHub 生成清单失败: %w", gerr))
				}
				data = gen.Data
				defaultName = gen.Name
				terminal().Success("已生成清单: %s %s（%d 个架构）", gen.Name, gen.Version, len(gen.Assets))
			} else if fromBucket != "" {
				srcBucket, app, ok := parseBucketApp(fromBucket)
				if !ok {
					return fail(2, fmt.Errorf("--from-bucket 格式应为 <bucket>/<app>"))
				}
				src, raw, ferr := fetchUpstreamManifest(srcBucket, app, repoOverride, refOverride)
				if ferr != nil {
					return fail(5, fmt.Errorf("从上游 %s 拉取 %s 清单失败: %w", srcBucket, app, ferr))
				}
				data = raw
				defaultName = app
				if !noTrack {
					src.SyncMode = mode
					trackedSource = &src
				}
				terminal().Success("已从上游 %s/%s 拉取清单: %s", srcBucket, app, src.Path)
			} else {
				src := args[0]
				if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
					data, err = fetchURL(src)
					if err != nil {
						return fail(5, fmt.Errorf("下载清单失败: %w", err))
					}
					if u, perr := url.Parse(src); perr == nil {
						defaultName = strings.TrimSuffix(filepath.Base(u.Path), ".json")
					}
				} else {
					data, err = os.ReadFile(src)
					if err != nil {
						return fail(5, fmt.Errorf("读取清单失败: %w", err))
					}
					defaultName = strings.TrimSuffix(filepath.Base(src), ".json")
				}
			}
			if name != "" {
				defaultName = name
			}
			if !appNameRe.MatchString(defaultName) {
				return fail(2, fmt.Errorf("软件名不合法: %q（只允许小写字母、数字和 + . _ -）", defaultName))
			}

			relPath := filepath.ToSlash(filepath.Join("bucket", defaultName+".json"))
			dest := filepath.Join(bucketDir, defaultName+".json")
			if _, err := os.Stat(dest); err == nil {
				return fail(4, fmt.Errorf("bucket/%s.json 已存在，如需更新请执行 scoop-sp manifest update %s", defaultName, defaultName))
			}
			if err := os.WriteFile(dest, data, 0o644); err != nil {
				return fail(5, err)
			}
			rolledBack := false
			metaRel := upstream.MetadataRelPath(defaultName)
			metaPath := upstream.MetadataPath(st.repo.Dir, defaultName)
			rollback := func() {
				if rolledBack {
					return
				}
				rolledBack = true
				_ = os.Remove(dest)
				if trackedSource != nil {
					_ = os.Remove(metaPath)
				}
				st.repo.RestorePaths("README.md")
			}

			terminal().Step("校验清单 %s...", defaultName)
			if errs, warns := validateManifest(data, defaultName); len(errs) > 0 {
				rollback()
				for _, e := range errs {
					fmt.Fprintf(os.Stderr, "  %s %s\n", ui.Red(st.color, "✗"), e)
				}
				return fail(4, fmt.Errorf("清单校验失败"))
			} else {
				for _, w := range warns {
					fmt.Fprintf(os.Stderr, "  %s %s\n", ui.Yellow(st.color, "!"), w)
				}
			}

			terminal().Step("运行 checkver -Update 补全 %s 的版本与哈希...", defaultName)
			if err := runCheckver(defaultName); err != nil {
				rollback()
				return fail(4, fmt.Errorf("checkver 更新失败: %w", err))
			}

			updated, err := os.ReadFile(dest)
			if err != nil {
				rollback()
				return fail(5, err)
			}
			if errs, _ := validateManifest(updated, defaultName); len(errs) > 0 {
				rollback()
				for _, e := range errs {
					fmt.Fprintf(os.Stderr, "  %s %s\n", ui.Red(st.color, "✗"), e)
				}
				return fail(4, fmt.Errorf("checkver 更新后的清单校验失败"))
			}

			readme := filepath.Join(st.repo.Dir, "README.md")
			if _, err := manifest.SyncReadme(readme, bucketDir); err != nil {
				fmt.Fprintf(os.Stderr, "  %s README 同步跳过: %v\n", ui.Yellow(st.color, "!"), err)
			}

			if trackedSource != nil {
				if err := upstream.Save(st.repo.Dir, defaultName, *trackedSource); err != nil {
					rollback()
					return fail(5, fmt.Errorf("写入上游跟踪元数据失败: %w", err))
				}
			}

			if verify {
				terminal().Step("本地试装验证...")
				if err := st.runner.Stream("scoop", "install", dest); err != nil {
					rollback()
					return fail(execx.ExitCode(err), fmt.Errorf("本地试装失败"))
				}
			}

			addPaths := []string{relPath, "README.md"}
			if trackedSource != nil {
				addPaths = append(addPaths, metaRel)
			}
			if err := st.repo.Add(addPaths...); err != nil {
				rollback()
				return fail(5, err)
			}
			if err := st.repo.Commit("feat(bucket): add " + defaultName); err != nil {
				rollback()
				return fail(5, err)
			}

			meta, _ := manifest.ReadMeta(dest)
			pushed := false
			if !noPush {
				if err := st.repo.Push(); err != nil {
					return fail(5, err)
				}
				pushed = true
			}
			fmt.Printf("%s 已添加 %s %s（%s）\n", ui.Green(st.color, "✓"), defaultName, meta.Version, relPath)
			if pushed {
				terminal().Step("推送完成，同步本机 Scoop bucket...")
				if err := st.runner.Stream("scoop", "update"); err != nil {
					fmt.Fprintf(os.Stderr, "  %s scoop update 失败（稍后可手动执行）: %v\n", ui.Yellow(st.color, "!"), err)
				}
			} else {
				terminal().Success("未推送（--no-push），改动已提交到本地仓库")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&fromBucket, "from-bucket", "", "从上游 bucket 复制清单，格式 <bucket>/<app>")
	cmd.Flags().StringVar(&githubRepo, "github", "", "从 GitHub 仓库最新 Release 自动生成清单，格式 owner/repo 或仓库 URL")
	cmd.Flags().StringVar(&name, "name", "", "指定软件名（默认取文件名或仓库名）")
	cmd.Flags().StringVar(&repoOverride, "repo", "", "上游 bucket 对应的 GitHub 仓库（owner/repo），用于非内置 bucket")
	cmd.Flags().StringVar(&refOverride, "ref", "", "上游仓库分支/引用（默认 HEAD，跟随默认分支）")
	cmd.Flags().StringVar(&syncMode, "sync-mode", "", "上游同步模式：script-only（默认，仅同步安装脚本，保留本地版本/URL/哈希）或 full（完整同步）")
	cmd.Flags().BoolVar(&noTrack, "no-track", false, "从上游 bucket 复制时不记录上游跟踪信息")
	cmd.Flags().BoolVar(&noPush, "no-push", false, "只提交到本地，不推送远端")
	cmd.Flags().BoolVar(&verify, "verify", false, "推送前本地试装验证")
	return cmd
}

func newManifestUpdateCmd() *cobra.Command {
	var all, noPush bool
	cmd := &cobra.Command{
		Use:   "update [app...]",
		Short: "运行 checkver -Update 刷新清单版本与哈希",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !all {
				return fail(2, fmt.Errorf("请指定软件名，或使用 --all"))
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

			if all {
				if err := runCheckver(""); err != nil {
					return fail(4, fmt.Errorf("checkver 失败: %w", err))
				}
			} else {
				for _, app := range args {
					if _, err := os.Stat(manifestPathInRepo(app)); err != nil {
						return fail(4, fmt.Errorf("bucket/%s.json 不存在", app))
					}
					if err := runCheckver(app); err != nil {
						return fail(4, fmt.Errorf("checkver %s 失败: %w", app, err))
					}
				}
			}

			changed, err := st.repo.HasChanges()
			if err != nil {
				return fail(5, err)
			}
			if !changed {
				terminal().Success("所有清单均为最新版本")
				return nil
			}

			bucketDir := filepath.Join(st.repo.Dir, "bucket")
			readme := filepath.Join(st.repo.Dir, "README.md")
			if _, err := manifest.SyncReadme(readme, bucketDir); err != nil {
				fmt.Fprintf(os.Stderr, "  %s README 同步跳过: %v\n", ui.Yellow(st.color, "!"), err)
			}
			if err := st.repo.Add("bucket", "README.md"); err != nil {
				return fail(5, err)
			}
			if err := st.repo.Commit("chore(bucket): update manifests"); err != nil {
				return fail(5, err)
			}
			if noPush {
				terminal().Success("清单已更新并提交（--no-push，未推送）")
				return nil
			}
			if err := st.repo.Push(); err != nil {
				return fail(5, err)
			}
			fmt.Printf("%s 清单更新已推送\n", ui.Green(st.color, "✓"))
			if err := st.runner.Stream("scoop", "update"); err != nil {
				fmt.Fprintf(os.Stderr, "  %s scoop update 失败（稍后可手动执行）: %v\n", ui.Yellow(st.color, "!"), err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "更新全部清单")
	cmd.Flags().BoolVar(&noPush, "no-push", false, "只提交到本地，不推送远端")
	return cmd
}

func newManifestValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate [app...]",
		Short: "校验仓库内清单（结构 + Scoop schema）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !st.repo.Exists() {
				return fail(5, fmt.Errorf("本地仓库不存在: %s", st.repo.Dir))
			}
			bucketDir := filepath.Join(st.repo.Dir, "bucket")
			names := args
			if len(names) == 0 {
				entries, err := os.ReadDir(bucketDir)
				if err != nil {
					return fail(5, err)
				}
				for _, e := range entries {
					if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
						names = append(names, strings.TrimSuffix(e.Name(), ".json"))
					}
				}
				slices.Sort(names)
			}
			if len(names) == 0 {
				terminal().Empty("没有可校验的清单")
				return nil
			}

			failed := 0
			for _, n := range names {
				path := filepath.Join(bucketDir, n+".json")
				data, err := os.ReadFile(path)
				if err != nil {
					failed++
					fmt.Printf("%s %s: 读取失败: %v\n", ui.Red(st.color, "✗"), n, err)
					continue
				}
				errs, warns := validateManifest(data, n)
				if len(errs) > 0 {
					failed++
					fmt.Printf("%s %s\n", ui.Red(st.color, "✗"), n)
					for _, e := range errs {
						fmt.Printf("    - %s\n", e)
					}
				} else {
					fmt.Printf("%s %s\n", ui.Green(st.color, "✓"), n)
					for _, w := range warns {
						fmt.Printf("    %s %s\n", ui.Yellow(st.color, "!"), w)
					}
				}
			}
			if failed > 0 {
				return fail(4, fmt.Errorf("%d 个清单校验失败", failed))
			}
			terminal().Success("全部通过（%d 个清单）", len(names))
			return nil
		},
	}
}

func newManifestListCmd() *cobra.Command {
	var showUpstream bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "列出本地仓库中的清单",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !st.repo.Exists() {
				return fail(5, fmt.Errorf("本地仓库不存在: %s", st.repo.Dir))
			}
			bucketDir := filepath.Join(st.repo.Dir, "bucket")
			entries, err := os.ReadDir(bucketDir)
			if err != nil {
				return fail(5, err)
			}
			var metas []manifest.Meta
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
					continue
				}
				name := strings.TrimSuffix(e.Name(), ".json")
				meta, err := manifest.ReadMeta(filepath.Join(bucketDir, e.Name()))
				if err != nil {
					continue
				}
				meta.Name = name
				metas = append(metas, meta)
			}
			slices.SortFunc(metas, func(a, b manifest.Meta) int { return cmp.Compare(a.Name, b.Name) })

			if showUpstream {
				tracked, err := upstream.LoadAll(st.repo.Dir)
				if err != nil {
					return fail(5, err)
				}
				if st.jsonOut {
					type row struct {
						Name        string `json:"name"`
						Version     string `json:"version"`
						Bucket      string `json:"upstreamBucket,omitempty"`
						Repo        string `json:"upstreamRepo,omitempty"`
						Path        string `json:"upstreamPath,omitempty"`
						SyncMode    string `json:"syncMode,omitempty"`
						SyncedAt    string `json:"syncedAt,omitempty"`
						Description string `json:"description"`
					}
					rows := make([]row, 0, len(metas))
					for _, m := range metas {
						r := row{Name: m.Name, Version: m.Version, Description: m.Description}
						if s, ok := tracked[m.Name]; ok {
							r.Bucket, r.Repo, r.Path, r.SyncedAt = s.Bucket, s.Repo, s.Path, s.SyncedAt
							r.SyncMode = s.SyncMode
						}
						rows = append(rows, r)
					}
					return ui.JSON(os.Stdout, rows)
				}
				rows := make([][]string, 0, len(metas))
				for _, m := range metas {
					up := "-"
					mode := "-"
					synced := "-"
					if s, ok := tracked[m.Name]; ok {
						up = s.Bucket + " (" + s.Repo + "/" + s.Path + ")"
						mode = s.SyncMode
						if mode == "" {
							mode = upstream.DefaultSyncMode
						}
						if s.SyncedAt != "" {
							synced = s.SyncedAt
						}
					}
					rows = append(rows, []string{m.Name, m.Version, up, mode, synced})
				}
				terminal().Table("上游跟踪", []string{"Name", "Version", "Upstream", "Mode", "SyncedAt"}, rows)
				return nil
			}

			if st.jsonOut {
				type row struct {
					Name        string `json:"name"`
					Version     string `json:"version"`
					Checkver    bool   `json:"checkver"`
					Autoupdate  bool   `json:"autoupdate"`
					Description string `json:"description"`
				}
				rows := make([]row, 0, len(metas))
				for _, m := range metas {
					rows = append(rows, row{m.Name, m.Version, m.HasCheckver, m.HasAutoupdate, m.Description})
				}
				return ui.JSON(os.Stdout, rows)
			}
			rows := make([][]string, 0, len(metas))
			for _, m := range metas {
				rows = append(rows, []string{
					m.Name, m.Version,
					yesNo(m.HasCheckver), yesNo(m.HasAutoupdate),
					shortText(m.Description, 55),
				})
			}
			terminal().Table("软件清单", []string{"Name", "Version", "checkver", "autoupdate", "Description"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&showUpstream, "upstream", false, "显示上游跟踪信息")
	return cmd
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
