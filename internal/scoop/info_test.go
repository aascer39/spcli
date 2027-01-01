package scoop

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// installUNCSpy replaces the local query filesystem hooks with spies that fail
// the test and refuse to access any UNC path. It never touches a real share.
func installUNCSpy(t *testing.T) {
	t.Helper()
	origStat, origLstat := localStat, localLstat
	origReadFile, origReadDir, origWalkDir := localReadFile, localReadDir, localWalkDir
	t.Cleanup(func() {
		localStat, localLstat = origStat, origLstat
		localReadFile, localReadDir, localWalkDir = origReadFile, origReadDir, origWalkDir
	})
	check := func(op, p string) error {
		lower := strings.ToLower(p)
		if isUNCPath(p) || strings.Contains(lower, "spcli-unc") ||
			strings.Contains(lower, "server/share") || strings.Contains(lower, `server\share`) {
			err := fmt.Errorf("unexpected UNC access during %s: %q", op, p)
			t.Errorf("%v", err)
			return err
		}
		return nil
	}
	localStat = func(p string) (os.FileInfo, error) {
		if err := check("stat", p); err != nil {
			return nil, err
		}
		return origStat(p)
	}
	localLstat = func(p string) (os.FileInfo, error) {
		if err := check("lstat", p); err != nil {
			return nil, err
		}
		return origLstat(p)
	}
	localReadFile = func(p string) ([]byte, error) {
		if err := check("readfile", p); err != nil {
			return nil, err
		}
		return origReadFile(p)
	}
	localReadDir = func(p string) ([]os.DirEntry, error) {
		if err := check("readdir", p); err != nil {
			return nil, err
		}
		return origReadDir(p)
	}
	localWalkDir = func(root string, fn fs.WalkDirFunc) error {
		if err := check("walkdir", root); err != nil {
			return err
		}
		return origWalkDir(root, fn)
	}
}

func TestInfoUNCRootsManifestsAndProxyInitNeverAccessShares(t *testing.T) {
	cfgHome := isolateScoopEnv(t)
	installUNCSpy(t)
	root := t.TempDir()

	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "localapp.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "localapp", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "localapp", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	writeFile(t, filepath.Join(root, "apps", "unc1", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "unc1", "1.0", "scoop-install.json"),
		`{"url":"\\\\spcli-unc-host\\spcli-unc-share\\app.json"}`)
	writeFile(t, filepath.Join(root, "apps", "unc2", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "unc2", "1.0", "scoop-install.json"),
		`{"url":"//spcli-unc-host/spcli-unc-share/app2.json"}`)

	s := &Scoop{Root: root}
	for _, name := range []string{"unc1", "unc2"} {
		res := s.Info(name)
		if !res.Installed || res.ManifestStatus != "unknown" || res.ManifestError == "" {
			t.Errorf("%s info = %+v, want unknown manifest without UNC access", name, res)
		}
	}

	for _, spec := range []string{
		"//spcli-unc-host/spcli-unc-share/app",
		`\\spcli-unc-host\spcli-unc-share\app`,
	} {
		res := s.Info(spec)
		if res.ManifestStatus != "unknown" || res.ManifestError == "" {
			t.Errorf("explicit UNC spec %q info = %+v, want unknown", spec, res)
		}
	}

	// A local app still resolves normally even when the global root is UNC.
	t.Setenv("SCOOP_GLOBAL", `\\spcli-unc-host\spcli-unc-share`)
	if res := s.Info("localapp"); !res.Installed || res.InstallUnknown || res.ManifestStatus != "ok" || res.ManifestVersion != "1.0" {
		t.Errorf("localapp with UNC global = %+v", res)
	}
	if res := s.Info("notlocal"); res.Installed || !res.InstallUnknown || res.InstallError == "" || res.ManifestStatus != "unknown" {
		t.Errorf("notlocal with UNC global = %+v, want unknown install and manifest", res)
	}

	// Explicit UNC root: info and proxy initialization must not read its
	// config.json and should fall back to the local XDG config.
	writeScoopConfig(t, cfgHome, `{"proxy":"http://local-proxy:8080"}`)
	for _, uncRoot := range []string{
		`\\spcli-unc-host\spcli-unc-share`,
		"//spcli-unc-host/spcli-unc-share",
	} {
		unc := &Scoop{Root: uncRoot}
		if got := unc.ScoopProxyLocal(); got != "http://local-proxy:8080" {
			t.Errorf("ScoopProxyLocal(%q) = %q, want local XDG proxy", uncRoot, got)
		}
		res := unc.Info("app")
		if res.Installed || !res.InstallUnknown || res.InstallError == "" || res.ManifestStatus != "unknown" {
			t.Errorf("Info with UNC root %q = %+v, want unknown", uncRoot, res)
		}
	}
}

