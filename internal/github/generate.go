package github

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var (
	appNameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*$`)
	versionRe   = regexp.MustCompile(`(?i)v?([0-9][0-9.\-]*)`)
	sha256HexRe = regexp.MustCompile(`^[a-f0-9]{64}$`)
	tokenRe     = regexp.MustCompile(`[^a-z0-9]+`)
)

// GenerateOptions controls GitHub manifest generation.
type GenerateOptions struct {
	// AppName overrides the manifest/software name. Defaults to the lowercased repository name.
	AppName string
	// Progress receives human-readable progress messages when non-nil.
	Progress func(string)
}

// Generated is the result of generating a manifest from a GitHub release.
type Generated struct {
	Name    string
	Version string
	Data    []byte
	Repo    *RepoInfo
	Release *Release
	// Assets maps Scoop architecture ("64bit", "32bit", "arm64") to the selected asset.
	Assets map[string]Asset
}

type selectedAsset struct {
	Arch       string
	Asset      Asset
	Hash       string
	ExtractDir string
	Bin        string
}

type archSpec struct {
	URL        string `json:"url"`
	Hash       string `json:"hash"`
	ExtractDir string `json:"extract_dir,omitempty"`
	Bin        string `json:"bin,omitempty"`
}

type archSet struct {
	A64   *archSpec `json:"64bit,omitempty"`
	A32   *archSpec `json:"32bit,omitempty"`
	Arm64 *archSpec `json:"arm64,omitempty"`
}

type autoArchSpec struct {
	URL        string `json:"url"`
	ExtractDir string `json:"extract_dir,omitempty"`
	Bin        string `json:"bin,omitempty"`
}

type autoArchSet struct {
	A64   *autoArchSpec `json:"64bit,omitempty"`
	A32   *autoArchSpec `json:"32bit,omitempty"`
	Arm64 *autoArchSpec `json:"arm64,omitempty"`
}

type autoDoc struct {
	Architecture autoArchSet `json:"architecture"`
}

type manifestDoc struct {
	Version      string  `json:"version"`
	Description  string  `json:"description"`
	Homepage     string  `json:"homepage"`
	License      string  `json:"license"`
	Architecture archSet `json:"architecture"`
	Checkver     any     `json:"checkver"`
	Autoupdate   autoDoc `json:"autoupdate"`
}

// Generate inspects the latest GitHub release and produces a Scoop manifest.
func Generate(client *Client, opts GenerateOptions) (*Generated, error) {
	var progressMu sync.Mutex
	progress := func(format string, args ...any) {
		if opts.Progress != nil {
			progressMu.Lock()
			opts.Progress(fmt.Sprintf(format, args...))
			progressMu.Unlock()
		}
	}

	progress("读取 GitHub 仓库 %s 与最新 Release ...", client.Ref)
	var (
		repo    *RepoInfo
		rel     *Release
		repoErr error
		relErr  error
		fetchWG sync.WaitGroup
	)
	fetchWG.Go(func() {
		repo, repoErr = client.FetchRepo()
	})
	fetchWG.Go(func() {
		rel, relErr = client.FetchLatestRelease()
	})
	fetchWG.Wait()
	if repoErr != nil {
		return nil, repoErr
	}
	if relErr != nil {
		return nil, relErr
	}

	version, tagTemplate, err := versionFromTag(rel.TagName)
	if err != nil {
		return nil, err
	}

	appName := strings.TrimSpace(opts.AppName)
	if appName == "" {
		appName = strings.ToLower(repo.Name)
	}
	if !appNameRe.MatchString(appName) {
		return nil, fmt.Errorf("%w: 软件名 %q 不合法（只允许小写字母、数字和 + . _ -，可用 --name 指定）", ErrUnsupported, appName)
	}

	progress("最新版本: %s（tag %s）", version, rel.TagName)

	selected, err := selectAssets(rel.Assets, repo.Name, appName)
	if err != nil {
		return nil, err
	}

	archOrder := []string{"64bit", "32bit", "arm64"}
	for _, arch := range archOrder {
		if a, ok := selected[arch]; ok {
			progress("选择 %s 资产: %s", arch, a.Name)
		}
	}

	tmpDir, err := os.MkdirTemp("", "scoop-sp-github-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	// Download and inspect each architecture's asset concurrently.
	type assetResult struct {
		entry selectedAsset
		err   error
	}
	results := make([]assetResult, len(archOrder))
	var assetWG sync.WaitGroup
	for i, arch := range archOrder {
		a, ok := selected[arch]
		if !ok {
			continue
		}
		assetWG.Go(func() {
			entry, err := buildAssetEntry(client, tmpDir, arch, a, appName, repo.Name, progress)
			results[i] = assetResult{entry: entry, err: err}
		})
	}
	assetWG.Wait()

	entries := map[string]selectedAsset{}
	for i, arch := range archOrder {
		if _, ok := selected[arch]; !ok {
			continue
		}
		if results[i].err != nil {
			return nil, results[i].err
		}
		entries[arch] = results[i].entry
	}

	data, err := buildManifest(client.Ref, repo, version, tagTemplate, entries)
	if err != nil {
		return nil, err
	}

	assets := make(map[string]Asset, len(entries))
	for arch, e := range entries {
		assets[arch] = e.Asset
	}
	return &Generated{
		Name:    appName,
		Version: version,
		Data:    data,
		Repo:    repo,
		Release: rel,
		Assets:  assets,
	}, nil
}

func buildAssetEntry(client *Client, tmpDir, arch string, a Asset, appName, repoName string, progress func(string, ...any)) (selectedAsset, error) {
	ext := strings.ToLower(filepath.Ext(a.Name))
	hash := digestHash(a.Digest)
	var localPath string
	if hash == "" || ext == ".zip" {
		localPath = filepath.Join(tmpDir, arch+"-"+safeFilename(a.Name))
		progress("下载 %s ...", a.Name)
		computed, err := client.DownloadToFile(a.BrowserDownloadURL, localPath)
		if err != nil {
			return selectedAsset{}, fmt.Errorf("下载 %s 失败: %w", a.Name, err)
		}
		if hash != "" && hash != computed {
			return selectedAsset{}, fmt.Errorf("%s 的 SHA256 与 GitHub digest 不一致: digest=%s downloaded=%s", a.Name, hash, computed)
		}
		hash = computed
	}
	if hash == "" {
		return selectedAsset{}, fmt.Errorf("无法获取 %s 的 SHA256", a.Name)
	}

	entry := selectedAsset{Arch: arch, Asset: a, Hash: hash}
	switch ext {
	case ".zip":
		extractDir, bin, err := inspectZip(localPath, appName, repoName, a.Name)
		if err != nil {
			return selectedAsset{}, fmt.Errorf("%s: %w", a.Name, err)
		}
		entry.ExtractDir = extractDir
		entry.Bin = bin
	case ".exe":
		entry.Bin = a.Name
	default:
		return selectedAsset{}, fmt.Errorf("%w: 不支持的资产类型 %s", ErrUnsupported, a.Name)
	}
	return entry, nil
}

func versionFromTag(tag string) (version, tagTemplate string, err error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return "", "", fmt.Errorf("Release tag 为空")
	}
	loc := versionRe.FindStringSubmatchIndex(tag)
	if loc == nil {
		return "", "", fmt.Errorf("无法从 Release tag %q 提取版本号", tag)
	}
	start := loc[2]
	version = strings.TrimRight(tag[start:loc[3]], ".-")
	if version == "" {
		return "", "", fmt.Errorf("无法从 Release tag %q 提取版本号", tag)
	}
	tagTemplate = tag[:start] + "$version" + tag[start+len(version):]
	return version, tagTemplate, nil
}

func digestHash(d string) string {
	d = strings.TrimSpace(strings.ToLower(d))
	d = strings.TrimPrefix(d, "sha256:")
	if sha256HexRe.MatchString(d) {
		return d
	}
	return ""
}

func safeFilename(name string) string {
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "/", "_")
	if name == "" {
		return "asset"
	}
	return name
}

type assetCandidate struct {
	arch         string
	asset        Asset
	explicitWin  bool
	explicitArch bool
	score        int
}

// selectAssets picks at most one Windows asset per Scoop architecture.
func selectAssets(assets []Asset, repoName, appName string) (map[string]Asset, error) {
	hasOtherPlatform := false
	for _, a := range assets {
		if isOtherPlatform(a.Name) && !isExplicitWindows(a.Name) {
			hasOtherPlatform = true
			break
		}
	}

	var candidates []assetCandidate
	for _, a := range assets {
		if c, ok := classifyAsset(a, repoName, appName); ok {
			if hasOtherPlatform && !c.explicitWin {
				continue
			}
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		names := make([]string, 0, len(assets))
		for _, a := range assets {
			names = append(names, a.Name)
		}
		return nil, fmt.Errorf("%w: Release 中没有可用的 Windows .zip/.exe 资产（共 %d 个: %s）",
			ErrUnsupported, len(assets), strings.Join(names, ", "))
	}

	best := map[string]assetCandidate{}
	for _, c := range candidates {
		b, ok := best[c.arch]
		if !ok || betterCandidate(c, b) {
			best[c.arch] = c
		}
	}
	out := make(map[string]Asset, len(best))
	for arch, c := range best {
		out[arch] = c.asset
	}
	return out, nil
}

func betterCandidate(a, b assetCandidate) bool {
	if a.explicitWin != b.explicitWin {
		return a.explicitWin
	}
	if a.explicitArch != b.explicitArch {
		return a.explicitArch
	}
	if a.score != b.score {
		return a.score > b.score
	}
	return a.asset.Name < b.asset.Name
}

func classifyAsset(a Asset, repoName, appName string) (assetCandidate, bool) {
	ext := strings.ToLower(filepath.Ext(a.Name))
	if ext != ".zip" && ext != ".exe" {
		return assetCandidate{}, false
	}
	lower := strings.ToLower(a.Name)
	tokens := nameTokens(lower)
	if hasAnyToken(tokens, "checksum", "checksums", "sha256", "sha512", "sums", "sig", "asc", "sbom", "pdb", "symbols", "symbol", "source", "src") {
		return assetCandidate{}, false
	}
	// A bare .exe is treated as a portable binary; reject installers.
	if ext == ".exe" && (strings.Contains(lower, "setup") || hasAnyToken(tokens, "installer", "install")) {
		return assetCandidate{}, false
	}

	win := isExplicitWindows(a.Name)
	other := isOtherPlatform(a.Name)
	if other && !win {
		return assetCandidate{}, false
	}

	arch := ""
	explicitArch := true
	switch {
	case strings.Contains(lower, "arm64") || strings.Contains(lower, "aarch64"):
		arch = "arm64"
	case containsAny(lower, "amd64", "x86_64", "x86-64", "x64", "win64", "64bit", "64-bit"):
		arch = "64bit"
	case containsAny(lower, "386", "i386", "i686", "win32", "32bit", "32-bit") || hasToken(tokens, "x86"):
		arch = "32bit"
	default:
		arch = "64bit"
		explicitArch = false
	}

	score := 0
	if win {
		score += 100
	}
	if explicitArch {
		score += 20
	}
	if hasAnyToken(tokens, "portable", "standalone") {
		score += 5
	}
	if ext == ".zip" {
		score += 2
	} else {
		score += 1
	}
	if strings.Contains(lower, strings.ToLower(appName)) || strings.Contains(lower, strings.ToLower(repoName)) {
		score += 10
	}
	if hasAnyToken(tokens, "debug", "test", "tests", "sample", "samples") {
		score -= 15
	}

	return assetCandidate{
		arch:         arch,
		asset:        a,
		explicitWin:  win,
		explicitArch: explicitArch,
		score:        score,
	}, true
}

func isExplicitWindows(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".exe") {
		return true
	}
	tokens := nameTokens(lower)
	return hasAnyToken(tokens, "windows", "win", "win32", "win64", "mingw", "msvc")
}

func isOtherPlatform(name string) bool {
	lower := strings.ToLower(name)
	tokens := nameTokens(lower)
	return hasAnyToken(tokens, "linux", "darwin", "macos", "osx", "mac", "freebsd", "openbsd", "netbsd", "android", "ios", "solaris", "illumos", "appimage", "deb", "rpm", "apk")
}

func nameTokens(lower string) map[string]bool {
	tokens := map[string]bool{}
	for _, t := range tokenRe.Split(lower, -1) {
		if t != "" {
			tokens[t] = true
		}
	}
	return tokens
}

func hasAnyToken(tokens map[string]bool, names ...string) bool {
	return hasToken(tokens, names...)
}

func hasToken(tokens map[string]bool, names ...string) bool {
	for _, n := range names {
		if tokens[n] {
			return true
		}
	}
	return false
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// inspectZip determines extract_dir and the primary executable inside a zip.
func inspectZip(zipPath, appName, repoName, assetName string) (extractDir, bin string, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", "", fmt.Errorf("%w: 打开压缩包失败: %v", ErrUnsupported, err)
	}
	defer zr.Close()

	var files []string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ReplaceAll(f.Name, "\\", "/")
		name = strings.TrimPrefix(name, "./")
		name = strings.TrimLeft(name, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if strings.HasPrefix(name, "__MACOSX/") || strings.Contains(name, "/__MACOSX/") || strings.HasSuffix(name, ".DS_Store") {
			continue
		}
		files = append(files, name)
	}
	if len(files) == 0 {
		return "", "", fmt.Errorf("%w: 压缩包为空", ErrUnsupported)
	}

	first := ""
	sameTop := true
	hasRootFile := false
	for _, f := range files {
		parts := strings.SplitN(f, "/", 2)
		if len(parts) == 1 {
			hasRootFile = true
			break
		}
		if first == "" {
			first = parts[0]
		} else if parts[0] != first {
			sameTop = false
			break
		}
	}
	if !hasRootFile && sameTop && first != "" {
		extractDir = first
	}

	relFiles := make([]string, 0, len(files))
	for _, f := range files {
		if extractDir != "" {
			f = strings.TrimPrefix(f, extractDir+"/")
		}
		relFiles = append(relFiles, f)
	}

	type exeCandidate struct {
		rel   string
		score int
	}
	assetTokens := nameTokens(strings.ToLower(assetName))
	appLower := strings.ToLower(appName)
	repoLower := strings.ToLower(repoName)
	var exes []exeCandidate
	for _, f := range relFiles {
		if !strings.HasSuffix(strings.ToLower(f), ".exe") {
			continue
		}
		base := path.Base(f)
		stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
		score := 0
		switch {
		case stem == appLower || stem == repoLower:
			score += 100
		case len(stem) >= 2 && assetTokens[stem]:
			// The executable name appears in the release asset name, e.g.
			// nvim-win64.zip -> bin/nvim.exe.
			score += 80
		case len(stem) >= 3 && (strings.Contains(appLower, stem) || strings.Contains(stem, appLower)):
			score += 40
		}
		switch strings.Count(f, "/") {
		case 0:
			score += 20
		case 1:
			score += 10
		default:
			score += 5
		}
		for _, bad := range []string{"unins", "uninstall", "updater", "update", "crash", "reporter", "helper", "setup", "install", "elevate"} {
			if strings.Contains(stem, bad) {
				score -= 60
				break
			}
		}
		score -= len(f)
		exes = append(exes, exeCandidate{rel: f, score: score})
	}
	if len(exes) == 0 {
		return "", "", fmt.Errorf("%w: 压缩包中没有找到 .exe 文件", ErrUnsupported)
	}
	slices.SortFunc(exes, func(a, b exeCandidate) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.rel, b.rel)
	})
	return extractDir, exes[0].rel, nil
}

func tagRegexFromTemplate(tmpl string) string {
	parts := strings.Split(tmpl, "$version")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return strings.Join(parts, `([0-9][0-9A-Za-z.+-]*)`)
}

func buildManifest(ref RepoRef, repo *RepoInfo, version, tagTemplate string, entries map[string]selectedAsset) ([]byte, error) {
	desc := strings.TrimSpace(repo.Description)
	if desc == "" {
		desc = repo.Name
	}
	homepage := strings.TrimSpace(repo.HTMLURL)
	if homepage == "" {
		homepage = "https://github.com/" + ref.String()
	}
	license := "Unknown"
	if repo.License != nil {
		if s := strings.TrimSpace(repo.License.SPDXID); s != "" && !strings.EqualFold(s, "NOASSERTION") {
			license = s
		} else if n := strings.TrimSpace(repo.License.Name); n != "" {
			license = n
		}
	}

	doc := manifestDoc{
		Version:     version,
		Description: desc,
		Homepage:    homepage,
		License:     license,
		Checkver:    "github",
	}
	// Scoop's default "checkver": "github" regex only understands tags of the
	// form 1.2.3 or v1.2.3. For prefixed tags (e.g. jq-1.8.2), emit an explicit
	// regex so checkver/autoupdate keep working.
	if tagTemplate != "$version" && tagTemplate != "v$version" && tagTemplate != "V$version" {
		doc.Checkver = map[string]any{
			"github": homepage,
			"regex":  tagRegexFromTemplate(tagTemplate),
		}
	}

	for arch, e := range entries {
		assetTmpl := strings.ReplaceAll(e.Asset.Name, version, "$version")
		urlTmpl := fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s",
			ref.Owner, ref.Repo, tagTemplate, assetTmpl)
		currentURL := e.Asset.BrowserDownloadURL
		if currentURL == "" {
			currentURL = strings.ReplaceAll(urlTmpl, "$version", version)
		}

		spec := &archSpec{
			URL:        currentURL,
			Hash:       e.Hash,
			ExtractDir: e.ExtractDir,
			Bin:        e.Bin,
		}
		auto := &autoArchSpec{URL: urlTmpl}
		if e.ExtractDir != "" && strings.Contains(e.ExtractDir, version) {
			auto.ExtractDir = strings.ReplaceAll(e.ExtractDir, version, "$version")
		}
		if e.Bin != "" && strings.Contains(e.Bin, version) {
			auto.Bin = strings.ReplaceAll(e.Bin, version, "$version")
		}

		switch arch {
		case "64bit":
			doc.Architecture.A64 = spec
			doc.Autoupdate.Architecture.A64 = auto
		case "32bit":
			doc.Architecture.A32 = spec
			doc.Autoupdate.Architecture.A32 = auto
		case "arm64":
			doc.Architecture.Arm64 = spec
			doc.Autoupdate.Architecture.Arm64 = auto
		}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
