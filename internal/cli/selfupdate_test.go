package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aascer39/spcli/internal/github"
	"github.com/aascer39/spcli/internal/selfupdate"
)

type selfUpdateServer struct {
	server       *httptest.Server
	releaseTag   string
	zipName      string
	sumsName     string
	zipData      []byte
	sums         string
	omitZip      bool
	omitSums     bool
	apiHits      atomic.Int64
	downloadHits atomic.Int64
}

func makeZipBytes(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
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

func newSelfUpdateServer(t *testing.T, tag, arch, exeContent string) *selfUpdateServer {
	t.Helper()
	s := &selfUpdateServer{releaseTag: tag}
	version := strings.TrimPrefix(tag, "v")
	s.zipName = fmt.Sprintf("scoop-sp_%s_windows_%s.zip", version, arch)
	s.sumsName = fmt.Sprintf("scoop-sp_%s_checksums.txt", version)
	s.zipData = makeZipBytes(t, map[string]string{"scoop-sp.exe": exeContent, "LICENSE": "MIT"})
	sum := sha256.Sum256(s.zipData)
	s.sums = fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), s.zipName)
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/aascer39/spcli/releases/latest":
			s.apiHits.Add(1)
			var assets []github.Asset
			if !s.omitZip {
				assets = append(assets, github.Asset{Name: s.zipName, BrowserDownloadURL: s.server.URL + "/download/zip"})
			}
			if !s.omitSums {
				assets = append(assets, github.Asset{Name: s.sumsName, BrowserDownloadURL: s.server.URL + "/download/sums"})
			}
			_ = json.NewEncoder(w).Encode(github.Release{TagName: s.releaseTag, Assets: assets})
		case "/download/zip":
			s.downloadHits.Add(1)
			_, _ = w.Write(s.zipData)
		case "/download/sums":
			s.downloadHits.Add(1)
			_, _ = io.WriteString(w, s.sums)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func useSelfUpdateEnv(t *testing.T, apiBase, exePath, goos, goarch, version string) {
	t.Helper()
	origAPI, origGOOS, origGOARCH := selfUpdateAPIBase, selfUpdateGOOS, selfUpdateGOARCH
	origExe, origTerm, origVersion := selfUpdateExecutable, selfUpdateIsTerminal, Version
	selfUpdateAPIBase = apiBase
	selfUpdateGOOS = goos
	selfUpdateGOARCH = goarch
	selfUpdateExecutable = func() (string, error) { return exePath, nil }
	selfUpdateIsTerminal = func() bool { return false }
	Version = version
	t.Cleanup(func() {
		selfUpdateAPIBase, selfUpdateGOOS, selfUpdateGOARCH = origAPI, origGOOS, origGOARCH
		selfUpdateExecutable, selfUpdateIsTerminal, Version = origExe, origTerm, origVersion
	})
}

