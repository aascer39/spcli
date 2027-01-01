package scoop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aascer39/spcli/internal/manifest"
)

// ErrNoInstallInfo is returned when an installed app has no Scoop install metadata.
var ErrNoInstallInfo = errors.New("缺少安装元数据")

// InstallInfo is the metadata Scoop stores in scoop-install.json (or legacy
// install.json). Fields keeps the full JSON object so that unknown keys are
// preserved when the file is rewritten. Numbers use json.Number to retain
// their precision.
type InstallInfo struct {
	App          string         `json:"-"`
	Path         string         `json:"-"`
	Bucket       string         `json:"bucket,omitempty"`
	Architecture string         `json:"architecture,omitempty"`
	URL          string         `json:"url,omitempty"`
	Hold         bool           `json:"hold,omitempty"`
	Fields       map[string]any `json:"-"`
}

// Source returns a human-readable upstream: the bucket name, or the URL when
// the app was installed directly from a URL.
func (i InstallInfo) Source() string {
	if i.Bucket != "" {
		return i.Bucket
	}
	if i.URL != "" {
		return i.URL
	}
	return ""
}

func (s *Scoop) installInfoLocation() (appsDir string, noJunction bool) {
	root := s.effectiveRoot()
	return filepath.Join(root, "apps"), configBool(readScoopConfigForRoot(root), "no_junction")
}

// InstallInfoPath locates the install metadata file for an installed app.
func (s *Scoop) InstallInfoPath(app string) (string, error) {
	appsDir, noJunction := s.installInfoLocation()
	return installInfoPath(appsDir, app, noJunction)
}

func installInfoPath(appsDir, app string, noJunction bool) (string, error) {
	appDir := filepath.Join(appsDir, app)
	if st, err := localStat(appDir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("软件 %s 未安装", app)
	}
	var dirs []string
	if noJunction {
		version, err := installedVersionFallbackChecked(appDir)
		if err != nil {
			return "", err
		}
		if version != "" {
			dirs = append(dirs, filepath.Join(appDir, version))
		}
	} else {
		current := filepath.Join(appDir, "current")
		if target := resolveLink(current); target != "" && target != current {
			dirs = append(dirs, target)
		}
		dirs = append(dirs, current)
	}
	for _, name := range []string{"scoop-install.json", "install.json"} {
		for _, dir := range dirs {
			p := filepath.Join(dir, name)
			if st, err := localStat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%w: 软件 %s 没有 scoop-install.json / install.json", ErrNoInstallInfo, app)
}

// ReadInstallInfo reads the install metadata of an installed app.
func (s *Scoop) ReadInstallInfo(app string) (InstallInfo, error) {
	appsDir, noJunction := s.installInfoLocation()
	path, data, err := readInstallInfoData(appsDir, app, noJunction)
	if err != nil {
		return InstallInfo{}, err
	}
	return parseInstallInfo(app, path, data)
}

// InstallInfoSummaryReader reuses the local Scoop configuration across a
// batch. It reads source fields without loading Fields for metadata rewrites.
func (s *Scoop) InstallInfoSummaryReader() func(string) (InstallInfo, error) {
	appsDir, noJunction := s.installInfoLocation()
	return func(app string) (InstallInfo, error) {
		path, data, err := readInstallInfoData(appsDir, app, noJunction)
		if err != nil {
			return InstallInfo{}, err
		}
		return parseInstallInfoSummary(app, path, data)
	}
}

func readInstallInfoData(appsDir, app string, noJunction bool) (string, []byte, error) {
	path, err := installInfoPath(appsDir, app, noJunction)
	if err != nil {
		return "", nil, err
	}
	data, err := localReadFile(path)
	if err != nil {
		return "", nil, err
	}
	return path, bytes.TrimSpace(manifest.JSONText(data)), nil
}

type installSummaryField struct {
	raw      json.RawMessage
	repeated bool
}

func (f *installSummaryField) UnmarshalJSON(data []byte) error {
	f.repeated = f.raw != nil
	return f.raw.UnmarshalJSON(data)
}

func (f installSummaryField) decode(target any) {
	if len(f.raw) != 0 {
		_ = json.Unmarshal(f.raw, target)
	}
}

func parseInstallInfoSummary(app, path string, data []byte) (InstallInfo, error) {
	info := InstallInfo{App: app, Path: path}
	if len(data) == 0 {
		return info, nil
	}
	var fields struct {
		Bucket       installSummaryField `json:"bucket"`
		Architecture installSummaryField `json:"architecture"`
		URL          installSummaryField `json:"url"`
		Hold         installSummaryField `json:"hold"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return InstallInfo{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	// Repeated keys can differ only in casing. The full reader preserves
	// the preference for exact keys over their case-insensitive aliases.
	if fields.Bucket.repeated || fields.Architecture.repeated || fields.URL.repeated || fields.Hold.repeated {
		info, err := parseInstallInfo(app, path, data)
		info.Fields = nil
		return info, err
	}
	fields.Bucket.decode(&info.Bucket)
	fields.Architecture.decode(&info.Architecture)
	fields.URL.decode(&info.URL)
	fields.Hold.decode(&info.Hold)
	return info, nil
}

func parseInstallInfo(app, path string, data []byte) (InstallInfo, error) {
	fields := map[string]any{}
	if len(data) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&fields); err != nil {
			return InstallInfo{}, fmt.Errorf("解析 %s 失败: %w", path, err)
		}
		if decoder.InputOffset() != int64(len(data)) {
			return InstallInfo{}, fmt.Errorf("解析 %s 失败: JSON 对象后有额外内容", path)
		}
	}
	info := InstallInfo{App: app, Path: path, Fields: fields}
	bucket, _ := configValue(fields, "bucket")
	info.Bucket, _ = bucket.(string)
	architecture, _ := configValue(fields, "architecture")
	info.Architecture, _ = architecture.(string)
	url, _ := configValue(fields, "url")
	info.URL, _ = url.(string)
	hold, _ := configValue(fields, "hold")
	info.Hold, _ = hold.(bool)
	return info, nil
}

// SetInstallBucket changes the upstream bucket of an installed app. It keeps
// all other metadata intact and removes the "url" field, because Scoop's
// updater gives install.url precedence over the bucket when reinstalling.
// The returned bool reports whether the file actually changed.
func (s *Scoop) SetInstallBucket(app, bucket string) (old InstallInfo, changed bool, err error) {
	old, err = s.ReadInstallInfo(app)
	if err != nil {
		return InstallInfo{}, false, err
	}
	if old.Bucket == bucket && old.URL == "" {
		return old, false, nil
	}
	if old.Fields == nil {
		old.Fields = map[string]any{}
	}
	for key := range old.Fields {
		if strings.EqualFold(key, "bucket") || strings.EqualFold(key, "url") {
			delete(old.Fields, key)
		}
	}
	old.Fields["bucket"] = bucket

	data, err := json.MarshalIndent(old.Fields, "", "    ")
	if err != nil {
		return old, false, err
	}
	data = append(data, '\n')
	tmp := old.Path + ".scoop-sp.tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return old, false, err
	}
	if err := os.Rename(tmp, old.Path); err != nil {
		_ = os.Remove(tmp)
		return old, false, err
	}
	return old, true, nil
}

// BucketsWithManifest returns the buckets that provide a manifest for app.
func (s *Scoop) BucketsWithManifest(app string) []string {
	var found []string
	for _, b := range s.Buckets() {
		if _, ok := s.ManifestPath(b, app); ok {
			found = append(found, b)
		}
	}
	return found
}
