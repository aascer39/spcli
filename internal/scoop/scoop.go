package scoop

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/manifest"
)

// Scoop describes a local Scoop installation.
type Scoop struct {
	Root   string
	Runner *execx.Runner
}

func stripBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
}

// isUNCPath detects UNC paths in either slash spelling before any path
// cleaning can collapse a leading "//" into a single slash.
func isUNCPath(p string) bool {
	if len(p) < 2 {
		return false
	}
	isSlash := func(b byte) bool { return b == '/' || b == '\\' }
	return isSlash(p[0]) && isSlash(p[1])
}

// IsUNCPath reports whether p starts with a UNC prefix in either slash
// spelling. It must be called before cleaning the path.
func IsUNCPath(p string) bool { return isUNCPath(p) }

func cleanRootPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || isUNCPath(p) {
		return p
	}
	return filepath.Clean(p)
}

// DetectRoot finds the Scoop root without spawning a process when possible:
// explicit config first, then $SCOOP, then the shim location on PATH
// (<root>\shims\scoop.*), then ~/scoop, and only finally `scoop prefix scoop`.
func DetectRoot(r *execx.Runner, configured string) string {
	if strings.TrimSpace(configured) != "" {
		return filepath.Clean(configured)
	}
	if p := strings.TrimSpace(os.Getenv("SCOOP")); p != "" {
		return filepath.Clean(p)
	}
	if root, ok := rootFromShim(); ok {
		return root
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidate := filepath.Join(home, "scoop")
		if isScoopRoot(candidate) {
			return candidate
		}
	}
	if r != nil {
		if out, err := r.Run("scoop", "prefix", "scoop"); err == nil && out != "" {
			line := strings.Split(strings.TrimSpace(out), "\n")[0]
			p := filepath.Clean(strings.TrimSpace(line))
			// <root>\apps\scoop\current -> <root>
			return filepath.Dir(filepath.Dir(filepath.Dir(p)))
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "scoop")
}

// DetectRootLocal resolves the Scoop root for native local queries without
// spawning a process: explicit config first, then $SCOOP, then the configured
// ROOT_PATH key in Scoop's config.json, then the shim location on PATH, then
// ~/scoop.
func DetectRootLocal(configured string) string {
	if strings.TrimSpace(configured) != "" {
		return cleanRootPath(configured)
	}
	if p := strings.TrimSpace(os.Getenv("SCOOP")); p != "" {
		return cleanRootPath(p)
	}
	if p := configString(readScoopConfig(), "root_path"); p != "" {
		return cleanRootPath(p)
	}
	if root, ok := rootFromShim(); ok {
		return root
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidate := filepath.Join(home, "scoop")
		if isScoopRoot(candidate) {
			return candidate
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "scoop")
}

func (s *Scoop) effectiveRoot() string {
	if strings.TrimSpace(s.Root) != "" {
		return cleanRootPath(s.Root)
	}
	return DetectRootLocal("")
}

func rootFromShim() (string, bool) {
	p, err := exec.LookPath("scoop")
	if err != nil {
		return "", false
	}
	dir := filepath.Dir(p)
	if !strings.EqualFold(filepath.Base(dir), "shims") {
		return "", false
	}
	root := filepath.Dir(dir)
	if !isScoopRoot(root) {
		return "", false
	}
	return root, true
}

func isScoopRoot(dir string) bool {
	if isUNCPath(dir) {
		return false
	}
	for _, sub := range []string{"apps", "buckets"} {
		if st, err := localStat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func (s *Scoop) BucketsDir() string           { return filepath.Join(s.Root, "buckets") }
func (s *Scoop) BucketDir(name string) string { return filepath.Join(s.BucketsDir(), name) }
func (s *Scoop) CacheDir() string             { return filepath.Join(s.Root, "cache") }
func (s *Scoop) AppsDir() string              { return filepath.Join(s.Root, "apps") }

// ManifestsDir returns the directory holding manifests of a bucket.
// Modern buckets keep them in <bucket>/bucket; older layouts use the root.
func (s *Scoop) ManifestsDir(bucket string) string {
	dir := s.BucketDir(bucket)
	sub := filepath.Join(dir, "bucket")
	if st, err := localStat(sub); err == nil && st.IsDir() {
		return sub
	}
	return dir
}

// Buckets lists installed bucket names sorted alphabetically.
func (s *Scoop) Buckets() []string {
	entries, err := os.ReadDir(s.BucketsDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

func (s *Scoop) HasBucket(name string) bool {
	st, err := os.Stat(s.BucketDir(name))
	return err == nil && st.IsDir()
}

func (s *Scoop) ManifestPath(bucket, app string) (string, bool) {
	p := filepath.Join(s.ManifestsDir(bucket), app+".json")
	st, err := os.Stat(p)
	return p, err == nil && !st.IsDir()
}

// ManifestNames lists app names available in a bucket.
func (s *Scoop) ManifestNames(bucket string) []string {
	entries, err := os.ReadDir(s.ManifestsDir(bucket))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	slices.Sort(names)
	return names
}

// InstalledApps lists app directories under <root>\apps.
func (s *Scoop) InstalledApps() []string {
	entries, err := os.ReadDir(s.AppsDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

// ScoopProxy returns the proxy configured in Scoop, if any. It reads Scoop's
// config.json directly first and only falls back to `scoop config proxy`.
func (s *Scoop) ScoopProxy() string {
	if p := scoopProxyFromConfig(); p != "" {
		return normalizeProxyURL(p)
	}
	if s.Runner == nil {
		return ""
	}
	out, err := s.Runner.Run("scoop", "config", "proxy")
	if err != nil {
		return ""
	}
	return normalizeProxyURL(out)
}

// ScoopProxyLocal resolves Scoop's proxy for native queries: the portable
// <root>/config.json takes precedence over the XDG config, then the runner's
// already-resolved proxy, without spawning `scoop`.
func (s *Scoop) ScoopProxyLocal() string {
	return proxyFromConfig(readScoopConfigForRoot(s.effectiveRoot()), s.Runner)
}

func proxyFromConfig(cfg map[string]any, runner *execx.Runner) string {
	if p := configString(cfg, "proxy"); p != "" {
		return normalizeProxyURL(p)
	}
	if runner != nil {
		return normalizeProxyURL(runner.Proxy)
	}
	return ""
}

func scoopProxyFromConfig() string {
	return configString(readScoopConfig(), "proxy")
}

// readScoopConfig reads Scoop's config.json directly, avoiding a PowerShell
// round trip for values we need frequently (proxy, global_path, flags).
func readScoopConfig() map[string]any {
	configHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		configHome = filepath.Join(home, ".config")
	}
	data, err := localReadFile(filepath.Join(configHome, "scoop", "config.json"))
	if err != nil {
		return nil
	}
	return parseScoopConfig(data)
}

// readScoopConfigForRoot prefers the portable <root>/config.json for native
// queries and falls back to the XDG config. UNC roots are skipped before any
// filesystem access so proxy initialization never touches a network share.
func readScoopConfigForRoot(root string) map[string]any {
	if strings.TrimSpace(root) != "" && !isUNCPath(root) {
		if data, err := localReadFile(filepath.Join(root, "config.json")); err == nil {
			if cfg := parseScoopConfig(data); cfg != nil {
				return cfg
			}
		}
	}
	return readScoopConfig()
}

func parseScoopConfig(data []byte) map[string]any {
	var cfg map[string]any
	if err := json.Unmarshal(stripBOM(data), &cfg); err != nil {
		return nil
	}
	return cfg
}

func configValue(cfg map[string]any, key string) (any, bool) {
	if cfg == nil {
		return nil, false
	}
	if v, ok := cfg[key]; ok {
		return v, true
	}
	for k, v := range cfg {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return nil, false
}

func configString(cfg map[string]any, key string) string {
	if v, ok := configValue(cfg, key); ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func configBool(cfg map[string]any, key string) bool {
	v, ok := configValue(cfg, key)
	if !ok {
		return false
	}
	switch v := v.(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(v))
		return b
	}
	return false
}

func normalizeProxyURL(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "none" {
		return ""
	}
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	return p
}

// SchemaPath returns the Scoop manifest schema bundled with the local Scoop checkout.
func (s *Scoop) SchemaPath() string {
	if home := strings.TrimSpace(os.Getenv("SCOOP_HOME")); home != "" {
		p := filepath.Join(home, "schema.json")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if s.Root != "" {
		p := filepath.Join(s.Root, "apps", "scoop", "current", "schema.json")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if s.Runner == nil {
		return ""
	}
	out, err := s.Runner.Run("scoop", "prefix", "scoop")
	if err != nil || out == "" {
		return ""
	}
	p := filepath.Join(strings.TrimSpace(strings.Split(out, "\n")[0]), "schema.json")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// FindApp locates an app across buckets. When preferPersonal is true the
// personal bucket is searched first.
func (s *Scoop) FindApp(app, personal string, preferPersonal bool) (bucket, path string, ok bool) {
	if preferPersonal && personal != "" {
		if p, found := s.ManifestPath(personal, app); found {
			return personal, p, true
		}
	}
	for _, b := range s.Buckets() {
		if b == personal {
			continue
		}
		if p, found := s.ManifestPath(b, app); found {
			return b, p, true
		}
	}
	return "", "", false
}

// Search returns manifests matching keyword.
// Name matches take priority; description matches are only returned when no
// name matches exist. bucket == "" searches all buckets.
// Manifests are filtered by filename before parsing, so a name query only
// parses candidate manifests; descriptions are scanned only as a fallback.
// Manifests are read concurrently by a small worker pool.
func (s *Scoop) Search(keyword, bucket string) []manifest.Meta {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	buckets := s.Buckets()
	if bucket != "" {
		buckets = []string{bucket}
	}

	var tasks []searchTask
	for _, b := range buckets {
		dir := s.ManifestsDir(b)
		for _, name := range s.ManifestNames(b) {
			tasks = append(tasks, searchTask{bucket: b, name: name, path: filepath.Join(dir, name+".json")})
		}
	}
	if len(tasks) == 0 {
		return nil
	}

	var nameIdx []int
	for i, t := range tasks {
		if kw == "" || strings.Contains(strings.ToLower(t.name), kw) {
			nameIdx = append(nameIdx, i)
		}
	}
	parsed := parseSearchTasks(tasks, nameIdx)
	nameMatches := make([]searchHit, 0, len(parsed))
	for _, p := range parsed {
		if p.ok {
			nameMatches = append(nameMatches, searchHit{meta: p.meta, kind: kindName, seq: p.seq})
		}
	}
	if len(nameMatches) > 0 {
		slices.SortStableFunc(nameMatches, func(a, b searchHit) int {
			if c := cmp.Compare(matchRank(a.meta.Name, kw), matchRank(b.meta.Name, kw)); c != 0 {
				return c
			}
			return cmp.Compare(a.seq, b.seq)
		})
		return extractMetas(nameMatches)
	}
	if kw == "" {
		return nil
	}

	// No valid name match (or all name candidates were corrupt): scan the
	// descriptions of the remaining manifests.
	var descIdx []int
	for i, t := range tasks {
		if !strings.Contains(strings.ToLower(t.name), kw) {
			descIdx = append(descIdx, i)
		}
	}
	parsed = parseSearchTasks(tasks, descIdx)
	var descMatches []searchHit
	for _, p := range parsed {
		if p.ok && strings.Contains(strings.ToLower(p.meta.Description), kw) {
			descMatches = append(descMatches, searchHit{meta: p.meta, kind: kindDesc, seq: p.seq})
		}
	}
	if len(descMatches) > 50 {
		descMatches = descMatches[:50]
	}
	return extractMetas(descMatches)
}

const (
	kindNone = iota
	kindName
	kindDesc
)

type searchTask struct {
	bucket string
	name   string
	path   string
}

type parsedSearchTask struct {
	meta manifest.Meta
	seq  int
	ok   bool
}

func parseSearchTasks(tasks []searchTask, idxs []int) []parsedSearchTask {
	if len(idxs) == 0 {
		return nil
	}
	out := make([]parsedSearchTask, len(idxs))
	workers := min(runtime.NumCPU(), 8)
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				j := int(next.Add(1) - 1)
				if j >= len(idxs) {
					return
				}
				i := idxs[j]
				t := tasks[i]
				meta, err := manifest.ReadMeta(t.path)
				if err != nil {
					out[j] = parsedSearchTask{seq: i}
					continue
				}
				meta.Name, meta.Bucket = t.name, t.bucket
				out[j] = parsedSearchTask{meta: meta, seq: i, ok: true}
			}
		})
	}
	wg.Wait()
	return out
}

type searchHit struct {
	meta manifest.Meta
	kind int
	seq  int
}

func extractMetas(hits []searchHit) []manifest.Meta {
	out := make([]manifest.Meta, len(hits))
	for i, h := range hits {
		out[i] = h.meta
	}
	return out
}

func matchRank(name, kw string) int {
	lower := strings.ToLower(name)
	switch {
	case lower == kw:
		return 0
	case strings.HasPrefix(lower, kw):
		return 1
	default:
		return 2
	}
}
