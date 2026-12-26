package github

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseRepoRef(t *testing.T) {
	cases := []struct {
		in          string
		owner, repo string
		wantErr     bool
	}{
		{"aascer39/spcli", "aascer39", "spcli", false},
		{"https://github.com/aascer39/spcli", "aascer39", "spcli", false},
		{"https://github.com/aascer39/spcli.git", "aascer39", "spcli", false},
		{"https://github.com/aascer39/spcli/releases/latest", "aascer39", "spcli", false},
		{"git@github.com:aascer39/spcli.git", "aascer39", "spcli", false},
		{"github.com/aascer39/spcli", "aascer39", "spcli", false},
		{"", "", "", true},
		{"only-one", "", "", true},
		{"https://gitlab.com/a/b", "", "", true},
		{"bad owner/repo", "", "", true},
	}
	for _, tc := range cases {
		got, err := ParseRepoRef(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: unexpected error: %v", tc.in, err)
			continue
		}
		if got.Owner != tc.owner || got.Repo != tc.repo {
			t.Errorf("%q: got %+v, want %s/%s", tc.in, got, tc.owner, tc.repo)
		}
	}
}

func TestVersionFromTag(t *testing.T) {
	cases := []struct {
		tag, version, tmpl string
	}{
		{"v0.1.0", "0.1.0", "v$version"},
		{"1.2.3", "1.2.3", "$version"},
		{"release-1.2.3", "1.2.3", "release-$version"},
		{"v1.2.3-beta", "1.2.3", "v$version-beta"},
	}
	for _, tc := range cases {
		v, tmpl, err := versionFromTag(tc.tag)
		if err != nil {
			t.Fatalf("%s: %v", tc.tag, err)
		}
		if v != tc.version || tmpl != tc.tmpl {
			t.Errorf("%s: got version=%q tmpl=%q, want %q %q", tc.tag, v, tmpl, tc.version, tc.tmpl)
		}
	}
}

