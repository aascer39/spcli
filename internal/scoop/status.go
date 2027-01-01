package scoop

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aascer39/spcli/internal/manifest"
)

// AppStatus is the local status of one installed app, mirroring the fields
// computed by Scoop's app_status function.
type AppStatus struct {
	Name             string
	InstalledVersion string
	LatestVersion    string
	MissingDeps      []string
	Outdated         bool
	Failed           bool
	Hold             bool
	Deprecated       bool
	Removed          bool
	Unknown          bool
	Error            string
	Global           bool
	Architecture     string
	Source           string
	Bucket           string
	URL              string
	Updated          time.Time
}

// StatusOptions controls local status calculation.
type StatusOptions struct {
	// Offline skips remote/UNC manifest reads and marks those apps unknown.
	Offline bool
	// MatchName filters apps before reading their metadata. Dependency checks
	// still consider every installed app.
	MatchName func(string) bool
}

type statusOptions struct {
	forceUpdate   bool
	noJunction    bool
	updateNightly bool
}

type statusContext struct {
	opts           statusOptions
	offline        bool
	appsDirs       []string
	cache          *queryCache
	remote         *statusRemoteManifests
	installedNames func() map[string]struct{}
	sharedBuckets  map[bucketManifestKey]func() parsedStatusManifest
}

func statusOptionsFromConfig(cfg map[string]any) statusOptions {
	return statusOptions{
		forceUpdate:   configBool(cfg, "force_update"),
		noJunction:    configBool(cfg, "no_junction"),
		updateNightly: configBool(cfg, "update_nightly"),
	}
}

// ListStatuses returns the computed status of every installed app (local and
// global), in the same order as ListApps.
func (s *Scoop) ListStatuses(opts StatusOptions) ([]AppStatus, error) {
	root := s.effectiveRoot()
	cfg := readScoopConfigForRoot(root)
	cache := newQueryCache()
	apps, err := s.listApps(root, cfg, cache, opts.MatchName)
	if err != nil {
		return nil, err
	}
	dirs := appDirs(root, cfg)
	ctx := statusContext{
		opts:    statusOptionsFromConfig(cfg),
		offline: opts.Offline,
		cache:   cache,
		installedNames: sync.OnceValue(func() map[string]struct{} {
			names := make(map[string]struct{}, len(apps))
			for _, app := range apps {
				if app.Version != "" {
					names[app.Name] = struct{}{}
				}
			}
			return names
		}),
	}
	if !opts.Offline {
		ctx.remote = newStatusRemoteManifests(apps, proxyFromConfig(cfg, s.Runner))
		if ctx.remote != nil {
			defer ctx.remote.client.CloseIdleConnections()
		}
	}
	for _, d := range dirs {
		ctx.appsDirs = append(ctx.appsDirs, d.path)
	}
	ctx.sharedBuckets = s.shareBucketManifests(apps, cache)
	out := make([]AppStatus, len(apps))
	runParallel(len(apps), func(i int) {
		out[i] = s.appStatus(apps[i], ctx)
	})
	return out, nil
}

// LocalStatusesWithOptions returns only apps that need attention.
func (s *Scoop) LocalStatusesWithOptions(opts StatusOptions) ([]AppStatus, error) {
	all, err := s.ListStatuses(opts)
	if err != nil {
		return nil, err
	}
	var out []AppStatus
	for _, st := range all {
		if statusNeedsAttention(st) {
			out = append(out, st)
		}
	}
	return out, nil
}

// LocalStatusesChecked is LocalStatuses with an error return for unreadable
// apps directories and other local discovery failures.
func (s *Scoop) LocalStatusesChecked() ([]AppStatus, error) {
	return s.LocalStatusesWithOptions(StatusOptions{})
}

// LocalStatuses checks all locally installed apps (local and global) in Go,
// replicating `scoop status --local` without spawning PowerShell. Only apps
// that need attention (outdated, failed, held, deprecated, removed, unknown or
// missing dependencies) are returned, in the same order Scoop lists them.
func (s *Scoop) LocalStatuses() []AppStatus {
	statuses, _ := s.LocalStatusesChecked()
	return statuses
}

