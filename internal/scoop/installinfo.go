package scoop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrNoInstallInfo is returned when an installed app has no Scoop install metadata.
var ErrNoInstallInfo = errors.New("缺少安装元数据")

// InstallInfo is the metadata Scoop stores in scoop-install.json (or legacy
// install.json). Fields keeps the full JSON object so that unknown keys are
// preserved when the file is rewritten.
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

// resolveCurrent resolves apps/<app>/current to its version directory.
// On Windows a Scoop "current" link is usually a junction, which os.Readlink
// handles while filepath.EvalSymlinks may not; try both.
func (s *Scoop) resolveCurrent(app string) string {
	cur := filepath.Join(s.AppsDir(), app, "current")
	if target, err := os.Readlink(cur); err == nil && target != "" {
		target = strings.TrimPrefix(target, `\\?\`)
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cur), target)
		}
		return filepath.Clean(target)
	}
	if target, err := filepath.EvalSymlinks(cur); err == nil {
		return filepath.Clean(target)
	}
	return cur
}

// InstallInfoPath locates the install metadata file for an installed app.
func (s *Scoop) InstallInfoPath(app string) (string, error) {
	appDir := filepath.Join(s.AppsDir(), app)
	if st, err := os.Stat(appDir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("软件 %s 未安装", app)
	}
	dirs := []string{s.resolveCurrent(app), filepath.Join(appDir, "current")}
	for _, name := range []string{"scoop-install.json", "install.json"} {
		for _, dir := range dirs {
			p := filepath.Join(dir, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%w: 软件 %s 没有 scoop-install.json / install.json", ErrNoInstallInfo, app)
}

// ReadInstallInfo reads the install metadata of an installed app.
func (s *Scoop) ReadInstallInfo(app string) (InstallInfo, error) {
	path, err := s.InstallInfoPath(app)
	if err != nil {
		return InstallInfo{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return InstallInfo{}, err
	}
	fields := map[string]any{}
	if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &fields); err != nil {
			return InstallInfo{}, fmt.Errorf("解析 %s 失败: %w", path, err)
		}
	}
	info := InstallInfo{App: app, Path: path, Fields: fields}
	if v, ok := fields["bucket"].(string); ok {
		info.Bucket = v
	}
	if v, ok := fields["architecture"].(string); ok {
		info.Architecture = v
	}
	if v, ok := fields["url"].(string); ok {
		info.URL = v
	}
	if v, ok := fields["hold"].(bool); ok {
		info.Hold = v
	}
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
	old.Fields["bucket"] = bucket
	delete(old.Fields, "url")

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
