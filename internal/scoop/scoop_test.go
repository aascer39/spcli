package scoop

import (
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf16"

	"github.com/aascer39/spcli/internal/manifest"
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

func writeUTF16File(t testing.TB, order binary.AppendByteOrder, path, text string) {
	t.Helper()
	data := order.AppendUint16(nil, 0xFEFF)
	for _, word := range utf16.Encode([]rune(text)) {
		data = order.AppendUint16(data, word)
	}
	writeFile(t, path, string(data))
}

func TestUTF16ManifestsAcrossLocalQueries(t *testing.T) {
	isolateScoopEnv(t)
	for _, tc := range []struct {
		name  string
		order binary.AppendByteOrder
	}{{"LE", binary.LittleEndian}, {"BE", binary.BigEndian}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeUTF16File(t, tc.order, filepath.Join(root, "buckets", "main", "bucket", "app.json"),
				`{"version":"2","description":"portable 示例 🚀"}`)
			app := filepath.Join(root, "apps", "app")
			writeUTF16File(t, tc.order, filepath.Join(app, "current", "scoop-manifest.json"), `{"version":"1"}`)
			writeFile(t, filepath.Join(app, "1", "scoop-install.json"), `{"bucket":"main"}`)

			s := &Scoop{Root: root}
			if got := s.Search("示例 🚀", "main"); len(got) != 1 || got[0].Version != "2" {
				t.Errorf("Search = %+v, want version 2 by description", got)
			}
			if got := s.Info("app"); !got.Installed || got.InstalledVersion != "1" ||
				got.ManifestStatus != "ok" || got.Description != "portable 示例 🚀" {
				t.Errorf("Info = %+v, want installed version and decoded description", got)
			}
			got, err := s.ListStatuses(StatusOptions{Offline: true})
			if err != nil || len(got) != 1 || !got[0].Outdated || got[0].LatestVersion != "2" {
				t.Errorf("ListStatuses = %+v, %v, want update to version 2", got, err)
			}
		})
	}
}

func TestSearchManifestLayouts(t *testing.T) {
	root := t.TempDir()
	buckets := filepath.Join(root, "buckets")
	paths := []string{
		filepath.Join(buckets, "legacy", "nested", "layout-app.json"),
		filepath.Join(buckets, "modern", "bucket", "nested", "layout-app.JSON"),
	}
	for _, path := range paths {
		writeManifest(t, path, "1", "")
	}
	for _, path := range []string{
		filepath.Join(buckets, "legacy", "Deprecated", "layout-app.json"),
		filepath.Join(buckets, "legacy", ".git", "layout-app.json"),
		filepath.Join(buckets, "modern", "layout-app.json"),
	} {
		writeManifest(t, path, "2", "")
	}
	s := &Scoop{Root: root}
	got := s.Search("layout-app", "")
	if len(got) != len(paths) {
		t.Fatalf("search results = %+v, want two active manifests", got)
	}
	for i, path := range paths {
		if got[i].Path != path || got[i].Version != "1" {
			t.Errorf("result %d = %+v, want version 1 at %s", i, got[i], path)
		}
	}
	if got := s.Search("layout-app", ".."); len(got) != 0 {
		t.Errorf("bucket filter outside the bucket directory returned %+v", got)
	}
}

func TestSearchNameReadsOnlyCandidatesInAppNameOrder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main", "bucket")
	for _, name := range []string{"app", "app-tools", "other"} {
		writeManifest(t, filepath.Join(dir, name+".json"), "1", "ordered result")
	}
	var reads atomic.Int64
	read := localReadFile
	t.Cleanup(func() { localReadFile = read })
	localReadFile = func(path string) ([]byte, error) {
		reads.Add(1)
		return read(path)
	}
	s := &Scoop{Root: root}
	got := s.Search("ap", "")
	if len(got) != 2 || got[0].Name != "app" || got[1].Name != "app-tools" || reads.Load() != 2 {
		t.Fatalf("search returned %+v after reading %d files", got, reads.Load())
	}
	got = s.Search("ordered result", "")
	if len(got) != 3 || got[0].Name != "app" || got[1].Name != "app-tools" || got[2].Name != "other" {
		t.Fatalf("description search returned %+v, want app, app-tools, other", got)
	}
}

