package scoop

import (
	"cmp"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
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
}

type statusOptions struct {
	forceUpdate   bool
	noJunction    bool
	updateNightly bool
}

type statusContext struct {
	localApps  string
	globalApps string
	opts       statusOptions
}

// LocalStatuses checks all locally installed apps (local and global) in Go,
// replicating `scoop status --local` without spawning PowerShell. Only apps
// that need attention (outdated, failed, held, deprecated, removed or missing
// dependencies) are returned, in the same order Scoop lists them.
func (s *Scoop) LocalStatuses() []AppStatus {
	cfg := readScoopConfig()
	opts := statusOptions{
		forceUpdate:   configBool(cfg, "force_update"),
		noJunction:    configBool(cfg, "no_junction"),
		updateNightly: configBool(cfg, "update_nightly"),
	}
	ctx := statusContext{localApps: s.AppsDir(), opts: opts}
	if g := s.globalRoot(cfg); g != "" && !strings.EqualFold(filepath.Clean(g), filepath.Clean(s.Root)) {
		ctx.globalApps = filepath.Join(g, "apps")
	}

	var out []AppStatus
	for _, appsDir := range []string{ctx.localApps, ctx.globalApps} {
		if appsDir == "" {
			continue
		}
		entries, err := os.ReadDir(appsDir)
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() && !strings.EqualFold(e.Name(), "scoop") {
				names = append(names, e.Name())
			}
		}
		slices.Sort(names)
		for _, app := range names {
			if st, ok := s.appStatus(app, appsDir, ctx); ok {
				out = append(out, st)
			}
		}
	}
	return out
}