func statusNeedsAttention(st AppStatus) bool {
	return st.Outdated || st.Failed || st.Deprecated || st.Removed ||
		len(st.MissingDeps) > 0 || st.Unknown || st.Error != ""
}

func globalRootFrom(cfg map[string]any) string {
	if v := strings.TrimSpace(os.Getenv("SCOOP_GLOBAL")); v != "" {
		return v
	}
	if v := configString(cfg, "global_path"); v != "" {
		return v
	}
	if pd := strings.TrimSpace(os.Getenv("ProgramData")); pd != "" {
		return filepath.Join(pd, "scoop")
	}
	return ""
}

func (s *Scoop) appStatus(app InstalledApp, ctx statusContext) AppStatus {
	st := AppStatus{
		Name:             app.Name,
		InstalledVersion: app.Version,
		LatestVersion:    app.Version,
		Failed:           app.Failed,
		Hold:             app.Hold,
		Deprecated:       app.Deprecated,
		Global:           app.Global,
		Architecture:     app.Architecture,
		Source:           app.Source,
		Bucket:           app.Bucket,
		URL:              app.URL,
		Updated:          app.Updated,
	}

	if app.InfoErr != nil {
		st.Unknown = true
		st.Error = app.InfoErr.Error()
		return st
	}

	var manifest parsedStatusManifest
	if load := ctx.sharedBuckets[bucketManifestKey{app.Bucket, app.Name}]; load != nil {
		manifest = load()
	} else {
		manifest = parseLoadedStatusManifest(s.loadStatusManifest(app, ctx))
	}
	switch manifest.state {
	case manifestMissing:
		st.Removed = true
	case manifestUnknown:
		st.Unknown = true
		if manifest.err != nil {
			st.Error = manifest.err.Error()
		}
	case manifestError:
		st.Unknown = true
		if manifest.err != nil {
			st.Error = manifest.err.Error()
		} else {
			st.Error = "读取清单失败"
		}
	default:
		st.LatestVersion = manifest.version
		if st.InstalledVersion != "" {
			res := CompareVersions(st.InstalledVersion, st.LatestVersion, ctx.opts.updateNightly)
			if ctx.opts.forceUpdate {
				st.Outdated = res != 0
			} else {
				st.Outdated = res > 0
			}
		}
		for _, dep := range manifest.depends {
			if !s.appInstalled(dep, ctx) {
				st.MissingDeps = append(st.MissingDeps, dep)
			}
		}
	}
	return st
}

type bucketManifestKey struct {
	bucket string
	app    string
}

type parsedStatusManifest struct {
	version string
	depends []string
	state   manifestState
	err     error
}

func parseLoadedStatusManifest(data []byte, state manifestState, err error) parsedStatusManifest {
	if state != manifestOK {
		return parsedStatusManifest{state: state, err: err}
	}
	version, depends, err := parseStatusManifest(data)
	if err != nil {
		return parsedStatusManifest{state: manifestError, err: err}
	}
	return parsedStatusManifest{version: version, depends: parseDepends(depends)}
}

// Share the read and parse only when local and global installs use the same
// bucket manifest. Each scope still compares its own installed version.
func (s *Scoop) shareBucketManifests(apps []InstalledApp, cache *queryCache) map[bucketManifestKey]func() parsedStatusManifest {
	// listApps returns local entries followed by global entries.
	if len(apps) < 2 || apps[0].Global || !apps[len(apps)-1].Global {
		return nil
	}
	local := make(map[bucketManifestKey]struct{})
	var shared map[bucketManifestKey]func() parsedStatusManifest
	for _, app := range apps {
		if app.Bucket == "" || app.InfoErr != nil {
			continue
		}
		key := bucketManifestKey{app.Bucket, app.Name}
		if !app.Global {
			local[key] = struct{}{}
			continue
		}
		if _, ok := local[key]; !ok {
			continue
		}
		if shared == nil {
			shared = make(map[bucketManifestKey]func() parsedStatusManifest)
		}
		shared[key] = sync.OnceValue(func() parsedStatusManifest {
			return parseLoadedStatusManifest(s.loadBucketManifest(key.bucket, key.app, cache))
		})
	}
	return shared
}

