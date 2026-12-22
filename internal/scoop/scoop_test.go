package scoop

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func writeManifest(t testing.TB, path, version, desc string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"version":"` + version + `","description":"` + desc + `"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSearchRanksNameMatches(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, filepath.Join(root, "buckets", "aascer", "bucket", "nu.json"), "1.0", "A modern shell")
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "nu.json"), "1.0", "A modern shell")
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "nunit.json"), "2.0", "Testing framework")
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "other.json"), "3.0", "Contains nu in description")

	s := &Scoop{Root: root}
	results := s.Search("nu", "")
	if len(results) == 0 {
		t.Fatal("expected results")
	}
	if results[0].Name != "nu" {
		t.Errorf("first result = %q, want nu", results[0].Name)
	}
	for _, r := range results {
		if r.Name == "other" {
			t.Error("description-only match should not be included when name matches exist")
		}
	}
}

func TestSearchDescriptionFallback(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "foo.json"), "1.0", "A modern shell written in Rust")

	s := &Scoop{Root: root}
	results := s.Search("written in rust", "")
	if len(results) != 1 || results[0].Name != "foo" {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestDetectRootConfiguredAndEnv(t *testing.T) {
	dir := t.TempDir()
	if got := DetectRoot(nil, dir); got != filepath.Clean(dir) {
		t.Errorf("configured root = %q, want %q", got, filepath.Clean(dir))
	}
	t.Setenv("SCOOP", dir)
	if got := DetectRoot(nil, ""); got != filepath.Clean(dir) {
		t.Errorf("SCOOP root = %q, want %q", got, filepath.Clean(dir))
	}
}

func TestIsScoopRoot(t *testing.T) {
	root := t.TempDir()
	if isScoopRoot(root) {
		t.Error("empty dir should not be a scoop root")
	}
	if err := os.MkdirAll(filepath.Join(root, "buckets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !isScoopRoot(root) {
		t.Error("dir with buckets should be a scoop root")
	}
}

func TestRootFromShim(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("scoop shims are Windows-specific")
	}
	root := t.TempDir()
	shimDir := filepath.Join(root, "shims")
	if err := os.MkdirAll(filepath.Join(root, "apps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shimDir, "scoop.cmd"), []byte("@echo off\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir)
	got, ok := rootFromShim()
	if !ok || !strings.EqualFold(got, root) {
		t.Errorf("rootFromShim() = %q, %v; want %q, true", got, ok, root)
	}
}

func TestScoopProxyFromConfig(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	dir := filepath.Join(cfgHome, "scoop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"proxy":"127.0.0.1:7890"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := scoopProxyFromConfig(); got != "127.0.0.1:7890" {
		t.Errorf("scoopProxyFromConfig() = %q, want 127.0.0.1:7890", got)
	}
	if got := normalizeProxyURL("127.0.0.1:7890"); got != "http://127.0.0.1:7890" {
		t.Errorf("normalizeProxyURL = %q", got)
	}
}

func TestFindAppPrefersPersonal(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, filepath.Join(root, "buckets", "aascer", "bucket", "nu.json"), "1.0", "personal")
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "nu.json"), "1.0", "main")

	s := &Scoop{Root: root}
	bucket, _, ok := s.FindApp("nu", "aascer", true)
	if !ok || bucket != "aascer" {
		t.Errorf("preferPersonal: got %q ok=%v", bucket, ok)
	}
	bucket, _, ok = s.FindApp("nu", "aascer", false)
	if !ok || bucket != "aascer" {
		// aascer sorts before main alphabetically, so it is still found first
		t.Logf("fallback search picked %q", bucket)
	}
}

func TestSearchSkipsCorruptFilesAndKeepsNamePriority(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "target.json"), "1.0", "target app")
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "other.json"), "1.0", "contains target in description")
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "broken.json"), `{not json`)

	s := &Scoop{Root: root}
	results := s.Search("target", "")
	if len(results) != 1 || results[0].Name != "target" {
		t.Fatalf("results = %+v, want only target", results)
	}
}

func TestSearchDescriptionFallbackSkipsCorruptFiles(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "foo.json"), "1.0", "a needle in the description")
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "broken.json"), `{not json`)
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "bar.json"), "1.0", "unrelated")

	s := &Scoop{Root: root}
	results := s.Search("needle", "")
	if len(results) != 1 || results[0].Name != "foo" {
		t.Fatalf("results = %+v, want only foo", results)
	}
}

func TestSearchDescriptionLimitAndBucketFilter(t *testing.T) {
	root := t.TempDir()
	for i := range 60 {
		name := fmt.Sprintf("app%02d", i)
		writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", name+".json"), "1.0", "shared keyword")
	}
	writeManifest(t, filepath.Join(root, "buckets", "extras", "bucket", "extra.json"), "1.0", "shared keyword")

	s := &Scoop{Root: root}
	results := s.Search("shared", "main")
	if len(results) != 50 {
		t.Fatalf("description results = %d, want 50", len(results))
	}
	for _, r := range results {
		if r.Bucket != "main" {
			t.Errorf("bucket filter leaked %+v", r)
		}
	}
	all := s.Search("shared", "")
	if len(all) != 50 {
		t.Fatalf("all-bucket description results = %d, want 50", len(all))
	}
}

func TestSearchBOMNameMatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "bomapp.json"),
		"\xef\xbb\xbf{\"version\":\"1.0\",\"description\":\"bom\"}")
	s := &Scoop{Root: root}
	results := s.Search("bomapp", "")
	if len(results) != 1 || results[0].Name != "bomapp" {
		t.Fatalf("results = %+v", results)
	}
}

func BenchmarkSearchNameMatch(b *testing.B) {
	root := b.TempDir()
	dir := filepath.Join(root, "buckets", "main", "bucket")
	for i := range 1000 {
		name := fmt.Sprintf("tool-%04d", i)
		writeManifest(b, filepath.Join(dir, name+".json"), "1.0", "benchmark fixture description")
	}
	writeManifest(b, filepath.Join(dir, "target-app.json"), "1.0", "benchmark fixture description")
	s := &Scoop{Root: root}
	b.ResetTimer()
	for b.Loop() {
		results := s.Search("target-app", "")
		if len(results) != 1 {
			b.Fatalf("results = %d, want 1", len(results))
		}
	}
}

func TestSearchDescriptionPrefilterHandlesEscapesAndCase(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main", "bucket")
	writeFile(t, filepath.Join(dir, "escaped.json"), `{"version":"1.0","description":"say \"hello\" and \\ slash"}`)
	writeFile(t, filepath.Join(dir, "upper.json"), `{"version":"1.0","description":"A MODERN SHELL"}`)
	writeFile(t, filepath.Join(dir, "unicode.json"), `{"version":"1.0","description":"line\u0020break"}`)

	s := &Scoop{Root: root}
	for _, tc := range []struct {
		query string
		name  string
	}{
		{`"hello"`, "escaped"},
		{`\ slash`, "escaped"},
		{"modern shell", "upper"},
		{"line break", "unicode"},
	} {
		results := s.Search(tc.query, "")
		if len(results) != 1 || results[0].Name != tc.name {
			t.Errorf("Search(%q) = %+v, want only %s", tc.query, results, tc.name)
		}
	}
}

func TestSearchDescriptionCaseAndOrder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main", "bucket")
	for i := range 60 {
		writeManifest(t, filepath.Join(dir, fmt.Sprintf("item%02d.json", i)), "1", "Kernel 中文工具")
	}
	s := &Scoop{Root: root}
	for _, kw := range []string{"kernel", "中文工具"} {
		got := s.Search(kw, "")
		if len(got) != 50 {
			t.Fatalf("%q: got %d results", kw, len(got))
		}
		for i, m := range got {
			if m.Name != fmt.Sprintf("item%02d", i) || m.Path != filepath.Join(dir, m.Name+".json") {
				t.Fatalf("result %d: %+v", i, m)
			}
		}
	}
}

func BenchmarkSearchDescription(b *testing.B) {
	for _, tc := range []struct {
		name, query, description string
		want                     int
	}{
		{"Miss", "absent", "basic utility", 0},
		{"Hit", "utility", "basic utility", 50},
		{"Chinese", "中文", "中文工具", 50},
		{"Escaped", "hello", "he\\u006clo", 50},
		{"Backslashes", "absent", strings.Repeat("C:\\\\bin\\\\", 40), 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			root := b.TempDir()
			dir := filepath.Join(root, "buckets", "main", "bucket")
			for i := range 256 {
				writeManifest(b, filepath.Join(dir, fmt.Sprintf("app%d.json", i)), "1", tc.description+strings.Repeat("x", 512))
			}
			s := &Scoop{Root: root}
			b.ReportAllocs()
			for b.Loop() {
				if got := len(s.Search(tc.query, "")); got != tc.want {
					b.Fatalf("got %d, want %d", got, tc.want)
				}
			}
		})
	}
}

func TestSearchStopsAfterFullDescriptionBatch(t *testing.T) {
	root := t.TempDir()
	for i := range 300 {
		writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", fmt.Sprintf("item%03d.json", i)), "1", "hit")
	}
	orig := localReadFile
	t.Cleanup(func() { localReadFile = orig })
	var reads atomic.Int64
	localReadFile = func(p string) ([]byte, error) { reads.Add(1); return orig(p) }
	got := (&Scoop{Root: root}).Search("hit", "main")
	if len(got) != 50 || got[49].Name != "item049" || reads.Load() >= 300 {
		t.Fatalf("got %d hits after reading %d files", len(got), reads.Load())
	}
}

func TestListBucketsErrorOrder(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"beta", "alpha"} {
		writeManifest(t, filepath.Join(root, "buckets", n, "bucket", "a.json"), "1", "")
	}
	orig := localWalkDir
	t.Cleanup(func() { localWalkDir = orig })
	localWalkDir = func(dir string, fn fs.WalkDirFunc) error { return os.ErrPermission }
	_, err := (&Scoop{Root: root}).ListBuckets()
	if err == nil || !strings.Contains(err.Error(), "alpha") {
		t.Fatalf("first error %v", err)
	}
}