func (s *Scoop) globalRoot(cfg map[string]any) string {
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

func (s *Scoop) appStatus(app, appsDir string, ctx statusContext) (AppStatus, bool) {
	appDir := filepath.Join(appsDir, app)
	currentDir := filepath.Join(appDir, "current")
	_, curErr := os.Stat(currentDir)
	hasCurrent := ctx.opts.noJunction || curErr == nil

	version := detectInstalledVersion(appDir, ctx.opts.noJunction)
	info := readStatusInstallInfo(appDir, version)

	st := AppStatus{
		Name:             app,
		InstalledVersion: version,
		LatestVersion:    version,
		Failed:           !(hasCurrent && version != ""),
		Hold:             info.hold,
	}

	// Scoop's Find-BucketDirectory defaults an empty bucket name to "main".
	depBucket := info.bucket
	if depBucket == "" {
		depBucket = "main"
	}
	st.Deprecated = hasDeprecatedManifest(s.BucketDir(depBucket), app)

	manifestData := s.loadStatusManifest(app, info)
	var m struct {
		Version string          `json:"version"`
		Depends json.RawMessage `json:"depends"`
	}
	manifestOK := len(manifestData) > 0 && json.Unmarshal(manifestData, &m) == nil
	if !manifestOK {
		st.Removed = true
	} else {
		if m.Version != "" {
			st.LatestVersion = m.Version
		}
		if st.InstalledVersion != "" && st.LatestVersion != "" {
			res := CompareVersions(st.InstalledVersion, st.LatestVersion, ctx.opts.updateNightly)
			if ctx.opts.forceUpdate {
				st.Outdated = res != 0
			} else {
				st.Outdated = res > 0
			}
		}
		for _, dep := range parseDepends(m.Depends) {
			if !s.appInstalled(dep, ctx) {
				st.MissingDeps = append(st.MissingDeps, dep)
			}
		}
	}

	if !st.Outdated && !st.Failed && !st.Deprecated && !st.Removed && len(st.MissingDeps) == 0 {
		return AppStatus{}, false
	}
	return st, true
}

func (s *Scoop) loadStatusManifest(app string, info statusInstallInfo) []byte {
	if info.bucket != "" {
		p, ok := s.findManifestFile(info.bucket, app)
		if !ok {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		return data
	}
	if info.url == "" {
		return nil
	}
	if isRemoteManifestURL(info.url) {
		data, err := s.fetchManifestURL(info.url)
		if err == nil {
			return data
		}
		// Scoop falls back to parse_json on the URL as a local path after a
		// failed remote fetch.
	}
	data, err := os.ReadFile(info.url)
	if err != nil {
		return nil
	}
	return data
}

func isRemoteManifestURL(u string) bool {
	return strings.HasPrefix(u, `\\`) ||
		strings.HasPrefix(u, "http://") ||
		strings.HasPrefix(u, "https://") ||
		strings.HasPrefix(u, "ftp://") ||
		strings.HasPrefix(u, "ftps://")
}

func (s *Scoop) fetchManifestURL(rawURL string) ([]byte, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxy := s.ScoopProxy(); proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{Timeout: 15 * time.Second, Transport: tr}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, os.ErrNotExist
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func (s *Scoop) appInstalled(dep string, ctx statusContext) bool {
	name := depAppName(dep)
	if name == "" {
		return true
	}
	for _, appsDir := range []string{ctx.localApps, ctx.globalApps} {
		if appsDir == "" {
			continue
		}
		if detectInstalledVersion(filepath.Join(appsDir, name), ctx.opts.noJunction) != "" {
			return true
		}
	}
	return false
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

type statusInstallInfo struct {
	bucket string
	url    string
	hold   bool
}

func readStatusInstallInfo(appDir, version string) statusInstallInfo {
	dir := filepath.Join(appDir, version)
	for _, name := range []string{"scoop-install.json", "install.json"} {
		p := filepath.Join(dir, name)
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var raw struct {
			Bucket string `json:"bucket"`
			URL    string `json:"url"`
			Hold   bool   `json:"hold"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return statusInstallInfo{}
		}
		return statusInstallInfo{bucket: raw.Bucket, url: raw.URL, hold: raw.Hold}
	}
	return statusInstallInfo{}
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
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	return m.Version
}

// installedVersionFallback mirrors Get-InstalledVersion: version directories
// are ordered by the LastWriteTimeUtc of their install metadata and the newest
// one wins.
func installedVersionFallback(appDir string) string {
	entries, err := os.ReadDir(appDir)
	if err != nil {
		return ""
	}
	type versionDir struct {
		name string
		mod  time.Time
	}
	var vers []versionDir
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.EqualFold(name, "current") || isOldBackupDir(name) {
			continue
		}
		var newest time.Time
		for _, f := range []string{"scoop-install.json", "install.json"} {
			if fi, err := os.Stat(filepath.Join(appDir, name, f)); err == nil && !fi.IsDir() {
				if fi.ModTime().After(newest) {
					newest = fi.ModTime()
				}
			}
		}
		if newest.IsZero() {
			continue
		}
		vers = append(vers, versionDir{name: name, mod: newest})
	}
	if len(vers) == 0 {
		return ""
	}
	slices.SortStableFunc(vers, func(a, b versionDir) int {
		if c := a.mod.Compare(b.mod); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	return vers[len(vers)-1].name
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

func hasDeprecatedManifest(bucketDir, app string) bool {
	depDir := filepath.Join(bucketDir, "deprecated")
	if st, err := os.Stat(depDir); err != nil || !st.IsDir() {
		return false
	}
	name := sanitaryPath(app) + ".json"
	found := false
	_ = filepath.WalkDir(depDir, func(_ string, d fs.DirEntry, err error) error {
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

func (s *Scoop) findManifestFile(bucket, app string) (string, bool) {
	dir := s.BucketDir(bucket)
	name := sanitaryPath(app) + ".json"
	for _, cand := range []string{
		filepath.Join(s.ManifestsDir(bucket), name),
		filepath.Join(dir, name),
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, true
		}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", false
	}
	result := ""
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if strings.EqualFold(d.Name(), ".git") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.EqualFold(d.Name(), name) {
			result = p
			return fs.SkipAll
		}
		return nil
	})
	return result, result != ""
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
	return compareVersions(reference, difference, "-", updateNightly)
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
