package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInfoNativeNoRemoteNoSubprocess(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"version":"9.0"}`)
	}))
	defer srv.Close()

	writeFile := writeCLIFile
	writeFile(t, filepath.Join(root, "apps", "remote", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "remote", "1.0", "scoop-install.json"),
		fmt.Sprintf(`{"url":%q}`, srv.URL+"/app.json"))

	stdout, stderr, code := runCLI(t, "--config", cfg, "info", "remote", "--json")
	if code != 0 {
		t.Fatalf("code = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if hits.Load() != 0 {
		t.Errorf("info made %d HTTP requests", hits.Load())
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Errorf("info spawned subprocesses: %v", calls)
	}
	var payload struct {
		App            string   `json:"app"`
		Installed      bool     `json:"installed"`
		InstalledVer   string   `json:"installedVersion"`
		ManifestStatus string   `json:"manifestStatus"`
		ManifestError  string   `json:"manifestError"`
		Depends        []string `json:"depends"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if payload.App != "remote" || !payload.Installed || payload.InstalledVer != "1.0" ||
		payload.ManifestStatus != "unknown" || payload.ManifestError == "" || payload.Depends == nil {
		t.Errorf("payload = %+v", payload)
	}
}

func TestInfoNativeTextStatesAndJSON(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)

	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "ok.json"),
		`{"version":"2.0","description":"Good app","homepage":"https://example.com","depends":["git"]}`)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "bad.json"), `{not json`)

	// Installed app with corrupt metadata.
	writeCLIFile(t, filepath.Join(root, "apps", "broken", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "broken", "1.0", "scoop-install.json"), `{broken`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "info", "main/ok")
	if code != 0 {
		t.Fatalf("code = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, want := range []string{"Name:", "未安装", "Manifest:", "2.0", "Good app", "https://example.com", "git"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("ok text missing %q:\n%s", want, stdout)
		}
	}

	stdout, _, _ = runCLI(t, "--config", cfg, "info", "bad")
	if !strings.Contains(stdout, "读取失败") {
		t.Errorf("corrupt manifest text should say 读取失败:\n%s", stdout)
	}
	stdout, _, _ = runCLI(t, "--config", cfg, "info", "broken")
	if !strings.Contains(stdout, "未知") || !strings.Contains(stdout, "安装") {
		t.Errorf("corrupt metadata text should show unknown install state:\n%s", stdout)
	}
	stdout, _, _ = runCLI(t, "--config", cfg, "info", "nope")
	if !strings.Contains(stdout, "未安装") || !strings.Contains(stdout, "未找到清单") {
		t.Errorf("missing app text should show not installed and missing manifest:\n%s", stdout)
	}

	stdout, _, code = runCLI(t, "--config", cfg, "info", "broken", "--json")
	if code != 0 {
		t.Fatalf("broken json code = %d", code)
	}
	var payload struct {
		Installed      bool   `json:"installed"`
		InstallUnknown bool   `json:"installUnknown"`
		InstallError   string `json:"installError"`
		ManifestStatus string `json:"manifestStatus"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if !payload.Installed || !payload.InstallUnknown || payload.InstallError == "" || payload.ManifestStatus != "unknown" {
		t.Errorf("broken payload = %+v", payload)
	}
}

func TestInfoOfficialForwardsAndRejectsJSON(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	_, _, code := runCLI(t, "--config", cfg, "info", "--official", "--", "-weird name")
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop info -weird name" {
		t.Fatalf("calls = %v", calls)
	}
	argv := readFakeArgvCalls(t, logPath)
	if len(argv) != 1 || argv[0].Tool != "scoop" || !slices.Equal(argv[0].Args, []string{"info", "-weird name"}) {
		t.Fatalf("argv calls = %+v, want exact boundaries for -weird name", argv)
	}

	for _, arg := range []string{"two words", `semi;colon & pipe|`, `spaced "quote"`} {
		_, _, code := runCLI(t, "--config", cfg, "info", "--official", "--", arg)
		if code != 0 {
			t.Fatalf("info --official %q: code=%d", arg, code)
		}
	}
	argv = readFakeArgvCalls(t, logPath)
	special := []string{"-weird name", "two words", `semi;colon & pipe|`, `spaced "quote"`}
	if len(argv) != len(special) {
		t.Fatalf("argv calls = %+v, want %d", argv, len(special))
	}
	for i, arg := range special {
		if argv[i].Tool != "scoop" || !slices.Equal(argv[i].Args, []string{"info", arg}) {
			t.Errorf("argv call %d = %+v, want exact boundaries for %q", i, argv[i], arg)
		}
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "7")
	_, _, code = runCLI(t, "--config", cfg, "info", "--official", "nu")
	if code != 7 {
		t.Errorf("official exit code = %d, want 7", code)
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "0")
	before := len(readFakeCalls(t, logPath))
	stdout, _, code := runCLI(t, "--config", cfg, "info", "--official", "--json", "nu")
	if code != 2 || stdout != "" {
		t.Errorf("official --json: code=%d stdout=%q", code, stdout)
	}
	if after := len(readFakeCalls(t, logPath)); after != before {
		t.Errorf("official --json launched scoop: %v", readFakeCalls(t, logPath)[before:])
	}
}

func TestInfoUsageErrors(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	for _, args := range [][]string{
		{"info"},
		{"info", "a", "b"},
		{"info", "main/"},
		{"info", `..\escape`},
	} {
		stdout, _, code := runCLI(t, append([]string{"--config", cfg}, args...)...)
		if code != 2 || stdout != "" {
			t.Errorf("%v: code=%d stdout=%q, want 2/empty", args, code, stdout)
		}
	}
}