func TestInfoUNCRootReturnsBeforeReadingConfig(t *testing.T) {
	isolateScoopEnv(t)
	origRead := localReadFile
	t.Cleanup(func() { localReadFile = origRead })
	localReadFile = func(p string) ([]byte, error) {
		t.Errorf("Info with UNC root read %s", p)
		return nil, fs.ErrPermission
	}
	for _, uncRoot := range []string{
		`\\spcli-unc-host\spcli-unc-share`,
		"//spcli-unc-host/spcli-unc-share",
	} {
		res := (&Scoop{Root: uncRoot}).Info("app")
		if res.Installed || !res.InstallUnknown || res.InstallError == "" || res.ManifestStatus != "unknown" {
			t.Errorf("Info with UNC root %q = %+v, want unknown install", uncRoot, res)
		}
	}
}

func TestInfoStatFailureIsUnknownNotInstalled(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "app.json"), `{"version":"1.0"}`)
	appDir := filepath.Join(root, "apps", "app")

	origStat := localStat
	t.Cleanup(func() { localStat = origStat })
	localStat = func(p string) (os.FileInfo, error) {
		if p == appDir {
			return nil, fs.ErrPermission
		}
		return origStat(p)
	}

	res := (&Scoop{Root: root}).Info("app")
	if res.Installed || !res.InstallUnknown || res.InstallError == "" || res.ManifestStatus != "unknown" {
		t.Errorf("stat failure info = %+v, want not installed and unknown", res)
	}
}

func TestInfoInstalledUsesInstalledSourceManifest(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)

	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "nu.json"),
		`{"version":"2.0","description":"Nu shell","homepage":"https://nushell.sh","depends":["git","7zip"]}`)
	writeFile(t, filepath.Join(root, "apps", "nu", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "nu", "1.0", "scoop-install.json"),
		`{"bucket":"main","architecture":"64bit","hold":true}`)

	// Same app name in another bucket with a much newer version must not be
	// used as the installed app's manifest.
	writeFile(t, filepath.Join(root, "buckets", "aaa", "bucket", "nu.json"),
		`{"version":"9.9.9","description":"wrong source"}`)

	s := &Scoop{Root: root}
	res := s.Info("nu")
	if !res.Installed || res.InstallUnknown || res.Global || res.InstalledVersion != "1.0" ||
		res.Source != "main" || res.Bucket != "main" || res.Architecture != "64bit" || !res.Hold {
		t.Errorf("installed fields = %+v", res)
	}
	if res.ManifestStatus != "ok" || res.ManifestSource != "main" || res.ManifestVersion != "2.0" ||
		res.Description != "Nu shell" || res.Homepage != "https://nushell.sh" ||
		len(res.Depends) != 2 || res.Depends[0] != "git" || res.Depends[1] != "7zip" {
		t.Errorf("manifest fields = %+v", res)
	}
	if len(res.Candidates) != 0 {
		t.Errorf("installed info should not search other buckets, candidates=%v", res.Candidates)
	}

	// Global app scope.
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "gapp.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(global, "apps", "gapp", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(global, "apps", "gapp", "1.0", "scoop-install.json"), `{"bucket":"main"}`)
	gres := s.Info("gapp")
	if !gres.Installed || !gres.Global || gres.InstalledVersion != "1.0" || gres.ManifestStatus != "ok" {
		t.Errorf("global info = %+v", gres)
	}
}

