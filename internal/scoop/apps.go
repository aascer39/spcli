package scoop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aascer39/spcli/internal/manifest"
)

// InstalledApp describes one app directory discovered under the local or
// global apps directory. It is shared by the native list and status commands.
type InstalledApp struct {
	Name         string
	Version      string
	Source       string
	Bucket       string
	URL          string
	Architecture string
	Hold         bool
	Global       bool
	Deprecated   bool
	Updated      time.Time
	Failed       bool
	InfoErr      error
}

type statusInstallInfo struct {
	bucket       string
	url          string
	architecture string
	hold         bool
}

type appDir struct {
	path   string
	global bool
}

// ListApps discovers installed apps in the local and global apps directories.
// A missing default global directory is ignored, but an unreadable local apps
// directory (or unreadable global directory) is returned as an error instead
// of being reported as a healthy empty installation.
func (s *Scoop) ListApps() ([]InstalledApp, error) {
	return s.ListAppsMatching(nil)
}

// ListAppsMatching applies a name filter before reading per-app metadata.
func (s *Scoop) ListAppsMatching(matchName func(string) bool) ([]InstalledApp, error) {
	root := s.effectiveRoot()
	cfg := readScoopConfigForRoot(root)
	return s.listApps(root, cfg, newQueryCache(), matchName)
}

func (s *Scoop) listApps(root string, cfg map[string]any, cache *queryCache, matchName func(string) bool) ([]InstalledApp, error) {
	opts := statusOptionsFromConfig(cfg)
	type appTask struct {
		name    string
		appsDir string
		global  bool
	}
	var tasks []appTask
	for _, d := range appDirs(root, cfg) {
		entries, err := localReadDir(d.path)
		if err != nil {
			if d.global && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("读取 apps 目录 %s 失败: %w", d.path, err)
		}
		for _, e := range entries {
			if strings.EqualFold(e.Name(), "scoop") || (matchName != nil && !matchName(e.Name())) {
				continue
			}
			isDir := e.IsDir()
			if !isDir && e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				fi, err := localStat(filepath.Join(d.path, e.Name()))
				isDir = err == nil && fi.IsDir()
			}
			if isDir {
				tasks = append(tasks, appTask{name: e.Name(), appsDir: d.path, global: d.global})
			}
		}
	}
	if len(tasks) == 0 {
		return nil, nil
	}
	apps := make([]InstalledApp, len(tasks))
	runParallel(len(tasks), func(i int) {
		t := tasks[i]
		apps[i] = s.readInstalledApp(root, t.name, t.appsDir, t.global, opts, cache)
	})
	return apps, nil
}

// runParallel runs fn for every index in [0,n) using a small worker pool.
func runParallel(n int, fn func(int)) {
	if n <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	workers := min(n, runtime.NumCPU(), 8)
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(i)
			}
		})
	}
	wg.Wait()
}

// queryCache shares work within a single local query: bucket layouts, nested
// manifest indexes, deprecated-file sets and dependency installation checks
// are computed once instead of once per installed app. Each key registers its
// entry under the mutex, but initialization runs outside the lock so a slow
// directory never blocks work on other keys.
type queryCache struct {
	mu         sync.Mutex
	deprecated map[string]cacheEntry[map[string]bool]
	layouts    map[string]cacheEntry[bucketLayout]
	trees      map[string]cacheEntry[manifestTreeIndex]
	installed  map[string]cacheEntry[bool]
}

type cacheEntry[T any] func() (T, error)

type bucketLayout struct {
	dir          string
	manifestsDir string
	exists       bool
}

type manifestTreeIndex struct {
	names map[string]string
}

func newQueryCache() *queryCache {
	return &queryCache{
		deprecated: map[string]cacheEntry[map[string]bool]{},
		layouts:    map[string]cacheEntry[bucketLayout]{},
		trees:      map[string]cacheEntry[manifestTreeIndex]{},
		installed:  map[string]cacheEntry[bool]{},
	}
}

// Hold the map lock only to register the initializer. sync.OnceValues
// shares both the result and any error among callers for the same key.
func cacheGetOrCompute[T any](mu *sync.Mutex, entries map[string]cacheEntry[T], key string, compute func() (T, error)) (T, error) {
	mu.Lock()
	load := entries[key]
	if load == nil {
		load = sync.OnceValues(compute)
		entries[key] = load
	}
	mu.Unlock()
	return load()
}

