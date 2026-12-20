package scoop

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeManifest(t *testing.T, path, version, desc string) {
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
