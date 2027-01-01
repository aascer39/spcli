package scoop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/aascer39/spcli/internal/manifest"
)

// InfoResult describes an app's local installation and local manifest state.
// ManifestStatus is one of "ok", "missing", "error" or "unknown".
type InfoResult struct {
	App              string   `json:"app"`
	Installed        bool     `json:"installed"`
	InstallUnknown   bool     `json:"installUnknown,omitempty"`
	InstallError     string   `json:"installError,omitempty"`
	Failed           bool     `json:"failed,omitempty"`
	Global           bool     `json:"global,omitempty"`
	InstalledVersion string   `json:"installedVersion,omitempty"`
	Architecture     string   `json:"architecture,omitempty"`
	Hold             bool     `json:"hold,omitempty"`
	Source           string   `json:"source,omitempty"`
	Bucket           string   `json:"bucket,omitempty"`
	URL              string   `json:"url,omitempty"`
	Deprecated       bool     `json:"deprecated,omitempty"`
	ManifestStatus   string   `json:"manifestStatus"`
	ManifestError    string   `json:"manifestError,omitempty"`
	ManifestSource   string   `json:"manifestSource,omitempty"`
	ManifestPath     string   `json:"manifestPath,omitempty"`
	ManifestVersion  string   `json:"manifestVersion,omitempty"`
	Description      string   `json:"description,omitempty"`
	Homepage         string   `json:"homepage,omitempty"`
	Depends          []string `json:"depends"`
	Candidates       []string `json:"candidates,omitempty"`
}