func setupSelfUpdateTest(t *testing.T, version, exeContent string) (*selfUpdateServer, string, string) {
	t.Helper()
	installFakeTools(t)
	cfg := setupCLIEnv(t, t.TempDir())
	exePath := filepath.Join(t.TempDir(), "scoop-sp.exe")
	if err := os.WriteFile(exePath, []byte(exeContent), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
	useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", version)
	return srv, cfg, exePath
}

func readExe(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSelfUpdateCheck(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--check")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "0.1.9") || !strings.Contains(stdout, "0.1.10") {
		t.Errorf("stdout missing versions:\n%s", stdout)
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed: %q", got)
	}
	if srv.downloadHits.Load() != 0 {
		t.Errorf("--check downloaded assets: %d", srv.downloadHits.Load())
	}

	stdout, stderr, code = runCLI(t, "--config", cfg, "self-update", "--check", "--json")
	if code != 0 {
		t.Fatalf("json code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload selfUpdateResult
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if payload.Current != "0.1.9" || payload.Latest != "0.1.10" || !payload.Available || payload.Updated {
		t.Errorf("payload = %+v", payload)
	}
	if payload.Asset != "scoop-sp_0.1.10_windows_amd64.zip" || payload.Path != exePath {
		t.Errorf("payload asset/path = %+v", payload)
	}
}

func TestSelfUpdateYesReplacesExecutable(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if got := readExe(t, exePath); got != "MZnew-binary" {
		t.Errorf("exe = %q, want new binary", got)
	}
	if !strings.Contains(stdout, "0.1.10") {
		t.Errorf("stdout missing new version:\n%s", stdout)
	}
	if srv.downloadHits.Load() != 2 {
		t.Errorf("downloads = %d, want 2", srv.downloadHits.Load())
	}
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Errorf(".old left behind: %v", err)
	}
}

func TestSelfUpdateYesJSON(t *testing.T) {
	_, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload selfUpdateResult
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if !payload.Available || !payload.Updated || payload.Path != exePath {
		t.Errorf("payload = %+v", payload)
	}
	if got := readExe(t, exePath); got != "MZnew-binary" {
		t.Errorf("exe = %q", got)
	}
}

func TestSelfUpdateJSONWithoutYesDoesNotReplace(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload selfUpdateResult
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if !payload.Available || payload.Updated {
		t.Errorf("payload = %+v", payload)
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed without --yes: %q", got)
	}
	if srv.downloadHits.Load() != 0 {
		t.Errorf("downloads = %d, want 0", srv.downloadHits.Load())
	}
}

func TestSelfUpdateUpToDate(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.10", "MZold")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "已是最新") {
		t.Errorf("stdout missing up-to-date message:\n%s", stdout)
	}
	if srv.downloadHits.Load() != 0 {
		t.Errorf("downloads = %d, want 0", srv.downloadHits.Load())
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed: %q", got)
	}

	stdout, _, code = runCLI(t, "--config", cfg, "self-update", "--json")
	if code != 0 {
		t.Fatalf("json code = %d, stdout=%s", code, stdout)
	}
	var payload selfUpdateResult
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if payload.Available || payload.Updated {
		t.Errorf("payload = %+v", payload)
	}
}

func TestSelfUpdateChecksumMismatch(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")
	srv.sums = fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), srv.zipName)

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes")
	if code != 5 {
		t.Fatalf("code = %d, want 5; stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "SHA256") {
		t.Errorf("stderr missing checksum error:\n%s", stderr)
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed after checksum failure: %q", got)
	}
}

func TestSelfUpdateMissingAssets(t *testing.T) {
	for _, tc := range []struct {
		name     string
		omitZip  bool
		omitSums bool
	}{
		{"zip", true, false},
		{"checksums", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")
			srv.omitZip, srv.omitSums = tc.omitZip, tc.omitSums
			stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes")
			if code != 5 {
				t.Fatalf("code = %d, want 5; stdout=%s stderr=%s", code, stdout, stderr)
			}
			if !strings.Contains(stderr, "缺少资产") {
				t.Errorf("stderr missing asset error:\n%s", stderr)
			}
			if got := readExe(t, exePath); got != "MZold" {
				t.Errorf("exe changed: %q", got)
			}
		})
	}
}

func TestSelfUpdateUnsupportedPlatform(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")

	selfUpdateGOOS = "linux"
	_, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes")
	if code != 1 || !strings.Contains(stderr, "仅支持 Windows") {
		t.Fatalf("linux: code=%d stderr=%s", code, stderr)
	}
	if srv.apiHits.Load() != 0 {
		t.Errorf("API called on unsupported platform: %d", srv.apiHits.Load())
	}

	selfUpdateGOOS = "windows"
	selfUpdateGOARCH = "riscv64"
	_, stderr, code = runCLI(t, "--config", cfg, "self-update", "--yes")
	if code != 1 || !strings.Contains(stderr, "不支持的架构") {
		t.Fatalf("arch: code=%d stderr=%s", code, stderr)
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed: %q", got)
	}
}

func TestSelfUpdateRejectsArgs(t *testing.T) {
	_, cfg, _ := setupSelfUpdateTest(t, "0.1.9", "MZold")
	_, _, code := runCLI(t, "--config", cfg, "self-update", "extra")
	if code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
}

func TestSelfUpdateCancelsInNonInteractiveMode(t *testing.T) {
	srv, cfg, exePath := setupSelfUpdateTest(t, "0.1.9", "MZold")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "已取消") {
		t.Errorf("stdout missing cancel message:\n%s", stdout)
	}
	if srv.downloadHits.Load() != 0 {
		t.Errorf("downloads = %d, want 0", srv.downloadHits.Load())
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed: %q", got)
	}
}