func TestSearchManifestCommands(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main", "bucket")
	writeFile(t, filepath.Join(dir, "client.json"),
		"\xef\xbb\xbf"+`{"version":"1","bin":["tools\\runner.exe",["actual.exe","term\u0069nal","ignore-argument"]],"shortcuts":[["gui.exe","Start Client","ignore-shortcut-arg","ignore-icon.ico"]]}`)
	writeFile(t, filepath.Join(dir, "utility.json"), `{"version":"2","bin":"tools/single-tool.exe"}`)
	writeFile(t, filepath.Join(dir, "mixed.json"),
		`{"version":"3","bin":[null,{"unexpected":"ignore-object"},[42,"fallback-alias"],["solo.exe"]],"shortcuts":[null,[false,"Fallback Shortcut",{"extra":"ignore-object"}]]}`)
	writeFile(t, filepath.Join(dir, "broken.json"), `{"bin":"terminal.exe"`)
	s := &Scoop{Root: root}
	for query, want := range map[string]string{
		"runner": "client", "terminal": "client", "start client": "client", "single-tool": "utility",
		"fallback-alias": "mixed", "solo": "mixed", "fallback shortcut": "mixed",
	} {
		if got := s.Search(query, "main"); len(got) != 1 || got[0].Name != want {
			t.Errorf("search %q = %+v, want %s", query, got, want)
		}
	}
	for _, query := range []string{"ignore-argument", "ignore-shortcut-arg", "ignore-icon", "ignore-object", "tools"} {
		if got := s.Search(query, "main"); len(got) != 0 {
			t.Errorf("search %q = %+v, want no results", query, got)
		}
	}
}

func TestSearchUsesConfiguredArchitectureCommands(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "buckets", "main", "bucket", "client.json"), `{
		"version":"3",
		"bin":"generic-console.exe",
		"shortcuts":[["gui.exe","Open Client"]],
		"architecture":{
			"arm64":{"shortcuts":[["old.exe","Old Shortcut"]]},
			"ARM64":{"bin":[["arm/tool.exe","arm-console"]]},
			"64bit":{"bin":"x64-console.exe","shortcuts":[ ]},
			"32bit":{"bin":"x86-console.exe"}
		}
	}`)
	s := &Scoop{Root: root}
	for arch, binary := range map[string]string{"aarch64": "arm-console", "amd64": "x64-console", "x86": "x86-console"} {
		t.Run(arch, func(t *testing.T) {
			writeFile(t, filepath.Join(root, "config.json"), `{"default_architecture":"`+arch+`"}`)
			for _, query := range []string{"arm-console", "x64-console", "x86-console", "open client", "generic-console", "old shortcut"} {
				got := s.Search(query, "main")
				if query == binary || query == "open client" {
					if len(got) != 1 || got[0].Name != "client" || got[0].Version != "3" {
						t.Errorf("search %q = %+v, want client version 3", query, got)
					}
				} else if len(got) != 0 {
					t.Errorf("search %q = %+v, want no results", query, got)
				}
			}
		})
	}
}

func BenchmarkSearchCommandMatch(b *testing.B) {
	data := []byte(`{"version":"1","description":"CLI tools","bin":[["bin/tool.exe","lookup-alias"]],"installer":{"script":"` +
		strings.Repeat("x", 16384) + `"}}`)
	b.ReportAllocs()
	for b.Loop() {
		meta, matched := manifest.MatchSearchMeta(data, "lookup-alias", func() string { return "64bit" })
		if !matched || meta.Version != "1" {
			b.Fatal("expected command match for version 1")
		}
	}
}

func BenchmarkSearchArchitectureCommandMatch(b *testing.B) {
	variant := `{"bin":[["bin/tool.exe","platform-alias"]],"installer":{"script":"` + strings.Repeat("x", 4096) + `"}}`
	data := []byte(`{"version":"1","architecture":{"32bit":` + variant + `,"64bit":` + variant + `,"arm64":` + variant + `}}`)
	b.ReportAllocs()
	for b.Loop() {
		meta, matched := manifest.MatchSearchMeta(data, "platform-alias", func() string { return "arm64" })
		if !matched || meta.Version != "1" {
			b.Fatal("expected architecture command match for version 1")
		}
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
	orig := localReadDir
	t.Cleanup(func() { localReadDir = orig })
	localReadDir = func(dir string) ([]fs.DirEntry, error) {
		if filepath.Base(dir) == "bucket" {
			return nil, os.ErrPermission
		}
		return orig(dir)
	}
	_, err := (&Scoop{Root: root}).ListBuckets()
	if err == nil || !strings.Contains(err.Error(), "alpha") {
		t.Fatalf("first error %v", err)
	}
}
