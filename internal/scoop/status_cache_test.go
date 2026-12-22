package scoop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStatusFoldKeyMatchesEqualFold(t *testing.T) {
	for _, pair := range [][2]string{
		{"test-s.json", "test-\u017f.json"},
		{"Test-App", "test-app"},
		{"K", "k"},
		{"K", "\u212a"},
		{"STRASSE", "strasse"},
	} {
		if got, want := foldKey(pair[0]), foldKey(pair[1]); got != want {
			t.Errorf("foldKey(%q) = %q, foldKey(%q) = %q, want equal", pair[0], got, pair[1], want)
		}
	}
	if foldKey("abc") == foldKey("abd") {
		t.Error("foldKey collapsed distinct names")
	}
}

func TestStatusCachedIndexMatchesUncached(t *testing.T) {
	isolateScoopEnv(t)

	t.Run("modern_nested_long_s", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "nested", "test-\u017f.json"), `{"version":"2.0"}`)
		s := &Scoop{Root: root}
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "test-s", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "test-s", newQueryCache())
		if ok1 != ok2 || p1 != p2 || (err1 == nil) != (err2 == nil) || !ok1 || p1 == "" {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v)", p1, ok1, err1, p2, ok2, err2)
		}
	})

	t.Run("modern_nested_ascii_case", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "nested", "TEST-app.json"), `{"version":"2.0"}`)
		s := &Scoop{Root: root}
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "Test-App", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "Test-App", newQueryCache())
		if ok1 != ok2 || p1 != p2 || (err1 == nil) != (err2 == nil) || !ok1 {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v)", p1, ok1, err1, p2, ok2, err2)
		}
	})

	t.Run("nested_first_match_and_direct_priority", func(t *testing.T) {
		root := t.TempDir()
		base := filepath.Join(root, "buckets", "main", "bucket")
		writeFile(t, filepath.Join(base, "a", "foo.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(base, "b", "FOO.json"), `{"version":"2.0"}`)
		s := &Scoop{Root: root}
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "foo", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "foo", newQueryCache())
		if ok1 != ok2 || p1 != p2 || err1 != nil || err2 != nil || !ok1 {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v)", p1, ok1, err1, p2, ok2, err2)
		}
		if !samePath(p1, filepath.Join(base, "a", "foo.json")) {
			t.Fatalf("first nested match = %q, want a/foo.json", p1)
		}

		direct := filepath.Join(base, "foo.json")
		writeFile(t, direct, `{"version":"3.0"}`)
		p3, ok3, err3 := s.findManifestFileCheckedCached("main", "foo", newQueryCache())
		if err3 != nil || !ok3 || !samePath(p3, direct) {
			t.Fatalf("direct manifest = (%q,%v,%v), want %q", p3, ok3, err3, direct)
		}
	})

	t.Run("legacy_layout_long_s_and_deprecated", func(t *testing.T) {
		root := t.TempDir()
		bucketDir := filepath.Join(root, "buckets", "main")
		writeFile(t, filepath.Join(bucketDir, "test-\u017f.json"), `{"version":"2.0"}`)
		writeFile(t, filepath.Join(bucketDir, "deprecated", "test-\u017f.json"), `{"version":"1.0"}`)
		s := &Scoop{Root: root}
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "test-s", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "test-s", newQueryCache())
		if ok1 != ok2 || p1 != p2 || err1 != nil || err2 != nil || !ok1 || !samePath(p1, filepath.Join(bucketDir, "test-\u017f.json")) {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v)", p1, ok1, err1, p2, ok2, err2)
		}
		if !hasDeprecatedManifestCached(bucketDir, "test-s", nil) ||
			!hasDeprecatedManifestCached(bucketDir, "test-s", newQueryCache()) {
			t.Error("deprecated long s lookup should match in both cached and uncached paths")
		}
	})

	t.Run("legacy_deprecated_only_is_not_active", func(t *testing.T) {
		root := t.TempDir()
		bucketDir := filepath.Join(root, "buckets", "main")
		writeFile(t, filepath.Join(bucketDir, "deprecated", "test-\u017f.json"), `{"version":"1.0"}`)
		s := &Scoop{Root: root}
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "test-s", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "test-s", newQueryCache())
		if ok1 != ok2 || p1 != p2 || err1 != err2 || ok1 {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v), want not found", p1, ok1, err1, p2, ok2, err2)
		}
	})

	t.Run("root_link", func(t *testing.T) {
		root := t.TempDir()
		target := t.TempDir()
		writeFile(t, filepath.Join(target, "bucket", "nested", "test-\u017f.json"), `{"version":"2.0"}`)
		link := filepath.Join(root, "buckets", "main")
		if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
			t.Fatal(err)
		}
		makeDirLink(t, link, target)
		s := &Scoop{Root: root}
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "test-s", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "test-s", newQueryCache())
		if ok1 != ok2 || p1 != p2 || err1 != nil || err2 != nil || !ok1 {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v)", p1, ok1, err1, p2, ok2, err2)
		}
		if !samePath(filepath.Dir(filepath.Dir(p2)), filepath.Join(link, "bucket")) {
			t.Fatalf("linked manifest path = %q, want under %q", p2, filepath.Join(link, "bucket"))
		}
	})

	t.Run("walk_error_before_match", func(t *testing.T) {
		root := t.TempDir()
		manifestsDir := filepath.Join(root, "buckets", "main", "bucket")
		writeFile(t, filepath.Join(manifestsDir, "a", "foo.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(manifestsDir, "b", "foo.json"), `{"version":"2.0"}`)
		s := &Scoop{Root: root}
		withWalkErrorAt(t, manifestsDir, filepath.Join(manifestsDir, "a"))
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "foo", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "foo", newQueryCache())
		if ok1 || ok2 || err1 == nil || err2 == nil || p1 != p2 {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v), want error before match", p1, ok1, err1, p2, ok2, err2)
		}
	})

	t.Run("walk_error_after_match", func(t *testing.T) {
		root := t.TempDir()
		manifestsDir := filepath.Join(root, "buckets", "main", "bucket")
		writeFile(t, filepath.Join(manifestsDir, "a", "foo.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(manifestsDir, "z", "other.json"), `{"version":"2.0"}`)
		s := &Scoop{Root: root}
		withWalkErrorAt(t, manifestsDir, filepath.Join(manifestsDir, "z"))
		p1, ok1, err1 := s.findManifestFileCheckedCached("main", "foo", nil)
		p2, ok2, err2 := s.findManifestFileCheckedCached("main", "foo", newQueryCache())
		if !ok1 || !ok2 || err1 != nil || err2 != nil || p1 != p2 {
			t.Fatalf("uncached=(%q,%v,%v) cached=(%q,%v,%v), want match before error", p1, ok1, err1, p2, ok2, err2)
		}
	})

	t.Run("status_and_info_long_s", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "nested", "test-\u017f.json"), `{"version":"2.0"}`)
		writeFile(t, filepath.Join(root, "buckets", "main", "deprecated", "test-\u017f.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(root, "apps", "test-s", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(root, "apps", "test-s", "1.0", "scoop-install.json"), `{"bucket":"main"}`)
		s := &Scoop{Root: root}
		statuses, err := s.ListStatuses(StatusOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(statuses) != 1 || !statuses[0].Outdated || statuses[0].Removed || statuses[0].LatestVersion != "2.0" || !statuses[0].Deprecated {
			t.Fatalf("statuses = %+v", statuses)
		}
		info := s.Info("test-s")
		if info.ManifestStatus != "ok" || info.ManifestVersion != "2.0" || !info.Deprecated {
			t.Fatalf("info = %+v", info)
		}
	})
}

func TestListAppsCachedDeprecatedTraversalOnceAndSeesChanges(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	mainDeprecated := filepath.Join(root, "buckets", "main", "deprecated")
	writeFile(t, filepath.Join(mainDeprecated, "old.json"), `{"version":"1.0"}`)
	const appCount = 20
	for i := 0; i < appCount; i++ {
		name := fmt.Sprintf("app%02d", i)
		writeFile(t, filepath.Join(root, "apps", name, "current", "scoop-manifest.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(root, "apps", name, "1.0", "scoop-install.json"), `{"bucket":"main"}`)
	}

	origWalk := localWalkDir
	t.Cleanup(func() { localWalkDir = origWalk })
	var walks atomic.Int64
	localWalkDir = func(dir string, fn fs.WalkDirFunc) error {
		if samePath(dir, mainDeprecated) {
			walks.Add(1)
		}
		return origWalk(dir, fn)
	}

	s := &Scoop{Root: root}
	apps, err := s.ListApps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != appCount {
		t.Fatalf("apps = %d, want %d", len(apps), appCount)
	}
	if got := walks.Load(); got != 1 {
		t.Fatalf("deprecated walks per query = %d, want 1", got)
	}
	for _, a := range apps {
		if a.Deprecated {
			t.Errorf("app %s unexpectedly deprecated", a.Name)
		}
	}

	writeFile(t, filepath.Join(mainDeprecated, "app00.json"), `{"version":"1.0"}`)
	apps, err = s.ListApps()
	if err != nil {
		t.Fatal(err)
	}
	if got := walks.Load(); got != 2 {
		t.Fatalf("deprecated walks after second query = %d, want 2 (one per query)", got)
	}
	byName := map[string]InstalledApp{}
	for _, a := range apps {
		byName[a.Name] = a
	}
	if !byName["app00"].Deprecated {
		t.Errorf("second query did not see new deprecated manifest: %+v", byName["app00"])
	}
}

func TestListAppsCachedMissingDeprecatedDirectory(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	depDir := filepath.Join(root, "buckets", "main", "deprecated")
	const appCount = 10
	for i := 0; i < appCount; i++ {
		name := fmt.Sprintf("app%02d", i)
		writeFile(t, filepath.Join(root, "apps", name, "current", "scoop-manifest.json"), `{"version":"1.0"}`)
		writeFile(t, filepath.Join(root, "apps", name, "1.0", "scoop-install.json"), `{"bucket":"main"}`)
	}
	origStat := localStat
	t.Cleanup(func() { localStat = origStat })
	var stats atomic.Int64
	localStat = func(path string) (os.FileInfo, error) {
		if samePath(path, depDir) {
			stats.Add(1)
		}
		return origStat(path)
	}
	s := &Scoop{Root: root}
	if _, err := s.ListApps(); err != nil {
		t.Fatal(err)
	}
	if got := stats.Load(); got != 1 {
		t.Fatalf("deprecated dir stats = %d, want 1 cached missing result", got)
	}
	if _, err := s.ListApps(); err != nil {
		t.Fatal(err)
	}
	if got := stats.Load(); got != 2 {
		t.Fatalf("deprecated dir stats after second query = %d, want 2 (new query cache)", got)
	}
}

func TestStatusURLCachedDeprecatedUsesOnlyMain(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	mainDeprecated := filepath.Join(root, "buckets", "main", "deprecated")
	extraDeprecated := filepath.Join(root, "buckets", "extras", "deprecated")
	writeFile(t, filepath.Join(mainDeprecated, "urlapp.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(extraDeprecated, "urlapp.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "urlapp", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "urlapp", "1.0", "scoop-install.json"), `{"url":"http://127.0.0.1:1/urlapp.json"}`)

	origWalk := localWalkDir
	t.Cleanup(func() { localWalkDir = origWalk })
	var mainWalks, extraWalks atomic.Int64
	localWalkDir = func(dir string, fn fs.WalkDirFunc) error {
		if samePath(dir, mainDeprecated) {
			mainWalks.Add(1)
		}
		if samePath(dir, extraDeprecated) {
			extraWalks.Add(1)
		}
		return origWalk(dir, fn)
	}
	s := &Scoop{Root: root}
	apps, err := s.ListApps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || !apps[0].Deprecated || apps[0].Bucket != "" {
		t.Fatalf("apps = %+v", apps)
	}
	if mainWalks.Load() != 1 || extraWalks.Load() != 0 {
		t.Errorf("deprecated walks main=%d extras=%d, want main=1 extras=0", mainWalks.Load(), extraWalks.Load())
	}
}

func TestQueryCacheSlowBucketDoesNotBlockOther(t *testing.T) {
	root := t.TempDir()
	slowDir := filepath.Join(root, "buckets", "slow")
	fastDir := filepath.Join(root, "buckets", "fast")
	writeFile(t, filepath.Join(slowDir, "deprecated", "a.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(fastDir, "deprecated", "b.json"), `{"version":"1.0"}`)
	cache := newQueryCache()

	origWalk := localWalkDir
	t.Cleanup(func() { localWalkDir = origWalk })
	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	var once sync.Once
	localWalkDir = func(dir string, fn fs.WalkDirFunc) error {
		if samePath(dir, filepath.Join(slowDir, "deprecated")) {
			once.Do(func() { close(slowStarted) })
			<-releaseSlow
		}
		return origWalk(dir, fn)
	}

	slowDone := make(chan bool, 1)
	go func() { slowDone <- cache.deprecatedHas(slowDir, "a.json") }()
	select {
	case <-slowStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("slow bucket traversal did not start")
	}

	fastDone := make(chan bool, 1)
	go func() { fastDone <- cache.deprecatedHas(fastDir, "b.json") }()
	select {
	case got := <-fastDone:
		if !got {
			t.Error("fast bucket lookup = false, want true")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fast bucket blocked by slow bucket traversal")
	}

	close(releaseSlow)
	if got := <-slowDone; !got {
		t.Error("slow bucket lookup = false, want true")
	}
}

func TestQueryCacheSameKeyBuildsOnce(t *testing.T) {
	root := t.TempDir()
	bucketDir := filepath.Join(root, "buckets", "main")
	depDir := filepath.Join(bucketDir, "deprecated")
	writeFile(t, filepath.Join(depDir, "a.json"), `{"version":"1.0"}`)
	cache := newQueryCache()

	origWalk := localWalkDir
	t.Cleanup(func() { localWalkDir = origWalk })
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var walks atomic.Int64
	localWalkDir = func(dir string, fn fs.WalkDirFunc) error {
		if samePath(dir, depDir) {
			walks.Add(1)
			startedOnce.Do(func() { close(started) })
			<-release
		}
		return origWalk(dir, fn)
	}

	const n = 8
	gate := make(chan struct{})
	ready := make(chan struct{}, n)
	results := make(chan bool, n)
	for i := 0; i < n; i++ {
		go func() {
			ready <- struct{}{}
			<-gate
			results <- cache.deprecatedHas(bucketDir, "a.json")
		}()
	}
	for i := 0; i < n; i++ {
		<-ready
	}
	close(gate)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first traversal did not start")
	}

	if got := walks.Load(); got != 1 {
		t.Fatalf("concurrent same-key builds = %d, want 1", got)
	}
	close(release)
	for i := 0; i < n; i++ {
		if !<-results {
			t.Error("lookup returned false")
		}
	}
	if got := walks.Load(); got != 1 {
		t.Fatalf("total builds = %d, want 1", got)
	}
}

func TestQueryCacheSharesResultAndError(t *testing.T) {
	var mu sync.Mutex
	entries := map[string]cacheEntry[int]{}
	wantErr := errors.New("boom")
	calls := 0
	compute := func() (int, error) {
		calls++
		return 42, wantErr
	}
	for i := 0; i < 2; i++ {
		v, err := cacheGetOrCompute(&mu, entries, "same", compute)
		if v != 42 || !errors.Is(err, wantErr) {
			t.Fatalf("call %d = (%d,%v), want (42,boom)", i, v, err)
		}
	}
	if calls != 1 {
		t.Fatalf("compute calls = %d, want 1", calls)
	}
	v, err := cacheGetOrCompute(&mu, entries, "other", func() (int, error) { return 7, nil })
	if v != 7 || err != nil {
		t.Fatalf("other key = (%d,%v), want (7,nil)", v, err)
	}
}

func withWalkErrorAt(t *testing.T, walkRoot, errorPath string) {
	t.Helper()
	origWalk := localWalkDir
	t.Cleanup(func() { localWalkDir = origWalk })
	localWalkDir = func(root string, fn fs.WalkDirFunc) error {
		if !samePath(root, walkRoot) {
			return origWalk(root, fn)
		}
		return origWalk(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && samePath(p, errorPath) {
				return fn(p, d, fs.ErrPermission)
			}
			return fn(p, d, err)
		})
	}
}

func buildBenchScoop(b *testing.B, nested bool) *Scoop {
	b.Helper()
	root := b.TempDir()
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	b.Setenv("SCOOP_GLOBAL", "")
	b.Setenv("ProgramData", b.TempDir())
	b.Setenv("SCOOP", "")
	b.Setenv("ROOT_PATH", "")
	b.Setenv("SCOOP_ROOT_PATH", "")
	for _, key := range []string{
		"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY",
		"https_proxy", "http_proxy", "all_proxy",
	} {
		b.Setenv(key, "")
	}
	bucketDir := filepath.Join(root, "buckets", "main", "bucket")
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("tool%04d", i)
		dir := bucketDir
		if nested && i < 80 {
			dir = filepath.Join(bucketDir, "nested")
		}
		writeFile(b, filepath.Join(dir, name+".json"), `{"version":"2.0","description":"basic utility"}`)
	}
	for i := 0; i < 300; i++ {
		writeFile(b, filepath.Join(root, "buckets", "main", "deprecated", fmt.Sprintf("old%03d.json", i)), `{"version":"1.0"}`)
	}
	for i := 0; i < 80; i++ {
		name := fmt.Sprintf("tool%04d", i)
		appDir := filepath.Join(root, "apps", name)
		writeFile(b, filepath.Join(appDir, "current", "scoop-manifest.json"), `{"version":"1.0"}`)
		writeFile(b, filepath.Join(appDir, "1.0", "scoop-install.json"), `{"bucket":"main"}`)
	}
	return &Scoop{Root: root}
}

func BenchmarkListApps(b *testing.B) {
	for _, tc := range []struct {
		name   string
		nested bool
	}{
		{"direct", false},
		{"nested", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			sc := buildBenchScoop(b, tc.nested)
			b.ReportAllocs()
			for b.Loop() {
				apps, err := sc.ListApps()
				if err != nil {
					b.Fatal(err)
				}
				if len(apps) != 80 {
					b.Fatalf("apps = %d, want 80", len(apps))
				}
			}
		})
	}
}

func BenchmarkListStatuses(b *testing.B) {
	for _, tc := range []struct {
		name   string
		nested bool
	}{
		{"direct", false},
		{"nested", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			sc := buildBenchScoop(b, tc.nested)
			b.ReportAllocs()
			for b.Loop() {
				statuses, err := sc.ListStatuses(StatusOptions{})
				if err != nil {
					b.Fatal(err)
				}
				if len(statuses) != 80 {
					b.Fatalf("statuses = %d, want 80", len(statuses))
				}
			}
		})
	}
}
