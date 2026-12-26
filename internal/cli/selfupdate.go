package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/github"
	"github.com/aascer39/spcli/internal/manifest"
	"github.com/aascer39/spcli/internal/selfupdate"
	"github.com/aascer39/spcli/internal/ui"
)

// Test seams for self-update; production values use the real platform and
// GitHub endpoint.
var (
	selfUpdateRepo       = github.RepoRef{Owner: "aascer39", Repo: "spcli"}
	selfUpdateAPIBase    = ""
	selfUpdateGOOS       = runtime.GOOS
	selfUpdateGOARCH     = runtime.GOARCH
	selfUpdateExecutable = os.Executable
	selfUpdateIsTerminal = func() bool { return ui.IsTerminal(os.Stdin) }
)

type selfUpdateResult struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Updated   bool   `json:"updated"`
	Asset     string `json:"asset,omitempty"`
	Path      string `json:"path"`
	Note      string `json:"note,omitempty"`
}

func newSelfUpdateCmd() *cobra.Command {
	var check, yes bool
	cmd := &cobra.Command{
		Use:   "self-update",
		Short: "更新 scoop-sp 自身到最新版本",
		Long: `从 GitHub Releases 检查并安装 scoop-sp 的最新版本。

  scoop-sp self-update --check   只检查是否有新版本
  scoop-sp self-update           确认后下载并替换当前可执行文件
  scoop-sp self-update --yes     跳过确认直接更新

更新包按当前架构选择 scoop-sp_<version>_windows_<arch>.zip，并用同版本的
checksums 文件校验 SHA256 后替换当前 exe。仅支持 Windows。
通过 Scoop 安装时，会创建新版本目录并切换 current 链接，同时更新版本记录，
无需再运行 scoop update scoop-sp。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSelfUpdate(check, yes)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "只检查是否有新版本，不下载或替换")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "跳过确认，直接更新")
	return cmd
}

func runSelfUpdate(check, yes bool) error {
	if selfUpdateGOOS != "windows" {
		return fail(1, fmt.Errorf("self-update 仅支持 Windows（当前系统: %s）", selfUpdateGOOS))
	}
	switch selfUpdateGOARCH {
	case "amd64", "arm64", "386":
	default:
		return fail(1, fmt.Errorf("不支持的架构: %s（支持 amd64 / arm64 / 386）", selfUpdateGOARCH))
	}

	exe, err := selfUpdateExecutable()
	if err != nil {
		return fail(5, fmt.Errorf("无法确定当前可执行文件路径: %w", err))
	}
	client := github.NewClient(st.runner, st.cfg.Github.UseGH, selfUpdateRepo, st.runner.Proxy)
	if selfUpdateAPIBase != "" {
		client.APIBase = selfUpdateAPIBase
	}
	rel, err := client.FetchLatestRelease()
	if err != nil {
		return fail(5, err)
	}

	latest := selfupdate.NormalizeVersion(rel.TagName)
	current := selfupdate.NormalizeVersion(Version)
	if current == "" {
		current = "dev"
	}
	result := selfUpdateResult{Current: current, Latest: latest, Path: exe}
	if !selfupdate.IsNewer(latest, current) {
		if st.jsonOut {
			_ = ui.JSON(os.Stdout, result)
		} else {
			terminal().Success("当前已是最新版本 %s", current)
		}
		return nil
	}

	result.Available = true
	zipName, sumsName := selfupdate.AssetNames(latest, selfUpdateGOARCH)
	result.Asset = zipName
	zipAsset, ok := findReleaseAsset(rel.Assets, zipName)
	if !ok {
		return fail(5, fmt.Errorf("Release %s 中缺少资产 %s", rel.TagName, zipName))
	}
	sumsAsset, ok := findReleaseAsset(rel.Assets, sumsName)
	if !ok {
		return fail(5, fmt.Errorf("Release %s 中缺少资产 %s", rel.TagName, sumsName))
	}

	if check || (st.jsonOut && !yes) {
		if st.jsonOut {
			_ = ui.JSON(os.Stdout, result)
		} else {
			fmt.Printf("发现新版本: %s -> %s（%s）\n", current, latest, zipName)
			fmt.Println("运行 scoop-sp self-update 进行更新")
		}
		return nil
	}
	if !yes {
		if !selfUpdateIsTerminal() {
			terminal().Empty("已取消（非交互终端，使用 --yes 跳过确认）")
			return nil
		}
		if !ui.Confirm(st.color, fmt.Sprintf("确认更新 scoop-sp %s -> %s？", current, latest)) {
			terminal().Empty("已取消")
			return nil
		}
	}

	tmpDir, err := os.MkdirTemp("", "scoop-sp-selfupdate-*")
	if err != nil {
		return fail(5, fmt.Errorf("创建临时目录失败: %w", err))
	}
	defer os.RemoveAll(tmpDir)

	sumsPath := filepath.Join(tmpDir, sumsName)
	if _, err := client.DownloadToFile(sumsAsset.BrowserDownloadURL, sumsPath); err != nil {
		return fail(5, fmt.Errorf("下载校验文件 %s 失败: %w", sumsName, err))
	}
	sumsData, err := os.ReadFile(sumsPath)
	if err != nil {
		return fail(5, fmt.Errorf("读取校验文件失败: %w", err))
	}
	checksums := selfupdate.ParseChecksums(string(sumsData))
	want, ok := checksums[zipName]
	if !ok {
		return fail(5, fmt.Errorf("校验文件 %s 中没有 %s 的 SHA256", sumsName, zipName))
	}
	zipPath := filepath.Join(tmpDir, zipName)
	got, err := client.DownloadToFile(zipAsset.BrowserDownloadURL, zipPath)
	if err != nil {
		return fail(5, fmt.Errorf("下载 %s 失败: %w", zipName, err))
	}
	if !strings.EqualFold(got, want) {
		return fail(5, fmt.Errorf("%s SHA256 校验失败: 期望 %s，实际 %s", zipName, want, got))
	}

	var leftover string
	scoopSynced := false
	if _, currentDir, _, ok := selfupdate.ScoopInstall(exe); ok {
		if err := selfupdate.SyncScoopInstall(currentDir, latest, zipPath, checksums, selfUpdateGOARCH); err != nil {
			return fail(5, fmt.Errorf("同步 Scoop 安装失败: %w", err))
		}
		scoopSynced = true
	} else {
		newExe, err := selfupdate.ExtractExecutable(zipPath, "scoop-sp.exe", filepath.Dir(exe))
		if err != nil {
			return fail(5, err)
		}
		leftover, err = selfupdate.ReplaceExecutable(exe, newExe)
		if err != nil {
			_ = os.Remove(newExe)
			return fail(5, err)
		}
	}

	result.Updated = true
	var notes []string
	if scoopSynced {
		notes = append(notes, fmt.Sprintf("已通过 Scoop 安装布局更新并同步版本记录为 %s。", latest))
	} else if looksLikeScoopInstall(exe) {
		notes = append(notes, "检测到通过 Scoop 安装，可稍后运行 scoop update scoop-sp 同步版本记录。")
	}
	if leftover != "" {
		notes = append(notes, fmt.Sprintf("旧版本文件保留在 %s，下次更新时会自动清理。", leftover))
	}
	result.Note = strings.Join(notes, " ")
	if st.jsonOut {
		_ = ui.JSON(os.Stdout, result)
		return nil
	}
	fmt.Printf("%s 已更新 scoop-sp %s -> %s\n", ui.Green(st.color, "✓"), current, latest)
	terminal().Field("路径", exe)
	for _, note := range notes {
		fmt.Println(note)
	}
	return nil
}

func findReleaseAsset(assets []github.Asset, name string) (github.Asset, bool) {
	for _, a := range assets {
		if a.Name == name {
			return a, true
		}
	}
	return github.Asset{}, false
}

func looksLikeScoopInstall(path string) bool {
	norm := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	return strings.Contains(norm, "/apps/scoop-sp/")
}

// personalBucketScoopSPVersion returns the newest scoop-sp version declared in
// the managed personal bucket, checking both the local bucket clone and the
// bucket registered in Scoop.
func personalBucketScoopSPVersion() string {
	personal := strings.TrimSpace(st.cfg.Bucket.Name)
	if personal == "" {
		return ""
	}
	var paths []string
	if st.repo != nil && strings.TrimSpace(st.repo.Dir) != "" {
		paths = append(paths, filepath.Join(st.repo.Dir, "bucket", "scoop-sp.json"))
	}
	if p, ok := st.sc.ManifestPath(personal, "scoop-sp"); ok {
		paths = append(paths, p)
	}
	best := ""
	for _, p := range paths {
		meta, err := manifest.ReadMeta(p)
		if err != nil {
			continue
		}
		v := selfupdate.NormalizeVersion(meta.Version)
		if v == "" {
			continue
		}
		if best == "" || selfupdate.IsNewer(v, best) {
			best = v
		}
	}
	return best
}

// maybeAutoSelfUpdate runs after `scoop-sp update`. When the managed personal
// bucket declares a newer scoop-sp than the running version, it self-updates
// and warns without failing the update command if that fails.
func maybeAutoSelfUpdate() {
	bucketVersion := personalBucketScoopSPVersion()
	if bucketVersion == "" {
		return
	}
	if !selfupdate.IsNewer(bucketVersion, Version) {
		return
	}
	fmt.Printf("检测到 %s bucket 中的 scoop-sp %s 比当前版本 %s 新，正在自我更新...\n",
		st.cfg.Bucket.Name, bucketVersion, Version)
	if err := runSelfUpdate(false, true); err != nil {
		fmt.Fprintf(os.Stderr, "  %s 自我更新失败（稍后可运行 scoop-sp self-update）: %v\n",
			ui.Yellow(st.color, "!"), err)
	}
}
