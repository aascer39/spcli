package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validManifest = `{
    "version": "1.0.0",
    "description": "Demo tool",
    "homepage": "https://example.com",
    "license": "MIT",
    "architecture": {
        "64bit": {
            "url": "https://example.com/demo.zip",
            "hash": "3c88645d69b5a75b7258beceed361df33923ac0deab50e7e51837f2b0f0022f9"
        }
    },
    "bin": "demo.exe",
    "checkver": "github",
    "autoupdate": {
        "architecture": {
            "64bit": {
                "url": "https://example.com/$version/demo.zip"
            }
        }
    }
}`

func TestValidateOK(t *testing.T) {
	errs, warns := Validate([]byte(validManifest))
	if len(errs) != 0 || len(warns) != 0 {
		t.Fatalf("unexpected errors=%v warns=%v", errs, warns)
	}
}

func TestValidateErrors(t *testing.T) {
	cases := map[string]string{
		"bad json":       `{`,
		"missing fields": `{"version": "1.0.0"}`,
		"missing hash": `{"version":"1","description":"d","homepage":"h","license":"MIT",
			"architecture":{"64bit":{"url":"https://example.com/a.zip"}}}`,
		"missing url": `{"version":"1","description":"d","homepage":"h","license":"MIT",
			"architecture":{"64bit":{"hash":"abc"}}}`,
	}
	for name, input := range cases {
		errs, _ := Validate([]byte(input))
		if len(errs) == 0 {
			t.Errorf("%s: expected errors", name)
		}
	}
}

func TestValidateWarnings(t *testing.T) {
	input := `{"version":"1","description":"d","homepage":"h","license":"MIT",
		"url":"https://example.com/a.zip","hash":"abc"}`
	errs, warns := Validate([]byte(input))
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(warns) != 2 {
		t.Fatalf("expected 2 warnings (checkver/autoupdate), got %v", warns)
	}
}

func TestValidateLicenseObject(t *testing.T) {
	input := `{"version":"1","description":"d","homepage":"h",
		"license":{"identifier":"MIT"},"url":"https://example.com/a.zip","hash":"abc"}`
	errs, _ := Validate([]byte(input))
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
}

func TestReadMeta(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "demo.json")
	if err := os.WriteFile(p, []byte(validManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMeta(p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.0.0" || m.Description != "Demo tool" || !m.HasCheckver || !m.HasAutoupdate {
		t.Errorf("unexpected meta: %+v", m)
	}
}

func TestSyncReadme(t *testing.T) {
	dir := t.TempDir()
	bucketDir := filepath.Join(dir, "bucket")
	if err := os.MkdirAll(bucketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucketDir, "demo.json"), []byte(validManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucketDir, "template.json.template"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	readme := filepath.Join(dir, "README.md")
	initial := "# Bucket\n\n<!-- apps:start -->\nold\n<!-- apps:end -->\n\nfooter\n"
	if err := os.WriteFile(readme, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := SyncReadme(readme, bucketDir)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected README to change")
	}
	data, _ := os.ReadFile(readme)
	text := string(data)
	for _, want := range []string{
		"| [demo](bucket/demo.json) | 1.0.0 | Demo tool |",
		"# Bucket",
		"footer",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("README missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "template") {
		t.Errorf("template file should not be listed:\n%s", text)
	}

	changed, err = SyncReadme(readme, bucketDir)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("second sync should be a no-op")
	}
}

func TestSyncReadmeMissingMarkers(t *testing.T) {
	dir := t.TempDir()
	bucketDir := filepath.Join(dir, "bucket")
	_ = os.MkdirAll(bucketDir, 0o755)
	readme := filepath.Join(dir, "README.md")
	_ = os.WriteFile(readme, []byte("# no markers\n"), 0o644)
	if _, err := SyncReadme(readme, bucketDir); err == nil {
		t.Error("expected error for missing markers")
	}
}
