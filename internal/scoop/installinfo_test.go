package scoop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeInstallInfo(t *testing.T, root, app, version, file, content string) string {
	t.Helper()
	dir := filepath.Join(root, "apps", app, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(version, filepath.Join(root, "apps", app, "current")); err != nil {
		// Fall back to a plain directory when symlinks are unavailable.
		cur := filepath.Join(root, "apps", app, "current")
		if err := os.MkdirAll(cur, 0o755); err != nil {
			t.Fatal(err)
		}
		dir = cur
	}
	p := filepath.Join(dir, file)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadInstallInfoAndLegacyFallback(t *testing.T) {
	root := t.TempDir()
	writeInstallInfo(t, root, "nu", "1.0", "scoop-install.json", `{"bucket":"aascer","architecture":"64bit","hold":true}`)
	writeInstallInfo(t, root, "aria2", "1.37", "install.json", `{"bucket":"main","architecture":"64bit"}`)

	s := &Scoop{Root: root}
	info, err := s.ReadInstallInfo("nu")
	if err != nil {
		t.Fatal(err)
	}
	if info.Bucket != "aascer" || info.Architecture != "64bit" || !info.Hold || info.Source() != "aascer" {
		t.Errorf("unexpected info: %+v", info)
	}
	if info.Path == "" || filepath.Base(info.Path) != "scoop-install.json" {
		t.Errorf("unexpected path: %q", info.Path)
	}

	legacy, err := s.ReadInstallInfo("aria2")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Bucket != "main" || filepath.Base(legacy.Path) != "install.json" {
		t.Errorf("unexpected legacy info: %+v", legacy)
	}
}

func TestReadInstallInfoMissing(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "apps", "scoop", "current"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Scoop{Root: root}
	if _, err := s.ReadInstallInfo("scoop"); !errors.Is(err, ErrNoInstallInfo) {
		t.Errorf("expected ErrNoInstallInfo, got %v", err)
	}
	if _, err := s.ReadInstallInfo("nope"); err == nil || errors.Is(err, ErrNoInstallInfo) {
		t.Errorf("expected not-installed error, got %v", err)
	}
}

func TestSetInstallBucketPreservesFieldsAndRemovesURL(t *testing.T) {
	root := t.TempDir()
	writeInstallInfo(t, root, "foo", "1.0", "scoop-install.json",
		`{"bucket":"main","architecture":"64bit","url":"https://example.com/foo.json","hold":true,"custom":"keep"}`)

	s := &Scoop{Root: root}
	old, changed, err := s.SetInstallBucket("foo", "aascer")
	if err != nil {
		t.Fatal(err)
	}
	if !changed || old.Bucket != "main" {
		t.Errorf("changed=%v old=%+v", changed, old)
	}

	data, err := os.ReadFile(old.Path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["bucket"] != "aascer" {
		t.Errorf("bucket = %v", got["bucket"])
	}
	if _, ok := got["url"]; ok {
		t.Error("url should be removed when switching to a bucket")
	}
	if got["architecture"] != "64bit" || got["hold"] != true || got["custom"] != "keep" {
		t.Errorf("other fields not preserved: %v", got)
	}

	info, err := s.ReadInstallInfo("foo")
	if err != nil {
		t.Fatal(err)
	}
	if info.Bucket != "aascer" || info.URL != "" || info.Source() != "aascer" {
		t.Errorf("unexpected info after switch: %+v", info)
	}

	// Same bucket again is a no-op.
	if _, changed, err := s.SetInstallBucket("foo", "aascer"); err != nil || changed {
		t.Errorf("expected no-op, changed=%v err=%v", changed, err)
	}
}

func TestSetInstallBucketFromURLOnly(t *testing.T) {
	root := t.TempDir()
	writeInstallInfo(t, root, "bar", "1.0", "scoop-install.json",
		`{"architecture":"64bit","url":"https://example.com/bar.json"}`)
	s := &Scoop{Root: root}
	old, changed, err := s.SetInstallBucket("bar", "main")
	if err != nil {
		t.Fatal(err)
	}
	if !changed || old.Source() != "https://example.com/bar.json" {
		t.Errorf("changed=%v old source=%q", changed, old.Source())
	}
	info, err := s.ReadInstallInfo("bar")
	if err != nil {
		t.Fatal(err)
	}
	if info.Bucket != "main" || info.URL != "" {
		t.Errorf("unexpected info: %+v", info)
	}
}

func TestBucketsWithManifest(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, filepath.Join(root, "buckets", "aascer", "bucket", "nu.json"), "1.0", "")
	writeManifest(t, filepath.Join(root, "buckets", "main", "bucket", "nu.json"), "1.0", "")
	writeManifest(t, filepath.Join(root, "buckets", "extras", "bucket", "other.json"), "1.0", "")

	s := &Scoop{Root: root}
	got := s.BucketsWithManifest("nu")
	if len(got) != 2 || got[0] != "aascer" || got[1] != "main" {
		t.Errorf("got %v", got)
	}
	if got := s.BucketsWithManifest("other"); len(got) != 1 || got[0] != "extras" {
		t.Errorf("got %v", got)
	}
	if got := s.BucketsWithManifest("missing"); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}