func TestInfoManifestOnlyMultipleBucketsAndExplicitBucket(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()

	writeFile(t, filepath.Join(root, "buckets", "beta", "bucket", "foo.json"),
		`{"version":"2.0","description":"from beta"}`)
	writeFile(t, filepath.Join(root, "buckets", "alpha", "bucket", "nested", "foo.json"),
		`{"version":"1.0","description":"from alpha"}`)

	var rootStats atomic.Int64
	originalStat := localStat
	t.Cleanup(func() { localStat = originalStat })
	localStat = func(path string) (os.FileInfo, error) {
		if path == filepath.Join(root, "buckets", "alpha") || path == filepath.Join(root, "buckets", "beta") {
			rootStats.Add(1)
		}
		return originalStat(path)
	}

	s := &Scoop{Root: root}
	res := s.Info("foo")
	if res.Installed || res.InstallUnknown || res.ManifestStatus != "ok" {
		t.Fatalf("manifest-only info = %+v", res)
	}
	if res.ManifestSource != "alpha" || res.ManifestVersion != "1.0" || res.Description != "from alpha" {
		t.Errorf("selected = %+v, want alpha 1.0", res)
	}
	if len(res.Candidates) != 2 || res.Candidates[0] != "alpha" || res.Candidates[1] != "beta" {
		t.Errorf("candidates = %v, want [alpha beta]", res.Candidates)
	}

	explicit := s.Info("beta/foo")
	if explicit.ManifestStatus != "ok" || explicit.ManifestSource != "beta" ||
		explicit.ManifestVersion != "2.0" || len(explicit.Candidates) != 0 {
		t.Errorf("explicit bucket info = %+v", explicit)
	}
	if got := rootStats.Load(); got != 0 {
		t.Errorf("stat calls on modern bucket roots = %d, want 0", got)
	}
}

func BenchmarkInfoAcrossBuckets(b *testing.B) {
	root := b.TempDir()
	b.Setenv("SCOOP_GLOBAL", filepath.Join(root, "global"))
	b.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	for i := range 8 {
		dir := filepath.Join(root, "buckets", fmt.Sprintf("bucket-%02d", i), "bucket")
		writeFile(b, filepath.Join(dir, "app.json"), `{"version":"1.0"}`)
	}
	s := &Scoop{Root: root}
	b.ReportAllocs()
	for b.Loop() {
		if got := s.Info("app"); got.ManifestStatus != "ok" || len(got.Candidates) != 8 {
			b.Fatalf("unexpected info: %+v", got)
		}
	}
}

func BenchmarkInfoNestedManifest(b *testing.B) {
	root := b.TempDir()
	b.Setenv("SCOOP_GLOBAL", filepath.Join(root, "global"))
	b.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	dir := filepath.Join(root, "buckets", "main", "bucket")
	for i := range 500 {
		writeFile(b, filepath.Join(dir, fmt.Sprintf("app%04d.json", i)), `{"version":"1.0"}`)
	}
	writeFile(b, filepath.Join(dir, "nested", "target.json"), `{"version":"2.0"}`)
	s := &Scoop{Root: root}
	b.ReportAllocs()
	for b.Loop() {
		if got := s.Info("main/target"); got.ManifestStatus != "ok" || got.ManifestVersion != "2.0" {
			b.Fatalf("unexpected info: %+v", got)
		}
	}
}