func (c *queryCache) layout(bucket string, compute func() (bucketLayout, error)) (bucketLayout, error) {
	return cacheGetOrCompute(&c.mu, c.layouts, bucket, compute)
}

func (c *queryCache) tree(key string, compute func() (manifestTreeIndex, error)) (manifestTreeIndex, error) {
	return cacheGetOrCompute(&c.mu, c.trees, key, compute)
}

func (c *queryCache) deprecatedHas(bucketDir, fileName string) bool {
	key := foldKey(fileName)
	set, _ := cacheGetOrCompute(&c.mu, c.deprecated, bucketDir, func() (map[string]bool, error) {
		return buildDeprecatedSet(bucketDir), nil
	})
	return set[key]
}

func (c *queryCache) appInstalled(name string, compute func() bool) bool {
	v, _ := cacheGetOrCompute(&c.mu, c.installed, name, func() (bool, error) {
		return compute(), nil
	})
	return v
}

func appDirs(root string, cfg map[string]any) []appDir {
	dirs := []appDir{{path: filepath.Join(root, "apps")}}
	if g := globalRootFrom(cfg); g != "" && !samePath(g, root) {
		dirs = append(dirs, appDir{path: filepath.Join(g, "apps"), global: true})
	}
	return dirs
}

func (s *Scoop) readInstalledApp(root, name, appsDir string, global bool, opts statusOptions, cache *queryCache) InstalledApp {
	appDir := filepath.Join(appsDir, name)
	currentDir := filepath.Join(appDir, "current")
	var current fs.FileInfo
	hasCurrent := opts.noJunction
	if !opts.noJunction {
		var err error
		current, err = localStat(currentDir)
		hasCurrent = err == nil
	}
	version := detectInstalledVersion(appDir, opts.noJunction)
	info, updated, infoErr := readAppInstallInfo(appDir, version)
	if opts.noJunction && updated.IsZero() {
		// Only use current as a timestamp fallback in NO_JUNCTION mode.
		current, _ = localStat(currentDir)
	}
	if infoErr == nil && info.bucket == "" && info.url == "" {
		infoErr = fmt.Errorf("%w: 软件 %s 缺少 bucket 或 url", ErrNoInstallInfo, name)
	}

	app := InstalledApp{
		Name:    name,
		Version: version,
		Global:  global,
		Failed:  !(hasCurrent && version != ""),
		Updated: installUpdatedTime(appDir, current, updated),
		InfoErr: infoErr,
	}
	if infoErr == nil {
		app.Bucket = info.bucket
		app.URL = info.url
		app.Architecture = info.architecture
		app.Hold = info.hold
		app.Source = displaySource(root, name, info.bucket, info.url)
		// Find-BucketDirectory defaults to main for URL/workspace installs
		// without a bucket; use that only for the deprecated check, never as
		// the app's actual source.
		deprecatedBucket := info.bucket
		if deprecatedBucket == "" && info.url != "" {
			deprecatedBucket = "main"
		}
		if deprecatedBucket != "" {
			app.Deprecated = hasDeprecatedManifestCached(s.BucketDir(deprecatedBucket), name, cache)
		}
	}
	return app
}

func displaySource(root, app, bucket, url string) string {
	if bucket != "" {
		return bucket
	}
	if url == "" {
		return ""
	}
	if isUNCPath(url) {
		return url
	}
	if root != "" && samePath(url, filepath.Join(root, "workspace", app+".json")) {
		return "<auto-generated>"
	}
	return url
}