func appendBucketLocalPath(t *testing.T, cfg, localPath string) {
	t.Helper()
	f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(f, "\n[bucket]\nlocal_path = %q\n", localPath); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateTriggersSelfUpdateFromPersonalBucket(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		wantCalls []string
		inScoop   bool
	}{
		{name: "all-flag-local-repo", args: []string{"update", "--all"}, wantCalls: []string{"scoop config proxy", "scoop update *"}},
		{name: "star-arg-scoop-bucket", args: []string{"update", "*"}, wantCalls: []string{"scoop config proxy", "scoop update *"}, inScoop: true},
		{name: "no-args", args: []string{"update"}, wantCalls: []string{"scoop config proxy", "scoop update"}, inScoop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := installFakeTools(t)
			root := t.TempDir()
			cfg := setupCLIEnv(t, root)
			repoDir := t.TempDir()
			appendBucketLocalPath(t, cfg, repoDir)
			manifestPath := filepath.Join(repoDir, "bucket", "scoop-sp.json")
			if tc.inScoop {
				manifestPath = filepath.Join(root, "buckets", "aascer", "bucket", "scoop-sp.json")
			}
			writeCLIFile(t, manifestPath, `{"version":"0.1.10"}`)
			exePath := filepath.Join(t.TempDir(), "scoop-sp.exe")
			if err := os.WriteFile(exePath, []byte("MZold"), 0o755); err != nil {
				t.Fatal(err)
			}
			srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
			useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", "0.1.9")

			stdout, stderr, code := runCLI(t, append([]string{"--config", cfg}, tc.args...)...)
			if code != 0 {
				t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
			}
			if got := readExe(t, exePath); got != "MZnew-binary" {
				t.Errorf("exe = %q, want new binary", got)
			}
			if !strings.Contains(stdout, "自我更新") {
				t.Errorf("stdout missing self-update notice:\n%s", stdout)
			}
			if calls := readFakeCalls(t, logPath); strings.Join(calls, ",") != strings.Join(tc.wantCalls, ",") {
				t.Errorf("calls = %v, want %v", calls, tc.wantCalls)
			}
		})
	}
}

