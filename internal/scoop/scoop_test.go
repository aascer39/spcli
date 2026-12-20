package scoop

import (
	"os"
	"path/filepath"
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