func parseStatusManifest(data []byte) (string, json.RawMessage, error) {
	data = manifest.JSONText(data)
	var m *struct {
		Version string          `json:"version"`
		Depends json.RawMessage `json:"depends"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return "", nil, fmt.Errorf("解析清单失败: %v", err)
	}
	if m == nil {
		return "", nil, fmt.Errorf("解析清单失败: 清单必须是 JSON 对象")
	}
	if strings.TrimSpace(m.Version) == "" {
		return "", nil, fmt.Errorf("解析清单失败: 清单缺少 version")
	}
	return m.Version, m.Depends, nil
}

type manifestState int

const (
	manifestOK manifestState = iota
	manifestMissing
	manifestUnknown
	manifestError
)

// statusReadFile reads manifest files from disk. It is a variable so tests can
// stub UNC share reads without touching a real network share.
var statusReadFile = os.ReadFile

func (s *Scoop) loadStatusManifest(app InstalledApp, ctx statusContext) ([]byte, manifestState, error) {
	if app.Bucket != "" {
		return s.loadBucketManifest(app.Bucket, app.Name, ctx.cache)
	}
	if app.URL != "" {
		if isUNCManifestPath(app.URL) {
			if ctx.offline {
				return nil, manifestUnknown, nil
			}
			data, err := statusReadFile(app.URL)
			if err != nil {
				return nil, manifestUnknown, fmt.Errorf("读取 UNC 清单失败: %w", err)
			}
			return data, manifestOK, nil
		}
		if isHTTPManifestURL(app.URL) {
			if ctx.offline {
				return nil, manifestUnknown, nil
			}
			data, err := ctx.remote.load(app.URL)
			if err != nil {
				return nil, manifestError, fmt.Errorf("读取远程清单失败: %w", err)
			}
			return data, manifestOK, nil
		}
		data, err := localReadFile(app.URL)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, manifestMissing, nil
			}
			return nil, manifestError, err
		}
		return data, manifestOK, nil
	}
	return nil, manifestUnknown, fmt.Errorf("安装元数据缺少 bucket 或 url")
}

func (s *Scoop) loadBucketManifest(bucket, app string, cache *queryCache) ([]byte, manifestState, error) {
	p, found, err := s.findManifestFileCheckedCached(bucket, app, cache)
	if err != nil {
		return nil, manifestError, err
	}
	if !found {
		return nil, manifestMissing, nil
	}
	data, err := localReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, manifestMissing, nil
		}
		return nil, manifestError, err
	}
	return data, manifestOK, nil
}

func isUNCManifestPath(u string) bool {
	return isUNCPath(u)
}

func isHTTPManifestURL(u string) bool {
	lower := strings.ToLower(u)
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "ftp://") ||
		strings.HasPrefix(lower, "ftps://")
}

func isRemoteManifestURL(u string) bool {
	return isUNCManifestPath(u) || isHTTPManifestURL(u)
}

const maxManifestBytes = 4 << 20

// A status invocation shares connections and downloads for identical sources.
// A later invocation creates a new snapshot so upstream changes are visible.
type statusRemoteManifests struct {
	client *http.Client
	files  map[string]cacheEntry[[]byte]
}

func newStatusRemoteManifests(apps []InstalledApp, proxy string) *statusRemoteManifests {
	var counts map[string]int
	for _, app := range apps {
		if app.InfoErr != nil || app.Bucket != "" || !isHTTPManifestURL(app.URL) {
			continue
		}
		if counts == nil {
			counts = make(map[string]int)
		}
		counts[app.URL]++
	}
	if len(counts) == 0 {
		return nil
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = 8
	if proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	m := &statusRemoteManifests{
		client: &http.Client{Timeout: 15 * time.Second, Transport: tr},
		files:  make(map[string]cacheEntry[[]byte]),
	}
	for rawURL, count := range counts {
		if count > 1 {
			m.files[rawURL] = sync.OnceValues(func() ([]byte, error) {
				return m.fetch(rawURL)
			})
		}
	}
	return m
}

func (m *statusRemoteManifests) load(rawURL string) ([]byte, error) {
	if load := m.files[rawURL]; load != nil {
		return load()
	}
	return m.fetch(rawURL)
}

func (m *statusRemoteManifests) fetch(rawURL string) ([]byte, error) {
	resp, err := m.client.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxManifestBytes {
		return nil, fmt.Errorf("远程清单超过 %d 字节限制", maxManifestBytes)
	}
	return data, nil
}

func (s *Scoop) appInstalled(dep string, ctx statusContext) bool {
	name := depAppName(dep)
	if name == "" {
		return true
	}
	// Version discovery already checked the selected local and global apps.
	// Probe the filesystem for other names, since a filter can exclude an
	// installed dependency and filesystem case rules can vary by directory.
	if _, ok := ctx.installedNames()[name]; ok {
		return true
	}
	check := func() bool {
		for _, dir := range ctx.appsDirs {
			if detectInstalledVersion(filepath.Join(dir, name), ctx.opts.noJunction) != "" {
				return true
			}
		}
		return false
	}
	if ctx.cache == nil {
		return check()
	}
	return ctx.cache.appInstalled(name, check)
}

func depAppName(dep string) string {
	dep = strings.TrimSpace(dep)
	if i := strings.Index(dep, "@"); i >= 0 {
		dep = dep[:i]
	}
	if i := strings.LastIndexAny(dep, `/\`); i >= 0 {
		dep = dep[i+1:]
	}
	return dep
}

func parseDepends(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if single == "" {
			return nil
		}
		return []string{single}
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		out := list[:0]
		for _, d := range list {
			if d != "" {
				out = append(out, d)
			}
		}
		return out
	}
	return nil
}

func hasDeprecatedManifestCached(bucketDir, app string, cache *queryCache) bool {
	name := sanitaryPath(app) + ".json"
	if cache != nil {
		return cache.deprecatedHas(bucketDir, name)
	}
	depDir := filepath.Join(bucketDir, "deprecated")
	found := false
	_ = walkRootNoFollowLinks(depDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.EqualFold(d.Name(), name) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func buildDeprecatedSet(bucketDir string) map[string]bool {
	set := map[string]bool{}
	depDir := filepath.Join(bucketDir, "deprecated")
	_ = walkRootNoFollowLinks(depDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(d.Name()), ".json") {
			set[foldKey(d.Name())] = true
		}
		return nil
	})
	return set
}

// foldKey maps a string to a canonical key for strings.EqualFold matching:
// ASCII names use lowercase. For Unicode, pick the smallest rune in each
// SimpleFold cycle, then lowercase any ASCII letter that this yields.
func foldKey(s string) string {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return foldUnicodeKey(s)
		}
	}
	return strings.ToLower(s)
}

func foldUnicodeKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		minRune := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < minRune {
				minRune = f
			}
		}
		if minRune >= 'A' && minRune <= 'Z' {
			minRune += 'a' - 'A'
		}
		b.WriteRune(minRune)
	}
	return b.String()
}

func (s *Scoop) findManifestFileChecked(bucket, app string) (string, bool, error) {
	return s.findManifestFileCheckedCached(bucket, app, nil)
}

func (s *Scoop) findManifestFileCheckedCached(bucket, app string, cache *queryCache) (string, bool, error) {
	if isUNCPath(bucket) {
		return "", false, fmt.Errorf("UNC 清单路径默认不访问: %s", bucket)
	}
	layout, err := s.bucketLayout(bucket, cache)
	if err != nil {
		return "", false, err
	}
	if !layout.exists {
		return "", false, nil
	}
	name := sanitaryPath(app) + ".json"
	if cand := filepath.Join(layout.manifestsDir, name); fileExists(cand) {
		return cand, true, nil
	}
	mode := "modern"
	skip := map[string]bool{".git": true}
	if layout.manifestsDir == layout.dir {
		mode = "legacy"
		skip["deprecated"] = true
	}
	p, err := findManifestInTreeCached(cache, layout.manifestsDir, mode, name, skip)
	return p, p != "", err
}

func (s *Scoop) bucketLayout(bucket string, cache *queryCache) (bucketLayout, error) {
	compute := func() (bucketLayout, error) {
		dir := s.BucketDir(bucket)
		modern := filepath.Join(dir, "bucket")
		modernStat, modernErr := localStat(modern)
		if modernErr == nil && modernStat.IsDir() {
			// A reachable manifest directory also proves its bucket root exists.
			return bucketLayout{dir: dir, manifestsDir: modern, exists: true}, nil
		}
		st, err := localStat(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return bucketLayout{dir: dir}, nil
			}
			return bucketLayout{dir: dir}, err
		}
		if !st.IsDir() {
			return bucketLayout{dir: dir}, nil
		}
		manifestsDir, err := resolveManifestsDir(dir, modern, modernStat, modernErr)
		if err != nil {
			return bucketLayout{dir: dir}, err
		}
		return bucketLayout{dir: dir, manifestsDir: manifestsDir, exists: true}, nil
	}
	if cache == nil {
		return compute()
	}
	return cache.layout(bucket, compute)
}

func fileExists(path string) bool {
	st, err := localStat(path)
	return err == nil && !st.IsDir()
}

func findManifestInTreeCached(cache *queryCache, root, mode, name string, skip map[string]bool) (string, error) {
	if cache == nil {
		return findManifestInTree(root, name, skip)
	}
	idx, buildErr := cache.tree(root+"\x00"+mode, func() (manifestTreeIndex, error) {
		names, err := buildManifestTree(root, skip)
		return manifestTreeIndex{names: names}, err
	})
	// A match found before the first walk error wins, matching the abort-on-
	// match and abort-on-error order of findManifestInTree.
	if p, ok := idx.names[foldKey(name)]; ok {
		return p, nil
	}
	if buildErr != nil {
		return "", buildErr
	}
	return "", nil
}

func buildManifestTree(root string, skip map[string]bool) (map[string]string, error) {
	names := map[string]string{}
	err := walkRootNoFollowLinks(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && skip[strings.ToLower(d.Name())] {
				return fs.SkipDir
			}
			return nil
		}
		key := foldKey(d.Name())
		if _, ok := names[key]; !ok {
			names[key] = p
		}
		return nil
	})
	return names, err
}

func findManifestInTree(root, name string, skip map[string]bool) (string, error) {
	walkRoot, err := resolveWalkRoot(root)
	if err != nil {
		return "", err
	}
	match, err := findManifestInDir(walkRoot, name, skip)
	if err != nil || match == "" || walkRoot == root {
		return match, err
	}
	rel, err := filepath.Rel(walkRoot, match)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, rel), nil
}

// ReadDir orders entries by name. Visiting each in that order preserves the
// first match and error order while only building paths for directories and
// matching files.
func findManifestInDir(dir, name string, skip map[string]bool) (string, error) {
	entries, err := localReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || skip[strings.ToLower(entry.Name())] {
				continue
			}
			match, err := findManifestInDir(filepath.Join(dir, entry.Name()), name, skip)
			if err != nil || match != "" {
				return match, err
			}
		} else if strings.EqualFold(entry.Name(), name) {
			return filepath.Join(dir, entry.Name()), nil
		}
	}
	return "", nil
}

// --- Version comparison (ported from Scoop's lib/versions.ps1) ---

type versionPart struct {
	s     string
	num   int64
	isNum bool
}

var letterRunRe = regexp.MustCompile(`[a-zA-Z]+`)

// CompareVersions implements Scoop's Compare-Version. It returns 0 when the
// versions are equal, 1 when difference is newer than reference and -1 when
// difference is older.
func CompareVersions(reference, difference string, updateNightly bool) int {
	if reference == difference {
		return 0
	}
	if isSimpleNumericVersion(reference) && isSimpleNumericVersion(difference) {
		return compareNumericVersions(reference, difference)
	}
	return compareVersions(reference, difference, "-", updateNightly)
}

// Restrict the fast path to nonempty decimal components that fit in int64.
// The general comparison handles suffixes, empty components, and overflow.
func isSimpleNumericVersion(version string) bool {
	digits := 0
	for i := range len(version) {
		switch c := version[i]; {
		case c >= '0' && c <= '9':
			digits++
			if digits > 18 {
				return false
			}
		case c == '.' && digits > 0:
			digits = 0
		default:
			return false
		}
	}
	return digits > 0
}

func compareNumericVersions(reference, difference string) int {
	for {
		refPart, refRest, refMore := strings.Cut(reference, ".")
		diffPart, diffRest, diffMore := strings.Cut(difference, ".")
		ref, _ := strconv.ParseInt(refPart, 10, 64)
		diff, _ := strconv.ParseInt(diffPart, 10, 64)
		if order := cmp.Compare(diff, ref); order != 0 {
			return order
		}
		if !refMore || !diffMore {
			switch {
			case diffMore:
				return 1
			case refMore:
				return -1
			default:
				return 0
			}
		}
		reference, difference = refRest, diffRest
	}
}

func compareVersions(reference, difference, delim string, updateNightly bool) int {
	reference = strings.ReplaceAll(reference, "+", "-")
	difference = strings.ReplaceAll(difference, "+", "-")
	if strings.EqualFold(reference, difference) {
		return 0
	}
	ref := splitVersion(reference, delim)
	diff := splitVersion(difference, delim)
	if len(ref) > 0 && len(diff) > 0 && ref[0].s == "nightly" && diff[0].s == "nightly" {
		if !updateNightly {
			return 0
		}
		today := time.Now().Format("20060102")
		refDate := today
		if len(ref) > 1 {
			refDate = ref[1].s
		}
		diffDate := today
		if len(diff) > 1 {
			diffDate = diff[1].s
		}
		return compareVersionStrings(diffDate, refDate)
	}
	n := max(len(ref), len(diff))
	for i := 0; i < n; i++ {
		if i >= len(ref) {
			if isPrereleasePart(diff[i]) {
				return -1
			}
			return 1
		}
		if i >= len(diff) {
			if isPrereleasePart(ref[i]) {
				return 1
			}
			return -1
		}
		rp, dp := ref[i], diff[i]
		if strings.Contains(rp.s, ".") || strings.Contains(dp.s, ".") {
			if r := compareVersions(rp.s, dp.s, ".", updateNightly); r != 0 {
				return r
			}
			continue
		}
		if strings.Contains(rp.s, "_") || strings.Contains(dp.s, "_") {
			if r := compareVersions(rp.s, dp.s, "_", updateNightly); r != 0 {
				return r
			}
			continue
		}
		if r := compareVersionPart(dp, rp); r != 0 {
			return r
		}
	}
	return 0
}

func splitVersion(v, delim string) []versionPart {
	v = letterRunRe.ReplaceAllString(v, delim+"$0"+delim)
	raw := strings.Split(v, delim)
	parts := make([]versionPart, 0, len(raw))
	for _, p := range raw {
		if p == "" {
			continue
		}
		if isAllDigits(p) {
			if n, err := strconv.ParseInt(p, 10, 64); err == nil {
				parts = append(parts, versionPart{s: p, num: n, isNum: true})
				continue
			}
		}
		parts = append(parts, versionPart{s: p})
	}
	return parts
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareVersionPart(diff, ref versionPart) int {
	if diff.isNum && ref.isNum {
		return cmp.Compare(diff.num, ref.num)
	}
	return compareVersionStrings(diff.s, ref.s)
}

func compareVersionStrings(diff, ref string) int {
	return cmp.Compare(strings.ToLower(diff), strings.ToLower(ref))
}

func isPrereleasePart(p versionPart) bool {
	s := strings.ToLower(p.s)
	return strings.Contains(s, "alpha") || strings.Contains(s, "beta") ||
		strings.Contains(s, "rc") || strings.Contains(s, "pre")
}
