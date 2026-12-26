package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeTarGzip(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, file := range []string{name, "./demo-1.2.3/LICENSE"} {
		if err := tw.WriteHeader(&tar.Header{Name: file, Mode: 0644, Size: 3}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("abc")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGenerateTarAssets(t *testing.T) {
	data := makeTarGzip(t, "./demo-1.2.3/bin/demo.exe")
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/demo":
			json.NewEncoder(w).Encode(RepoInfo{Name: "demo"})
		case "/repos/acme/demo/releases/latest":
			var assets []Asset
			for _, name := range []string{"demo-windows-amd64.tar.gz", "demo-windows-arm64.TGZ"} {
				assets = append(assets, Asset{Name: name, Digest: "sha256:" + hash, BrowserDownloadURL: "http://" + r.Host + "/" + name})
			}
			json.NewEncoder(w).Encode(Release{TagName: "v1.2.3", Assets: assets})
		default:
			w.Write(data)
		}
	}))
	defer srv.Close()
	c := &Client{Ref: RepoRef{Owner: "acme", Repo: "demo"}, APIBase: srv.URL, HTTP: srv.Client()}
	gen, err := Generate(c, GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Architecture map[string]archSpec
	}
	if err := json.Unmarshal(gen.Data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"64bit", "arm64"} {
		entry := doc.Architecture[arch]
		if entry.ExtractDir != "demo-1.2.3" || entry.Bin != "bin/demo.exe" || entry.Hash != hash {
			t.Errorf("%s: %+v", arch, entry)
		}
	}
}

func TestArchiveSelection(t *testing.T) {
	for _, name := range []string{"demo-win64.7Z", "demo-win64.tar.gz", "demo-win64.tgz"} {
		assets := []Asset{{Name: name}, {Name: "demo-linux-arm64.tar.gz"}}
		got, err := selectAssets(assets, "demo", "demo")
		if err != nil || len(got) != 1 || got["64bit"].Name != name {
			t.Errorf("%s: %v, %v", name, got, err)
		}
		got, err = selectAssets(append(assets, Asset{Name: "demo-win64.zip"}), "demo", "demo")
		if err != nil || got["64bit"].Name != "demo-win64.zip" {
			t.Errorf("zip preference: %v, %v", got, err)
		}
	}
}

func TestTarRejectsInvalidArchives(t *testing.T) {
	valid := makeTarGzip(t, "demo.exe")
	for name, data := range map[string][]byte{
		"truncated": valid[:len(valid)-4],
		"traversal": makeTarGzip(t, "../demo.exe"),
		"no-exe":    makeTarGzip(t, "demo.txt"),
	} {
		p := filepath.Join(t.TempDir(), "demo.tgz")
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := inspectArchive(p, "demo", "demo", "demo.tgz"); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSevenZipListing(t *testing.T) {
	list := "Path = demo\r\nAttributes = D\r\n\r\nPath = demo\\工具.exe\r\nAttributes = A"
	files, err := parseSevenZipList(strings.NewReader(list))
	if err != nil || len(files) != 1 || files[0] != "demo/工具.exe" {
		t.Fatalf("files=%v err=%v", files, err)
	}
	for _, bad := range []string{"Path = demo.exe\nEncrypted = +", "Path = ../demo.exe\n"} {
		if _, err := parseSevenZipList(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := sevenZipFiles("missing.7z"); err == nil || !strings.Contains(err.Error(), "scoop install 7zip") {
		t.Errorf("missing dependency: %v", err)
	}
}

func TestInspectSevenZip(t *testing.T) {
	tool, err := exec.LookPath("7z")
	if err != nil {
		tool, err = exec.LookPath("7zz")
		if err != nil {
			t.Skip("7-Zip unavailable")
		}
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "demo", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo", "bin", "demo.exe"), []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tool, "a", "demo.7z", "demo")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create fixture: %v %s", err, out)
	}
	top, bin, err := inspectArchive(filepath.Join(dir, "demo.7z"), "demo", "demo", "demo.7z")
	if err != nil || top != "demo" || bin != "bin/demo.exe" {
		t.Fatalf("top=%q bin=%q err=%v", top, bin, err)
	}
}

func TestArchiveExecutableTieBreak(t *testing.T) {
	p := filepath.Join(t.TempDir(), "demo.zip")
	if err := os.WriteFile(p, makeZip(t, map[string]string{"z.exe": "", "a.EXE": ""}), 0600); err != nil {
		t.Fatal(err)
	}
	_, bin, err := inspectArchive(p, "demo", "demo", "demo.zip")
	if err != nil || bin != "a.EXE" {
		t.Fatalf("bin=%q err=%v", bin, err)
	}
}
