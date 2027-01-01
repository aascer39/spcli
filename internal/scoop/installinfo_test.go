package scoop

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestSourceMetadataUsesNoJunctionVersionAndAcceptsBOM(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)
	dir := filepath.Join(root, "apps", "tool")
	older := filepath.Join(dir, "2.0", "scoop-install.json")
	newer := filepath.Join(dir, "1.0", "install.json")
	stale := filepath.Join(dir, "current", "scoop-install.json")
	writeFile(t, older, `{"bucket":"older"}`)
	writeFile(t, newer, "\xef\xbb\xbf"+`{"bucket":"extras","custom":"keep"}`)
	writeFile(t, stale, `{"bucket":"stale"}`)
	when := time.Now().Add(-time.Hour)
	if err := os.Chtimes(older, when, when); err != nil {
		t.Fatal(err)
	}
	s := &Scoop{Root: root}
	info, err := s.ReadInstallInfo("tool")
	if err != nil || info.Path != newer || info.Bucket != "extras" {
		t.Fatalf("ReadInstallInfo = %+v, %v; want latest version metadata at %s", info, err, newer)
	}
	if _, changed, err := s.SetInstallBucket("tool", "main"); err != nil || !changed {
		t.Fatalf("SetInstallBucket = changed %v, %v", changed, err)
	}
	info, err = s.ReadInstallInfo("tool")
	if err != nil || info.Path != newer || info.Bucket != "main" || info.Fields["custom"] != "keep" {
		t.Fatalf("updated metadata = %+v, %v", info, err)
	}
	if data, err := os.ReadFile(stale); err != nil || string(data) != `{"bucket":"stale"}` {
		t.Fatalf("current metadata = %q, %v", data, err)
	}
}

func TestUTF16ConfigAndInstallInfo(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	writeUTF16File(t, binary.LittleEndian, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)
	app := filepath.Join(root, "apps", "tool")
	infoPath := filepath.Join(app, "1", "install.json")
	writeUTF16File(t, binary.BigEndian, infoPath,
		`{"bucket":"main","hold":true,"custom":"保留 🚀"}`)
	writeFile(t, filepath.Join(app, "current", "scoop-manifest.json"), `{"version":"stale"}`)
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "tool.json"), `{"version":"2"}`)
	s := &Scoop{Root: root}
	statuses, err := s.ListStatuses(StatusOptions{Offline: true})
	if err != nil || len(statuses) != 1 || statuses[0].InstalledVersion != "1" ||
		!statuses[0].Hold || !statuses[0].Outdated {
		t.Errorf("statuses = %+v, %v; want installed version 1 held with update", statuses, err)
	}
	info, err := s.ReadInstallInfo("tool")
	if err != nil || info.Path != infoPath || info.Bucket != "main" || !info.Hold {
		t.Fatalf("ReadInstallInfo = %+v, %v; want held app from main", info, err)
	}
	if _, changed, err := s.SetInstallBucket("tool", "extras"); err != nil || !changed {
		t.Fatalf("SetInstallBucket = changed %v, %v", changed, err)
	}
	raw, err := os.ReadFile(infoPath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil || fields["bucket"] != "extras" ||
		fields["custom"] != "保留 🚀" || fields["hold"] != true {
		t.Fatalf("rewritten metadata = %v, %v", fields, err)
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

func TestSetInstallBucketPreservesExactNumbers(t *testing.T) {
	root := t.TempDir()
	path := writeInstallInfo(t, root, "large", "1", "scoop-install.json",
		`{"bucket":"main","custom":{"counter":9007199254740993,"samples":[18446744073709551615,1.234567890123456789]}}`)
	s := &Scoop{Root: root}
	if _, changed, err := s.SetInstallBucket("large", "extras"); err != nil || !changed {
		t.Fatalf("SetInstallBucket = %v, %v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"9007199254740993", "18446744073709551615", "1.234567890123456789"} {
		if !strings.Contains(string(raw), value) {
			t.Errorf("metadata lost %s: %s", value, raw)
		}
	}
}

func TestSourceMetadataCaseInsensitiveFields(t *testing.T) {
	root := t.TempDir()
	path := writeInstallInfo(t, root, "mixed", "1", "install.json",
		`{"Bucket":"main","URL":"https://example.invalid/tool.json","Architecture":"arm64","Hold":true}`)
	s := &Scoop{Root: root}
	got, err := s.ReadInstallInfo("mixed")
	if err != nil || got.Bucket != "main" || got.URL == "" || got.Architecture != "arm64" || !got.Hold {
		t.Errorf("ReadInstallInfo = %+v, %v", got, err)
	}
	if _, changed, err := s.SetInstallBucket("mixed", "extras"); err != nil || !changed {
		t.Fatalf("SetInstallBucket = %v, %v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || string(fields["bucket"]) != `"extras"` ||
		string(fields["Architecture"]) != `"arm64"` || string(fields["Hold"]) != "true" {
		t.Errorf("rewritten metadata = %s", raw)
	}
}

func TestReadInstallInfoRejectsTrailingJSON(t *testing.T) {
	root := t.TempDir()
	writeInstallInfo(t, root, "trailing", "1", "install.json", `{"bucket":"main"} {}`)
	if _, err := (&Scoop{Root: root}).ReadInstallInfo("trailing"); err == nil {
		t.Fatal("expected an error for a second JSON value")
	}
}

func TestSourceSummaryMatchesFullReader(t *testing.T) {
	for _, data := range []string{
		`{"Bucket":"main","URL":"local.json","Hold":true,"architecture":"64bit","custom":{"counter":9007199254740993}}`,
		`{"bucket":"exact","Bucket":"alias","architecture":null,"url":42,"hold":"true"}`,
		`{"bucket":42,"hold":[]}`, `{"bucket":"main"} {}`, `null`, "",
	} {
		full, fullErr := parseInstallInfo("app", "install.json", []byte(data))
		summary, summaryErr := parseInstallInfoSummary("app", "install.json", []byte(data))
		if (fullErr == nil) != (summaryErr == nil) || summary.Fields != nil ||
			full.Bucket != summary.Bucket || full.URL != summary.URL ||
			full.Hold != summary.Hold || full.Architecture != summary.Architecture {
			t.Errorf("metadata %s: full = %+v, %v; summary = %+v, %v", data, full, fullErr, summary, summaryErr)
		}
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

func TestNestedManifestInLinkedBucket(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	writeManifest(t, filepath.Join(target, "bucket", "nested", "app.JSON"), "1.0", "")
	bucket := filepath.Join(root, "buckets", "custom")
	makeDirLink(t, bucket, target)
	s := &Scoop{Root: root}
	want := filepath.Join(bucket, "bucket", "nested", "app.JSON")
	if path, ok := s.ManifestPath("custom", "app"); !ok || path != want {
		t.Fatalf("ManifestPath = %q, %v, want %q", path, ok, want)
	}
	if got := s.BucketsWithManifest("app"); len(got) != 1 || got[0] != "custom" {
		t.Fatalf("BucketsWithManifest = %v, want [custom]", got)
	}
	lookup := s.BucketManifestLookup("custom")
	if lookup("missing") || !lookup("app") {
		t.Fatal("batch lookup did not reuse the bucket's nested manifest layout")
	}
}