func TestSelectAssets(t *testing.T) {
	assets := []Asset{
		{Name: "demo-1.2.3-x86_64-pc-windows-msvc.zip", BrowserDownloadURL: "https://example.com/win64.zip"},
		{Name: "demo-1.2.3-aarch64-pc-windows-msvc.zip", BrowserDownloadURL: "https://example.com/winarm.zip"},
		{Name: "demo-1.2.3-i686-pc-windows-msvc.zip", BrowserDownloadURL: "https://example.com/win32.zip"},
		{Name: "demo-1.2.3-x86_64-unknown-linux-musl.tar.gz", BrowserDownloadURL: "https://example.com/linux.tar.gz"},
		{Name: "demo-1.2.3-x86_64-apple-darwin.tar.gz", BrowserDownloadURL: "https://example.com/mac.tar.gz"},
		{Name: "demo-1.2.3-checksums.txt", BrowserDownloadURL: "https://example.com/sums.txt"},
	}
	got, err := selectAssets(assets, "demo", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got["64bit"].Name != assets[0].Name {
		t.Errorf("64bit = %q", got["64bit"].Name)
	}
	if got["arm64"].Name != assets[1].Name {
		t.Errorf("arm64 = %q", got["arm64"].Name)
	}
	if got["32bit"].Name != assets[2].Name {
		t.Errorf("32bit = %q", got["32bit"].Name)
	}
}

func TestSelectAssetsWindowsOnlyGeneric(t *testing.T) {
	assets := []Asset{
		{Name: "demo.zip", BrowserDownloadURL: "https://example.com/demo.zip"},
		{Name: "demo-arm64.zip", BrowserDownloadURL: "https://example.com/demo-arm64.zip"},
	}
	got, err := selectAssets(assets, "demo", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got["64bit"].Name != "demo.zip" {
		t.Errorf("64bit = %q", got["64bit"].Name)
	}
	if got["arm64"].Name != "demo-arm64.zip" {
		t.Errorf("arm64 = %q", got["arm64"].Name)
	}
}

func TestSelectAssetsNoWindows(t *testing.T) {
	assets := []Asset{
		{Name: "demo-linux-amd64.tar.gz"},
		{Name: "demo-darwin-arm64.tar.gz"},
	}
	_, err := selectAssets(assets, "demo", "demo")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}

func TestSelectAssetsRejectsInstallers(t *testing.T) {
	assets := []Asset{
		{Name: "PowerToysSetup-0.102.3290.0-x64.exe"},
		{Name: "PowerToysUserSetup-0.102.3290.0-arm64.exe"},
		{Name: "symbols-x64.zip"},
	}
	_, err := selectAssets(assets, "PowerToys", "powertoys")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInspectZip(t *testing.T) {
	dir := t.TempDir()

	p1 := filepath.Join(dir, "folder.zip")
	if err := os.WriteFile(p1, makeZip(t, map[string]string{
		"demo-1.2.3/demo.exe":   "exe",
		"demo-1.2.3/README.md":  "readme",
		"demo-1.2.3/helper.exe": "helper",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	extractDir, bin, err := inspectArchive(p1, "demo", "demo", "demo-1.2.3-windows-amd64.zip")
	if err != nil {
		t.Fatal(err)
	}
	if extractDir != "demo-1.2.3" || bin != "demo.exe" {
		t.Errorf("got extractDir=%q bin=%q", extractDir, bin)
	}

	p2 := filepath.Join(dir, "root.zip")
	if err := os.WriteFile(p2, makeZip(t, map[string]string{
		"bin/demo.exe": "exe",
		"LICENSE":      "license",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	extractDir, bin, err = inspectArchive(p2, "demo", "demo", "demo-1.2.3-windows-amd64.zip")
	if err != nil {
		t.Fatal(err)
	}
	if extractDir != "" || bin != "bin/demo.exe" {
		t.Errorf("got extractDir=%q bin=%q", extractDir, bin)
	}

	p3 := filepath.Join(dir, "noexe.zip")
	if err := os.WriteFile(p3, makeZip(t, map[string]string{"README.md": "x"}), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := inspectArchive(p3, "demo", "demo", "demo.zip"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}

func TestInspectZipPrefersAssetNamedExe(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "nvim.zip")
	if err := os.WriteFile(p, makeZip(t, map[string]string{
		"nvim-win64/bin/tee.exe":  "helper",
		"nvim-win64/bin/nvim.exe": "main",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	extractDir, bin, err := inspectArchive(p, "neovim", "neovim", "nvim-win64.zip")
	if err != nil {
		t.Fatal(err)
	}
	if extractDir != "nvim-win64" || bin != "bin/nvim.exe" {
		t.Errorf("got extractDir=%q bin=%q", extractDir, bin)
	}
}

func TestGenerateFromGitHub(t *testing.T) {
	zipData := makeZip(t, map[string]string{
		"demo-1.2.3/demo.exe": "fake exe",
		"demo-1.2.3/LICENSE":  "MIT",
	})
	sum := sha256.Sum256(zipData)
	wantHash := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/demo", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(RepoInfo{
			Name:        "demo",
			FullName:    "acme/demo",
			Description: "Demo tool",
			HTMLURL:     "https://github.com/acme/demo",
			License:     &License{SPDXID: "MIT"},
		})
	})
	mux.HandleFunc("/repos/acme/demo/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Release{
			TagName: "v1.2.3",
			Assets: []Asset{
				{Name: "demo-1.2.3-windows-amd64.zip", BrowserDownloadURL: srv.URL + "/dl/demo-1.2.3-windows-amd64.zip"},
				{Name: "demo-1.2.3-linux-amd64.tar.gz", BrowserDownloadURL: srv.URL + "/dl/demo-1.2.3-linux-amd64.tar.gz"},
			},
		})
	})
	mux.HandleFunc("/dl/demo-1.2.3-windows-amd64.zip", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipData)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{
		Ref:     RepoRef{Owner: "acme", Repo: "demo"},
		APIBase: srv.URL,
		HTTP:    srv.Client(),
	}
	gen, err := Generate(client, GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if gen.Name != "demo" || gen.Version != "1.2.3" {
		t.Fatalf("unexpected generated metadata: %+v", gen)
	}

	var doc map[string]any
	if err := json.Unmarshal(gen.Data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["version"] != "1.2.3" || doc["homepage"] != "https://github.com/acme/demo" || doc["license"] != "MIT" {
		t.Errorf("unexpected doc: %v", doc)
	}
	arch := doc["architecture"].(map[string]any)["64bit"].(map[string]any)
	if arch["hash"] != wantHash {
		t.Errorf("hash = %v, want %s", arch["hash"], wantHash)
	}
	if arch["extract_dir"] != "demo-1.2.3" || arch["bin"] != "demo.exe" {
		t.Errorf("unexpected arch spec: %v", arch)
	}
	auto := doc["autoupdate"].(map[string]any)["architecture"].(map[string]any)["64bit"].(map[string]any)
	wantURL := "https://github.com/acme/demo/releases/download/v$version/demo-$version-windows-amd64.zip"
	if auto["url"] != wantURL {
		t.Errorf("autoupdate url = %v, want %s", auto["url"], wantURL)
	}
	if auto["extract_dir"] != "demo-$version" {
		t.Errorf("autoupdate extract_dir = %v", auto["extract_dir"])
	}
	if !strings.Contains(string(gen.Data), `"checkver": "github"`) {
		t.Errorf("manifest missing checkver github:\n%s", gen.Data)
	}
}

func TestBuildManifestPrefixedTagCheckver(t *testing.T) {
	data, err := buildManifest(RepoRef{Owner: "jqlang", Repo: "jq"}, &RepoInfo{
		Name:    "jq",
		HTMLURL: "https://github.com/jqlang/jq",
		License: &License{SPDXID: "MIT"},
	}, "1.8.2", "jq-$version", map[string]selectedAsset{
		"64bit": {
			Arch:  "64bit",
			Asset: Asset{Name: "jq-win64.exe", BrowserDownloadURL: "https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-win64.exe"},
			Hash:  strings.Repeat("a", 64),
			Bin:   "jq-win64.exe",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	cv, ok := doc["checkver"].(map[string]any)
	if !ok {
		t.Fatalf("expected checkver object, got %T: %v", doc["checkver"], doc["checkver"])
	}
	if cv["github"] != "https://github.com/jqlang/jq" || cv["regex"] != `jq-([0-9][0-9A-Za-z.+-]*)` {
		t.Errorf("unexpected checkver: %v", cv)
	}
	auto := doc["autoupdate"].(map[string]any)["architecture"].(map[string]any)["64bit"].(map[string]any)
	if auto["url"] != "https://github.com/jqlang/jq/releases/download/jq-$version/jq-win64.exe" {
		t.Errorf("autoupdate url = %v", auto["url"])
	}
}

func TestGenerateDownloadsAssetsInParallel(t *testing.T) {
	zip64 := makeZip(t, map[string]string{"demo-1.2.3/demo.exe": "exe64"})
	zipArm := makeZip(t, map[string]string{"demo-1.2.3-arm64/demo.exe": "exeArm"})

	var mu sync.Mutex
	inFlight := 0
	maxInFlight := 0
	release := make(chan struct{})
	bothStarted := make(chan struct{})
	var closeOnce sync.Once

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/demo", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(RepoInfo{Name: "demo", FullName: "acme/demo"})
	})
	mux.HandleFunc("/repos/acme/demo/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Release{
			TagName: "v1.2.3",
			Assets: []Asset{
				{Name: "demo-1.2.3-windows-amd64.zip", BrowserDownloadURL: "http://" + r.Host + "/dl/amd64.zip"},
				{Name: "demo-1.2.3-windows-arm64.zip", BrowserDownloadURL: "http://" + r.Host + "/dl/arm64.zip"},
			},
		})
	})
	download := func(data []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			inFlight++
			if inFlight > maxInFlight {
				maxInFlight = inFlight
			}
			if inFlight == 2 {
				closeOnce.Do(func() { close(bothStarted) })
			}
			mu.Unlock()
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			mu.Lock()
			inFlight--
			mu.Unlock()
			_, _ = w.Write(data)
		}
	}
	mux.HandleFunc("/dl/amd64.zip", download(zip64))
	mux.HandleFunc("/dl/arm64.zip", download(zipArm))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{
		Ref:     RepoRef{Owner: "acme", Repo: "demo"},
		APIBase: srv.URL,
		HTTP:    srv.Client(),
	}
	done := make(chan error, 1)
	go func() {
		_, err := Generate(client, GenerateOptions{})
		done <- err
	}()

	select {
	case <-bothStarted:
		close(release)
	case <-time.After(3 * time.Second):
		close(release)
		t.Error("downloads did not run concurrently")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if maxInFlight < 2 {
		t.Errorf("max concurrent downloads = %d, want 2", maxInFlight)
	}
}