func installUpdatedTime(appDir string, current fs.FileInfo, updated time.Time) time.Time {
	if !updated.IsZero() {
		return updated
	}
	if current != nil {
		return current.ModTime()
	}
	if fi, err := localStat(appDir); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

func readAppInstallInfo(appDir, version string) (statusInstallInfo, time.Time, error) {
	dirs := make([]string, 0, 2)
	if version != "" {
		dirs = append(dirs, filepath.Join(appDir, version))
	}
	current := filepath.Join(appDir, "current")
	if len(dirs) == 0 || dirs[0] != current {
		dirs = append(dirs, current)
	}
	for _, dir := range dirs {
		for _, name := range []string{"scoop-install.json", "install.json"} {
			p := filepath.Join(dir, name)
			fi, err := localStat(p)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return statusInstallInfo{}, time.Time{}, fmt.Errorf("读取安装元数据 %s 失败: %w", p, err)
			}
			if fi.IsDir() {
				return statusInstallInfo{}, time.Time{}, fmt.Errorf("读取安装元数据 %s 失败: 不是文件", p)
			}
			updated := fi.ModTime()
			data, err := localReadFile(p)
			if err != nil {
				return statusInstallInfo{}, updated, fmt.Errorf("读取安装元数据 %s 失败: %w", p, err)
			}
			trimmed := bytes.TrimSpace(manifest.JSONText(data))
			if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
				return statusInstallInfo{}, updated, fmt.Errorf("解析安装元数据 %s 失败: 空或 null", p)
			}
			var raw struct {
				Bucket       string `json:"bucket"`
				URL          string `json:"url"`
				Architecture string `json:"architecture"`
				Hold         bool   `json:"hold"`
			}
			if err := json.Unmarshal(trimmed, &raw); err != nil {
				return statusInstallInfo{}, updated, fmt.Errorf("解析安装元数据 %s 失败: %w", p, err)
			}
			return statusInstallInfo{
				bucket:       raw.Bucket,
				url:          raw.URL,
				architecture: raw.Architecture,
				hold:         raw.Hold,
			}, updated, nil
		}
	}
	return statusInstallInfo{}, time.Time{}, fmt.Errorf("%w: %s", ErrNoInstallInfo, appDir)
}

func detectInstalledVersion(appDir string, noJunction bool) string {
	version := ""
	if !noJunction {
		currentDir := filepath.Join(appDir, "current")
		version = manifestVersion(filepath.Join(currentDir, "scoop-manifest.json"))
		if version == "" {
			version = manifestVersion(filepath.Join(currentDir, "manifest.json"))
		}
		if version == "nightly" {
			if target := resolveLink(currentDir); target != "" {
				version = filepath.Base(target)
			} else {
				version = ""
			}
		}
	}
	if version == "" {
		version = installedVersionFallback(appDir)
	}
	return version
}

func manifestVersion(path string) string {
	data, err := localReadFile(path)
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(manifest.JSONText(data), &m) != nil {
		return ""
	}
	return m.Version
}

// installedVersionFallback mirrors Get-InstalledVersion: version directories
// are ordered by the LastWriteTimeUtc of their install metadata and the newest
// one wins.
func installedVersionFallback(appDir string) string {
	version, _ := installedVersionFallbackChecked(appDir)
	return version
}

// installedVersionFallbackChecked is installedVersionFallback with an error
// return so callers can distinguish a missing app directory from a read error.
func installedVersionFallbackChecked(appDir string) (string, error) {
	entries, err := localReadDir(appDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("读取软件目录 %s 失败: %w", appDir, err)
	}
	var latest string
	var latestModTime time.Time
	var firstErr error
	for _, e := range entries {
		name := e.Name()
		if strings.EqualFold(name, "current") || isOldBackupDir(name) {
			continue
		}
		if !e.IsDir() && e.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			continue
		}
		versionDir := filepath.Join(appDir, name)
		if !e.IsDir() {
			// Scoop's install metadata glob also accepts version directories
			// exposed through junctions or symbolic links.
			fi, err := localStat(versionDir)
			if err != nil {
				if firstErr == nil && !errors.Is(err, fs.ErrNotExist) {
					firstErr = fmt.Errorf("读取版本目录 %s 失败: %w", versionDir, err)
				}
				continue
			}
			if !fi.IsDir() {
				continue
			}
		}
		var newest time.Time
		for _, f := range []string{"scoop-install.json", "install.json"} {
			p := filepath.Join(versionDir, f)
			fi, err := localStat(p)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if firstErr == nil {
					firstErr = fmt.Errorf("读取安装元数据 %s 失败: %w", p, err)
				}
				continue
			}
			if !fi.IsDir() && fi.ModTime().After(newest) {
				newest = fi.ModTime()
			}
		}
		if newest.IsZero() {
			continue
		}
		if newest.After(latestModTime) || (newest.Equal(latestModTime) && name > latest) {
			latest, latestModTime = name, newest
		}
	}
	return latest, firstErr
}

func isOldBackupDir(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "_") && strings.Contains(lower, ".old")
}

func resolveLink(path string) string {
	if target, err := os.Readlink(path); err == nil && target != "" {
		target = strings.TrimPrefix(target, `\\?\`)
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		return filepath.Clean(target)
	}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(target)
	}
	return ""
}

func sanitaryPath(p string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', '?', ':', '*', '<', '>', '|':
			return -1
		}
		return r
	}, p)
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