func TestUpdateSkipsSelfUpdateWhenBucketNotNewer(t *testing.T) {
	installFakeTools(t)
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	repoDir := t.TempDir()
	appendBucketLocalPath(t, cfg, repoDir)
	writeCLIFile(t, filepath.Join(repoDir, "bucket", "scoop-sp.json"), `{"version":"0.1.9"}`)
	exePath := filepath.Join(t.TempDir(), "scoop-sp.exe")
	if err := os.WriteFile(exePath, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
	useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", "0.1.9")

	stdout, stderr, code := runCLI(t, "--config", cfg, "update", "--all")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if srv.apiHits.Load() != 0 {
		t.Errorf("self-update API called: %d", srv.apiHits.Load())
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed: %q", got)
	}
	if strings.Contains(stdout, "自我更新") {
		t.Errorf("unexpected self-update notice:\n%s", stdout)
	}
}

func TestUpdateSkipsSelfUpdateWithoutManifest(t *testing.T) {
	installFakeTools(t)
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	repoDir := t.TempDir()
	appendBucketLocalPath(t, cfg, repoDir)
	exePath := filepath.Join(t.TempDir(), "scoop-sp.exe")
	if err := os.WriteFile(exePath, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
	useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", "0.1.9")

	stdout, stderr, code := runCLI(t, "--config", cfg, "update", "--all")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if srv.apiHits.Load() != 0 {
		t.Errorf("self-update API called: %d", srv.apiHits.Load())
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed: %q", got)
	}
}

func TestUpdateSelfUpdateFailureWarnsAndContinues(t *testing.T) {
	installFakeTools(t)
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	repoDir := t.TempDir()
	appendBucketLocalPath(t, cfg, repoDir)
	writeCLIFile(t, filepath.Join(repoDir, "bucket", "scoop-sp.json"), `{"version":"0.1.10"}`)
	exePath := filepath.Join(t.TempDir(), "scoop-sp.exe")
	if err := os.WriteFile(exePath, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
	srv.sums = fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), srv.zipName)
	useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", "0.1.9")

	stdout, stderr, code := runCLI(t, "--config", cfg, "update", "--all")
	if code != 0 {
		t.Fatalf("code = %d, want 0; stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "自我更新失败") {
		t.Errorf("stderr missing self-update warning:\n%s", stderr)
	}
	if got := readExe(t, exePath); got != "MZold" {
		t.Errorf("exe changed after failed self-update: %q", got)
	}
}

func TestSelfUpdateScoopInstallNoteAndStaleOld(t *testing.T) {
	installFakeTools(t)
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	exePath := filepath.Join(root, "apps", "scoop-sp", "current", "scoop-sp.exe")
	if err := os.MkdirAll(filepath.Dir(exePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exePath, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exePath+".old", []byte("MZstale"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
	useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", "0.1.9")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload selfUpdateResult
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if !payload.Updated || !strings.Contains(payload.Note, "scoop update scoop-sp") {
		t.Errorf("payload = %+v", payload)
	}
	if got := readExe(t, exePath); got != "MZnew-binary" {
		t.Errorf("exe = %q", got)
	}
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Errorf("stale .old not cleaned: %v", err)
	}
}

func TestSelfUpdateScoopInstallSyncsVersionRecord(t *testing.T) {
	installFakeTools(t)
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	appRoot := filepath.Join(root, "apps", "scoop-sp")
	oldDir := filepath.Join(appRoot, "0.1.9")
	writeCLIFile(t, filepath.Join(oldDir, "scoop-sp.exe"), "MZold")
	writeCLIFile(t, filepath.Join(oldDir, "LICENSE"), "old-license")
	writeCLIFile(t, filepath.Join(oldDir, "scoop-install.json"), `{"architecture":"64bit","bucket":"aascer"}`)
	writeCLIFile(t, filepath.Join(oldDir, "scoop-manifest.json"), `{"version":"0.1.9","architecture":{"64bit":{"url":"https://example.invalid/v0.1.9/scoop-sp_0.1.9_windows_amd64.zip","hash":"old64"}},"bin":["scoop-sp.exe",["scoop-sp.exe","sp"]]}`)
	currentDir := filepath.Join(appRoot, "current")
	if err := selfupdate.LinkCurrent(currentDir, oldDir); err != nil {
		t.Fatalf("create current link: %v", err)
	}
	exePath := filepath.Join(currentDir, "scoop-sp.exe")
	srv := newSelfUpdateServer(t, "v0.1.10", "amd64", "MZnew-binary")
	useSelfUpdateEnv(t, srv.server.URL, exePath, "windows", "amd64", "0.1.9")

	stdout, stderr, code := runCLI(t, "--config", cfg, "self-update", "--yes", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload selfUpdateResult
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if !payload.Updated || !strings.Contains(payload.Note, "同步版本记录为 0.1.10") {
		t.Errorf("payload = %+v", payload)
	}
	if strings.Contains(payload.Note, "scoop update scoop-sp") {
		t.Errorf("note still asks for manual scoop update: %q", payload.Note)
	}
	newDir := filepath.Join(appRoot, "0.1.10")
	if got := readExe(t, filepath.Join(newDir, "scoop-sp.exe")); got != "MZnew-binary" {
		t.Errorf("new version exe = %q", got)
	}
	if got := readExe(t, exePath); got != "MZnew-binary" {
		t.Errorf("current link exe = %q", got)
	}
	if got := readExe(t, filepath.Join(oldDir, "scoop-sp.exe")); got != "MZold" {
		t.Errorf("old version exe changed: %q", got)
	}
	if got := readExe(t, filepath.Join(newDir, "LICENSE")); got != "MIT" {
		t.Errorf("license = %q", got)
	}
	if _, err := os.Stat(filepath.Join(newDir, "scoop-sp.exe.old")); !os.IsNotExist(err) {
		t.Errorf("unexpected .old file: %v", err)
	}
	var manifest struct {
		Version      string `json:"version"`
		Architecture map[string]struct {
			URL  string `json:"url"`
			Hash string `json:"hash"`
		} `json:"architecture"`
	}
	manifestData, err := os.ReadFile(filepath.Join(newDir, "scoop-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	wantHash := selfupdate.ParseChecksums(srv.sums)[srv.zipName]
	if manifest.Version != "0.1.10" || manifest.Architecture["64bit"].Hash != wantHash ||
		!strings.Contains(manifest.Architecture["64bit"].URL, "v0.1.10/scoop-sp_0.1.10_windows_amd64.zip") {
		t.Errorf("manifest = %+v", manifest)
	}
	info, err := os.ReadFile(filepath.Join(newDir, "scoop-install.json"))
	if err != nil || !strings.Contains(string(info), `"bucket":"aascer"`) {
		t.Errorf("install info = %q, err=%v", info, err)
	}
}
