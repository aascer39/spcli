package manifest

import (
	"fmt"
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

func TestValidateWithSchemaKeepsNumericPrecision(t *testing.T) {
	schema := filepath.Join(t.TempDir(), "schema.json")
	if err := os.WriteFile(schema, []byte(`{"properties":{"counter":{"const":9007199254740993}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	check := func(counter string) []string {
		t.Helper()
		input := strings.TrimSuffix(validManifest, "}") + `,"counter":` + counter + "}"
		errs, _ := ValidateWithSchema([]byte(input), func() string { return schema })
		return errs
	}
	if errs := check("9007199254740993"); len(errs) != 0 {
		t.Errorf("exact counter was rejected: %v", errs)
	}
	if errs := check("9007199254740992"); len(errs) != 1 || !strings.Contains(errs[0], "counter") {
		t.Errorf("adjacent counter produced %v, want a schema error", errs)
	}
	if errs, _ := ValidateWithSchema([]byte(`{}`), func() string {
		t.Fatal("schema lookup for structurally invalid document")
		return ""
	}); len(errs) == 0 {
		t.Error("expected structural errors")
	}
}

func TestValidateWithSchemaReloadsUpdatedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.json")
	find := func() string { return path }
	for _, tc := range []struct {
		schema string
		want   string
	}{
		{`{`, "加载 schema 失败"},
		{"\xef\xbb\xbf" + `{"properties":{"version":{"const":"1.0.0"}}}`, ""},
		{`{"properties":{"version":{"const":"2.0.0"}}}`, "schema 校验失败"},
	} {
		if err := os.WriteFile(path, []byte(tc.schema), 0o644); err != nil {
			t.Fatal(err)
		}
		errs, _ := ValidateWithSchema([]byte(validManifest), find)
		if tc.want == "" && len(errs) != 0 || tc.want != "" &&
			(len(errs) != 1 || !strings.Contains(errs[0], tc.want)) {
			t.Errorf("schema %q returned %v; want %q", tc.schema, errs, tc.want)
		}
	}
}

func TestValidatorReusesSchemaWithinBatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.json")
	if err := os.WriteFile(path, []byte(`{"properties":{"version":{"const":"1.0.0"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lookups := 0
	validate := NewValidator(func() string {
		lookups++
		return path
	})
	if errs, _ := validate([]byte(validManifest)); len(errs) != 0 {
		t.Fatal(errs)
	}
	if err := os.WriteFile(path, []byte(`{"properties":{"version":{"const":"2.0.0"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if errs, _ := validate([]byte(validManifest)); len(errs) != 0 || lookups != 1 {
		t.Fatalf("second validation = %v, schema lookups = %d", errs, lookups)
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
	if err := os.WriteFile(filepath.Join(bucketDir, "demo-tools.JSON"), []byte(validManifest), 0o644); err != nil {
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
		"| [demo-tools](bucket/demo-tools.JSON) | 1.0.0 | Demo tool |",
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
	if strings.Index(text, "[demo]") > strings.Index(text, "[demo-tools]") {
		t.Errorf("unexpected app order: %s", text)
	}

	changed, err = SyncReadme(readme, bucketDir)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("second sync should be a no-op")
	}
}

func TestSyncReadmeLeavesFileUnchangedOnInvalidManifest(t *testing.T) {
	root := t.TempDir()
	readme := filepath.Join(root, "README.md")
	initial := ReadmeStart + "\noriginal table\n" + ReadmeEnd
	for path, data := range map[string]string{
		readme: initial, filepath.Join(root, "app.json"): "{", filepath.Join(root, "app-tools.json"): "{",
	} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := SyncReadme(readme, root); changed || err == nil || !strings.Contains(err.Error(), "app.json") {
		t.Fatalf("sync = %v, %v; want error for first app by name", changed, err)
	}
	if data, err := os.ReadFile(readme); err != nil || string(data) != initial {
		t.Fatalf("README after failed sync = %q, %v", data, err)
	}
}

func BenchmarkSyncReadme(b *testing.B) {
	root := b.TempDir()
	bucket := filepath.Join(root, "bucket")
	if err := os.Mkdir(bucket, 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range 400 {
		path := filepath.Join(bucket, fmt.Sprintf("tool-%03d.json", i))
		if err := os.WriteFile(path, []byte(validManifest), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	readme := filepath.Join(root, "README.md")
	if err := os.WriteFile(readme, []byte(ReadmeStart+"\n"+ReadmeEnd), 0o644); err != nil {
		b.Fatal(err)
	}
	if changed, err := SyncReadme(readme, bucket); err != nil || !changed {
		b.Fatalf("initial sync = %v, %v", changed, err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if changed, err := SyncReadme(readme, bucket); err != nil || changed {
			b.Fatalf("unchanged sync = %v, %v", changed, err)
		}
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