func TestInfoURLInstallAutoGeneratedAndRemoteSkipped(t *testing.T) {
	isolateScoopEnv(t)
	installUNCSpy(t)
	root := t.TempDir()

	workspace := filepath.Join(root, "workspace", "auto.json")
	writeFile(t, workspace, `{"version":"3.0","description":"auto"}`)
	writeFile(t, filepath.Join(root, "apps", "auto", "current", "scoop-manifest.json"), `{"version":"3.0"}`)
	writeFile(t, filepath.Join(root, "apps", "auto", "3.0", "scoop-install.json"),
		fmt.Sprintf(`{"url":%q}`, workspace))

	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"version":"4.0"}`)
	}))
	defer srv.Close()
	writeFile(t, filepath.Join(root, "apps", "remote", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "remote", "1.0", "scoop-install.json"),
		fmt.Sprintf(`{"url":%q}`, srv.URL+"/app.json"))
	writeFile(t, filepath.Join(root, "apps", "unc", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "unc", "1.0", "scoop-install.json"),
		`{"url":"\\\\server\\share\\unc.json"}`)

	s := &Scoop{Root: root}
	auto := s.Info("auto")
	if !auto.Installed || auto.Source != "<auto-generated>" || auto.ManifestStatus != "ok" ||
		auto.ManifestSource != "<auto-generated>" || auto.ManifestVersion != "3.0" ||
		auto.ManifestPath != workspace {
		t.Errorf("auto info = %+v", auto)
	}

	remote := s.Info("remote")
	if !remote.Installed || remote.Source != srv.URL+"/app.json" || remote.ManifestStatus != "unknown" ||
		remote.ManifestVersion != "" || remote.ManifestError == "" {
		t.Errorf("remote info = %+v", remote)
	}
	if hits.Load() != 0 {
		t.Errorf("info made %d HTTP requests by default", hits.Load())
	}

	unc := s.Info("unc")
	if !unc.Installed || unc.ManifestStatus != "unknown" || unc.ManifestError == "" {
		t.Errorf("unc info = %+v", unc)
	}
}

func TestInfoDeprecatedMissingAndCorrupt(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "buckets", "main", "deprecated", "old.json"),
		`{"version":"1.0","description":"old app"}`)
	writeFile(t, filepath.Join(root, "apps", "old", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "old", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "bad.json"), `{not json`)
	writeFile(t, filepath.Join(root, "apps", "badmeta", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "badmeta", "1.0", "scoop-install.json"), `{broken`)
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "badmeta.json"), `{"version":"2.0"}`)

	s := &Scoop{Root: root}
	old := s.Info("old")
	if !old.Installed || !old.Deprecated || old.ManifestStatus != "ok" || old.ManifestVersion != "1.0" ||
		old.ManifestSource != "main" {
		t.Errorf("old info = %+v", old)
	}

	bad := s.Info("bad")
	if bad.Installed || bad.ManifestStatus != "error" || bad.ManifestError == "" {
		t.Errorf("corrupt manifest info = %+v", bad)
	}

	missing := s.Info("nope")
	if missing.Installed || missing.ManifestStatus != "missing" || missing.ManifestError != "" {
		t.Errorf("missing info = %+v", missing)
	}

	bm := s.Info("badmeta")
	if !bm.Installed || !bm.InstallUnknown || bm.InstallError == "" || bm.ManifestStatus != "unknown" ||
		bm.ManifestError == "" || bm.ManifestVersion != "" {
		t.Errorf("corrupt metadata info = %+v", bm)
	}
}

func TestInfoMissingManifestAndExplicitMissingBucket(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "apps", "nomani", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "nomani", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	s := &Scoop{Root: root}
	res := s.Info("nomani")
	if !res.Installed || res.ManifestStatus != "missing" || res.ManifestSource != "main" {
		t.Errorf("installed without manifest = %+v", res)
	}
	explicit := s.Info("extras/whatever")
	if explicit.ManifestStatus != "missing" || explicit.ManifestSource != "extras" {
		t.Errorf("explicit missing = %+v", explicit)
	}
}
