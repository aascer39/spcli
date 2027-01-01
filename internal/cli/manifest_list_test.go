package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/repo"
	"github.com/aascer39/spcli/internal/scoop"
)

const manifestValidateFixture = `{"version":"1","description":"demo","homepage":"https://example.invalid","license":"MIT","url":"https://example.invalid/tool.exe","hash":"abc"}`

func BenchmarkManifestValidateMissingSchema(b *testing.B) {
	b.Setenv("SCOOP_HOME", b.TempDir())
	installFakeTools(b)
	benchmarkManifestValidate(b, 12, manifestValidateFixture)
}

func BenchmarkManifestValidateLocalSchema(b *testing.B) {
	home := b.TempDir()
	b.Setenv("SCOOP_HOME", home)
	writeCLIFile(b, filepath.Join(home, "schema.json"),
		`{"type":"object","properties":{"payload":{"type":"array","items":{"type":"string"}}}}`)
	fixture := strings.TrimSuffix(manifestValidateFixture, "}") +
		`,"payload":[` + strings.Repeat(`"demo value",`, 200) + `"last"]}`
	benchmarkManifestValidate(b, 200, fixture)
}

func benchmarkManifestValidate(b *testing.B, count int, fixture string) {
	b.Helper()
	root := b.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range count {
		writeCLIFile(b, filepath.Join(root, "bucket", fmt.Sprintf("app-%03d.json", i)), fixture)
	}
	sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		b.Fatal(err)
	}
	previous, stdout := st, os.Stdout
	b.Cleanup(func() {
		st, os.Stdout = previous, stdout
		_ = sink.Close()
	})
	st, os.Stdout = appState{repo: &repo.Repo{Dir: root}, sc: &scoop.Scoop{Root: root, Runner: execx.New()}}, sink
	cmd := newManifestValidateCmd()
	b.ReportAllocs()
	for b.Loop() {
		if err := cmd.RunE(cmd, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestManifestListKeepsOrderAndReportsFieldPresence(t *testing.T) {
	root := t.TempDir()
	cfgPath := setupManifestRepoCLI(t, root)
	bucket := filepath.Join(root, "bucket")
	writeCLIFile(t, filepath.Join(bucket, "app-tools.json"), `{"version":"2"}`)
	writeCLIFile(t, filepath.Join(bucket, "app.JSON"), `{"version":"1","checkver":null,"autoupdate":{"url":"x"}}`)
	writeCLIFile(t, filepath.Join(bucket, "corrupt.json"), `{"checkver":{`)
	writeCLIFile(t, filepath.Join(bucket, "nested", "ignored.json"), `{"version":"3"}`)
	stdout, stderr, code := runCLI(t, "--config", cfgPath, "manifest", "list", "--json")
	var rows []struct {
		Name, Version        string
		Checkver, Autoupdate bool
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil || code != 0 || stderr != "" ||
		len(rows) != 2 || rows[0].Name != "app" || rows[0].Version != "1" || !rows[0].Checkver || !rows[0].Autoupdate ||
		rows[1].Name != "app-tools" || rows[1].Checkver || rows[1].Autoupdate {
		t.Fatalf("manifest list = %q, stderr=%q, code=%d, err=%v", stdout, stderr, code, err)
	}
}

func setupManifestRepoCLI(t *testing.T, root string) string {
	t.Helper()
	cfgPath := setupCLIEnv(t, root)
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	writeCLIFile(t, cfgPath, string(cfg)+"\n[bucket]\nlocal_path = "+strconv.Quote(root)+"\n")
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func TestManifestValidateLooksUpSchemaOnceAndKeepsOrder(t *testing.T) {
	root := t.TempDir()
	cfg := setupManifestRepoCLI(t, root)
	t.Setenv("SCOOP_HOME", t.TempDir())
	log := installFakeTools(t)
	for _, name := range []string{"a", "b", "c"} {
		writeCLIFile(t, filepath.Join(root, "bucket", name+".json"), manifestValidateFixture)
	}
	writeCLIFile(t, filepath.Join(root, "bucket", "z.JSON"), "{")
	stdout, stderr, code := runCLI(t, "--config", cfg, "manifest", "validate")
	a, b, z := strings.Index(stdout, "✓ a"), strings.Index(stdout, "✓ b"), strings.Index(stdout, "✗ z")
	if code != 4 || a < 0 || b <= a || z <= b || !strings.Contains(stderr, "1 个清单校验失败") {
		t.Fatalf("validate = %q, stderr=%q, code=%d", stdout, stderr, code)
	}
	lookups := 0
	for _, call := range readFakeArgvCalls(t, log) {
		if call.Tool == "scoop" && strings.Join(call.Args, " ") == "prefix scoop" {
			lookups++
		}
	}
	if lookups != 1 {
		t.Errorf("schema lookups = %d, want one for the batch", lookups)
	}
}

func TestManifestValidatePreservesExplicitOrderWithLocalSchema(t *testing.T) {
	root := t.TempDir()
	cfg := setupManifestRepoCLI(t, root)
	home := t.TempDir()
	t.Setenv("SCOOP_HOME", home)
	log := installFakeTools(t)
	writeCLIFile(t, filepath.Join(home, "schema.json"), `{"properties":{"version":{"const":"1"}}}`)
	bucket := filepath.Join(root, "bucket")
	writeCLIFile(t, filepath.Join(bucket, "good.json"), manifestValidateFixture)
	writeCLIFile(t, filepath.Join(bucket, "wrong.json"),
		strings.Replace(manifestValidateFixture, `"version":"1"`, `"version":"2"`, 1))
	writeCLIFile(t, filepath.Join(bucket, "broken.json"), "{")

	out, stderr, code := runCLI(t, "--config", cfg, "manifest", "validate", "wrong", "missing", "good", "broken")
	pos := -1
	for _, want := range []string{"✗ wrong", "schema 校验失败", "✗ missing: 读取失败", "✓ good", "✗ broken", "JSON 解析失败"} {
		i := strings.Index(out, want)
		if i <= pos {
			t.Fatalf("expected %q after position %d in %q", want, pos, out)
		}
		pos = i
	}
	if code != 4 || !strings.Contains(stderr, "3 个清单校验失败") {
		t.Fatalf("validate returned code=%d, stderr=%q", code, stderr)
	}
	for _, call := range readFakeArgvCalls(t, log) {
		if call.Tool == "scoop" && strings.Join(call.Args, " ") == "prefix scoop" {
			t.Fatal("expected local schema to avoid prefix lookup")
		}
	}
}

func TestManifestValidateAcceptsListedFilenameAndAppName(t *testing.T) {
	root := t.TempDir()
	cfg := setupManifestRepoCLI(t, root)
	home := t.TempDir()
	t.Setenv("SCOOP_HOME", home)
	writeCLIFile(t, filepath.Join(home, "schema.json"), `{"type":"object"}`)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(root, "bucket", "Tool.JSON"), manifestValidateFixture)

	out, stderr, code := runCLI(t, "--config", cfg, "manifest", "validate", "Tool.JSON", "Tool")
	if code != 0 || stderr != "" || strings.Count(out, "✓ Tool\n") != 2 {
		t.Fatalf("validate = %q, stderr=%q, code=%d; want both names to resolve", out, stderr, code)
	}
}

func BenchmarkManifestList(b *testing.B) {
	root := b.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		b.Fatal(err)
	}
	data := `{"version":"2","description":"demo","checkver":"github","autoupdate":{"url":"https://example.invalid/` +
		strings.Repeat("x", 2048) + `"}}`
	for i := range 400 {
		writeCLIFile(b, filepath.Join(root, "bucket", fmt.Sprintf("app-%04d.json", i)), data)
	}
	sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		b.Fatal(err)
	}
	previous, stdout := st, os.Stdout
	b.Cleanup(func() {
		st, os.Stdout = previous, stdout
		_ = sink.Close()
	})
	st, os.Stdout = appState{repo: &repo.Repo{Dir: root}, jsonOut: true}, sink
	cmd := newManifestListCmd()
	b.ReportAllocs()
	for b.Loop() {
		if err := cmd.RunE(cmd, nil); err != nil {
			b.Fatal(err)
		}
	}
}