// SplitAppSpec splits "bucket/app" (or bucket\app) into bucket and app.
func SplitAppSpec(spec string) (bucket, app string) {
	spec = strings.TrimSpace(spec)
	if i := strings.LastIndexAny(spec, `/\`); i >= 0 {
		return spec[:i], spec[i+1:]
	}
	return "", spec
}

// Info collects local installation metadata and manifest information for an
// app name or bucket/app spec. It never reads remote manifests or makes
// network requests: remote URL installs are reported as unknown. UNC roots,
// global roots and explicit bucket specs are skipped before any filesystem
// access (including portable config/proxy initialization).
func (s *Scoop) Info(spec string) InfoResult {
	bucket, app := SplitAppSpec(spec)
	res := InfoResult{App: app, Depends: []string{}}
	root := s.effectiveRoot()
	if isUNCPath(root) {
		res.InstallUnknown = true
		res.InstallError = fmt.Sprintf("Scoop 根目录为 UNC 路径，未访问: %s", root)
		res.ManifestStatus = "unknown"
		res.ManifestError = "Scoop 根目录为 UNC 路径，未访问"
		return res
	}
	cfg := readScoopConfigForRoot(root)
	opts := statusOptionsFromConfig(cfg)

	var inst *InstalledApp
	installStatFailed := false
	globalUNC := ""
	dirs := []appDir{{path: filepath.Join(root, "apps")}}
	if g := globalRootFrom(cfg); g != "" {
		if isUNCPath(g) {
			globalUNC = g
		} else if !samePath(g, root) {
			dirs = append(dirs, appDir{path: filepath.Join(g, "apps"), global: true})
		}
	}
	for _, d := range dirs {
		appDir := filepath.Join(d.path, app)
		st, err := localStat(appDir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			installStatFailed = true
			res.InstallUnknown = true
			res.InstallError = fmt.Sprintf("读取软件目录 %s 失败: %v", appDir, err)
			break
		}
		if !st.IsDir() {
			continue
		}
		a := s.readInstalledApp(root, app, d.path, d.global, opts, nil)
		inst = &a
		break
	}
	if inst == nil && !installStatFailed && globalUNC != "" {
		installStatFailed = true
		res.InstallUnknown = true
		res.InstallError = fmt.Sprintf("全局根目录为 UNC 路径，未访问: %s", globalUNC)
	}
	if inst != nil {
		res.Installed = true
		res.InstalledVersion = inst.Version
		res.Global = inst.Global
		res.Architecture = inst.Architecture
		res.Hold = inst.Hold
		res.Source = inst.Source
		res.Bucket = inst.Bucket
		res.URL = inst.URL
		res.Deprecated = inst.Deprecated
		res.Failed = inst.Failed
		if inst.InfoErr != nil {
			res.InstallUnknown = true
			res.InstallError = inst.InfoErr.Error()
		}
	}

	switch {
	case bucket != "":
		res.ManifestSource = bucket
		s.loadInfoBucketManifest(&res, bucket, app)
	case installStatFailed || res.InstallUnknown:
		res.ManifestStatus = "unknown"
		res.ManifestError = "安装元数据不可读，无法确定清单来源"
		if res.InstallError != "" {
			res.ManifestError += ": " + res.InstallError
		}
	case inst != nil && inst.Bucket != "":
		res.ManifestSource = inst.Bucket
		s.loadInfoBucketManifest(&res, inst.Bucket, app)
	case inst != nil && inst.URL != "":
		res.ManifestSource = displaySource(root, app, "", inst.URL)
		res.ManifestPath = inst.URL
		if isRemoteManifestURL(inst.URL) {
			res.ManifestStatus = "unknown"
			res.ManifestError = "远程清单默认不读取（可使用 --official 查看官方行为）"
		} else {
			s.loadInfoManifestFile(&res, inst.URL)
		}
	default:
		s.searchInfoManifest(&res, app)
	}
	if res.Depends == nil {
		res.Depends = []string{}
	}
	return res
}

func (s *Scoop) loadInfoBucketManifest(res *InfoResult, bucket, app string) {
	if isUNCPath(bucket) {
		res.ManifestStatus = "unknown"
		res.ManifestError = fmt.Sprintf("UNC 清单路径默认不访问: %s", bucket)
		return
	}
	p, found, err := s.findManifestFileChecked(bucket, app)
	if err != nil {
		res.ManifestStatus = "error"
		res.ManifestError = err.Error()
		return
	}
	if found {
		res.ManifestPath = p
		s.loadInfoManifestFile(res, p)
		return
	}
	dp, depFound, derr := s.findDeprecatedManifestPath(bucket, app)
	if derr != nil {
		res.ManifestStatus = "error"
		res.ManifestError = derr.Error()
		return
	}
	if depFound {
		res.Deprecated = true
		res.ManifestPath = dp
		s.loadInfoManifestFile(res, dp)
		return
	}
	res.ManifestStatus = "missing"
}

func (s *Scoop) findDeprecatedManifestPath(bucket, app string) (string, bool, error) {
	dir := filepath.Join(s.BucketDir(bucket), "deprecated")
	st, err := localStat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("读取 deprecated 目录 %s 失败: %w", dir, err)
	}
	if !st.IsDir() {
		return "", false, nil
	}
	name := sanitaryPath(app) + ".json"
	p, err := findManifestInTree(dir, name, nil)
	if err != nil {
		return "", false, err
	}
	return p, p != "", nil
}

func (s *Scoop) searchInfoManifest(res *InfoResult, app string) {
	buckets, err := s.BucketNamesChecked()
	if err != nil {
		res.ManifestStatus = "error"
		res.ManifestError = err.Error()
		return
	}
	type manifestLocation struct {
		path  string
		found bool
		err   error
	}
	locations := make([]manifestLocation, len(buckets))
	runParallel(len(buckets), func(i int) {
		p, found, err := s.findManifestFileChecked(buckets[i], app)
		locations[i] = manifestLocation{p, found, err}
	})
	var candidates []string
	firstErr := ""
	selected := false
	for i, location := range locations {
		if location.err != nil {
			if firstErr == "" {
				firstErr = location.err.Error()
			}
			continue
		}
		if !location.found {
			continue
		}
		b, p := buckets[i], location.path
		candidates = append(candidates, b)
		if selected {
			continue
		}
		tmp := InfoResult{Depends: []string{}}
		s.loadInfoManifestFile(&tmp, p)
		if tmp.ManifestStatus == "ok" {
			selected = true
			res.ManifestStatus = "ok"
			res.ManifestSource = b
			res.ManifestPath = p
			res.ManifestVersion = tmp.ManifestVersion
			res.Description = tmp.Description
			res.Homepage = tmp.Homepage
			res.Depends = tmp.Depends
		} else if firstErr == "" {
			firstErr = fmt.Sprintf("%s: %s", p, tmp.ManifestError)
		}
	}
	if len(candidates) > 0 {
		res.Candidates = candidates
	}
	if selected {
		return
	}
	if firstErr != "" {
		res.ManifestStatus = "error"
		res.ManifestError = firstErr
		return
	}
	res.ManifestStatus = "missing"
}

func (s *Scoop) loadInfoManifestFile(res *InfoResult, path string) {
	res.ManifestPath = path
	if isUNCPath(path) {
		res.ManifestStatus = "unknown"
		res.ManifestError = fmt.Sprintf("UNC 清单路径默认不访问: %s", path)
		return
	}
	data, err := localReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			res.ManifestStatus = "missing"
			return
		}
		res.ManifestStatus = "error"
		res.ManifestError = fmt.Sprintf("读取清单 %s 失败: %v", path, err)
		return
	}
	var m *struct {
		Version     string          `json:"version"`
		Description string          `json:"description"`
		Homepage    string          `json:"homepage"`
		Depends     json.RawMessage `json:"depends"`
	}
	if err := json.Unmarshal(manifest.JSONText(data), &m); err != nil {
		res.ManifestStatus = "error"
		res.ManifestError = fmt.Sprintf("解析清单 %s 失败: %v", path, err)
		return
	}
	if m == nil {
		res.ManifestStatus = "error"
		res.ManifestError = fmt.Sprintf("解析清单 %s 失败: 清单必须是 JSON 对象", path)
		return
	}
	version := strings.TrimSpace(m.Version)
	if version == "" {
		res.ManifestStatus = "error"
		res.ManifestError = fmt.Sprintf("解析清单 %s 失败: 清单缺少 version", path)
		return
	}
	res.ManifestStatus = "ok"
	res.ManifestVersion = version
	res.Description = strings.TrimSpace(m.Description)
	res.Homepage = strings.TrimSpace(m.Homepage)
	deps := parseDepends(m.Depends)
	if deps == nil {
		deps = []string{}
	}
	res.Depends = deps
}
