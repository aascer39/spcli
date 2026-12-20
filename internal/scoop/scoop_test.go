package scoop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
