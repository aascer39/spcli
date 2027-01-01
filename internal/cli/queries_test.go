package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func writeXDGScoopConfig(t *testing.T, content string) {
	t.Helper()
	writeCLIFile(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "scoop", "config.json"), content)
}

func TestStatusOfflineJSONNoSubprocessNoNetwork(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"version":"2.0"}`)
	}))
	defer srv.Close()

	writeCLIFile(t, filepath.Join(root, "apps", "remote", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "remote", "1.0", "scoop-install.json"),
		fmt.Sprintf(`{"url":%q}`, srv.URL+"/app.json"))

	stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--offline", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if hits.Load() != 0 {
		t.Fatalf("offline status made %d HTTP requests", hits.Load())
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("offline status spawned subprocesses: %v", calls)
	}
	var payload struct {
		Remote struct {
			Checked bool `json:"checked"`
			Offline bool `json:"offline"`
		} `json:"remote"`
		Apps []struct {
			Name     string `json:"name"`
			Unknown  bool   `json:"unknown"`
			Removed  bool   `json:"removed"`
			Outdated bool   `json:"outdated"`
		} `json:"apps"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if payload.Remote.Checked || !payload.Remote.Offline {
		t.Errorf("remote = %+v", payload.Remote)
	}
	if len(payload.Apps) != 1 || payload.Apps[0].Name != "remote" || !payload.Apps[0].Unknown ||
		payload.Apps[0].Removed || payload.Apps[0].Outdated {
		t.Errorf("apps = %+v", payload.Apps)
	}
	if strings.Contains(stdout, "Everything is ok") {
		t.Error("JSON output mixed in human hints")
	}
}

func TestStatusLocalJSONSkipsGitAndScoop(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "nu.json"), `{"version":"1.2"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "nu", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "nu", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--local", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("status --local spawned subprocesses: %v", calls)
	}
	var payload struct {
		Apps []struct {
			Name     string `json:"name"`
			Outdated bool   `json:"outdated"`
		} `json:"apps"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if len(payload.Apps) != 1 || payload.Apps[0].Name != "nu" || !payload.Apps[0].Outdated {
		t.Errorf("apps = %+v", payload.Apps)
	}
}

func TestStatusRemoteCheckFailureNotReportedUpToDate(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
	}{
		{"network128", "128"},
		{"non128", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := setupCLIEnv(t, root)
			logPath := installFakeTools(t)
			t.Setenv("SPCLI_FAKE_EXIT_GIT", tc.code)

			writeCLIFile(t, filepath.Join(root, "apps", "scoop", "current", ".git", "HEAD"), "ref: refs/heads/master\n")

			stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--json")
			if code != 0 {
				t.Fatalf("code = %d, stdout=%s stderr=%s", code, stdout, stderr)
			}
			if strings.Contains(strings.ToLower(stdout), "up to date") || strings.Contains(stdout, "Everything is ok") {
				t.Errorf("failed remote check reported success:\n%s", stdout)
			}
			var payload struct {
				Remote struct {
					Checked        bool   `json:"checked"`
					NetworkFailure bool   `json:"networkFailure"`
					Error          string `json:"error"`
				} `json:"remote"`
			}
			if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
				t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
			}
			if !payload.Remote.Checked || !payload.Remote.NetworkFailure || payload.Remote.Error == "" {
				t.Errorf("remote = %+v", payload.Remote)
			}
			calls := readFakeCalls(t, logPath)
			if len(calls) == 0 || !strings.HasPrefix(calls[0], "git fetch") {
				t.Errorf("calls = %v, want git fetch", calls)
			}
			for _, c := range calls {
				if strings.HasPrefix(c, "scoop") {
					t.Errorf("status spawned scoop: %v", calls)
				}
			}

			humanOut, _, code := runCLI(t, "--config", cfg, "status")
			if code != 0 {
				t.Fatalf("human status code = %d", code)
			}
			if strings.Contains(strings.ToLower(humanOut), "up to date") {
				t.Errorf("human output reported up to date on failure:\n%s", humanOut)
			}
		})
	}
}

func TestStatusUnreadableAppsDirIsNotNormal(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(root, "apps"), "not a directory")

	stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--local")
	if code == 0 {
		t.Fatalf("expected failure for unreadable apps dir, stdout=%s", stdout)
	}
	if strings.Contains(stdout, "Everything is ok") {
		t.Errorf("unreadable apps dir reported normal:\n%s", stdout)
	}
	if !strings.Contains(stderr, "错误") {
		t.Errorf("stderr missing error: %s", stderr)
	}
}

func TestStatusOfficialForwardingAndUnsupportedFlags(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "7")

	_, _, code := runCLI(t, "--config", cfg, "status", "--official", "--local")
	if code != 7 {
		t.Fatalf("official status exit code = %d, want 7", code)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop status --local" {
		t.Fatalf("calls = %v", calls)
	}

	for _, args := range [][]string{
		{"--config", cfg, "status", "--official", "--json"},
		{"--config", cfg, "status", "--official", "--offline"},
	} {
		_, _, code := runCLI(t, args...)
		if code != 2 {
			t.Errorf("%v exit code = %d, want 2", args, code)
		}
	}
	if got := readFakeCalls(t, logPath); len(got) != 1 {
		t.Errorf("unsupported official flags spawned commands: %v", got)
	}
}

func TestSourceNoJunctionListAndDryRun(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	writeCLIFile(t, filepath.Join(root, "config.json"), `{"no_junction":true}`)
	writeCLIFile(t, filepath.Join(root, "apps", "tool", "1.0", "install.json"),
		"\xef\xbb\xbf"+`{"bucket":"main"}`)
	writeCLIFile(t, filepath.Join(root, "buckets", "extras", "bucket", "tool.json"), `{"version":"2.0"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "source", "--json")
	var rows []struct{ App, Bucket string }
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil || code != 0 || stderr != "" ||
		len(rows) != 1 || rows[0].App != "tool" || rows[0].Bucket != "main" {
		t.Fatalf("source list = %q, stderr=%q, code=%d, err=%v", stdout, stderr, code, err)
	}
	stdout, stderr, code = runCLI(t, "--config", cfg, "source", "--all", "extras", "--dry-run", "--json")
	var plan struct{ Plans []sourceAllPlan }
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || code != 0 || stderr != "" ||
		len(plan.Plans) != 1 || plan.Plans[0].App != "tool" || plan.Plans[0].From != "main" || plan.Plans[0].To != "extras" {
		t.Fatalf("source dry run = %q, stderr=%q, code=%d, err=%v", stdout, stderr, code, err)
	}
}

func TestListNativeJSONQueryAndOutdated(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)

	// nu: outdated local app in personal bucket.
	writeCLIFile(t, filepath.Join(root, "buckets", "aascer", "bucket", "nu.json"), `{"version":"1.2"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "nu", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "nu", "1.0", "scoop-install.json"), `{"bucket":"aascer"}`)

	// foo: up to date local app.
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "foo.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "foo", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "foo", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	// gapp: outdated global app with architecture and hold.
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "gapp.json"), `{"version":"2.0"}`)
	writeCLIFile(t, filepath.Join(global, "apps", "gapp", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(global, "apps", "gapp", "1.0", "scoop-install.json"),
		`{"bucket":"main","architecture":"arm64","hold":true}`)

	// old: only deprecated manifest remains -> deprecated (plain) / deprecated + removed (status).
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "deprecated", "old.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "old", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "old", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	// fail: broken installation without current.
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "fail.json"), `{"version":"1.0"}`)
	if err := os.MkdirAll(filepath.Join(root, "apps", "fail"), 0o755); err != nil {
		t.Fatal(err)
	}

	// auto: manifest from <root>/workspace/<app>.json.
	workspaceManifest := filepath.Join(root, "workspace", "auto.json")
	writeCLIFile(t, workspaceManifest, `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "auto", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "auto", "1.0", "scoop-install.json"),
		fmt.Sprintf(`{"url":%q}`, workspaceManifest))

	// corrupt: malformed bucket manifest must not matter to plain list.
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "corrupt.json"), `{not json`)
	writeCLIFile(t, filepath.Join(root, "apps", "corrupt", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "corrupt", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	type listRow struct {
		Name          string `json:"name"`
		Version       string `json:"version"`
		LatestVersion string `json:"latestVersion"`
		Source        string `json:"source"`
		Updated       string `json:"updated"`
		Info          string `json:"info"`
		Global        bool   `json:"global"`
		Hold          bool   `json:"hold"`
		Deprecated    bool   `json:"deprecated"`
		Removed       bool   `json:"removed"`
		Failed        bool   `json:"failed"`
		Outdated      bool   `json:"outdated"`
		Unknown       bool   `json:"unknown"`
		Error         string `json:"error"`
		Architecture  string `json:"architecture"`
	}
	runList := func(args ...string) []listRow {
		t.Helper()
		full := append([]string{"--config", cfg, "list"}, args...)
		stdout, stderr, code := runCLI(t, full...)
		if code != 0 {
			t.Fatalf("list %v code=%d stdout=%s stderr=%s", args, code, stdout, stderr)
		}
		var rows []listRow
		if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
			t.Fatalf("list JSON invalid: %v\n%s", err, stdout)
		}
		return rows
	}

	rows := runList("--json")
	byName := map[string]listRow{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	if len(rows) != 7 {
		t.Fatalf("rows = %+v", rows)
	}
	if nu := byName["nu"]; nu.Version != "1.0" || nu.Source != "aascer" || nu.Updated == "" || nu.Outdated {
		t.Errorf("nu plain list = %+v", nu)
	}
	if g := byName["gapp"]; !g.Global || !g.Hold || g.Architecture != "arm64" || !strings.Contains(g.Info, "Global install") || !strings.Contains(g.Info, "Held package") {
		t.Errorf("gapp = %+v", g)
	}
	if old := byName["old"]; !old.Deprecated || old.Removed || !strings.Contains(old.Info, "Deprecated") {
		t.Errorf("old = %+v", old)
	}
	if fail := byName["fail"]; !fail.Failed || !strings.Contains(fail.Info, "Install failed") {
		t.Errorf("fail = %+v", fail)
	}
	if auto := byName["auto"]; auto.Source != "<auto-generated>" {
		t.Errorf("auto = %+v", auto)
	}
	if corrupt := byName["corrupt"]; corrupt.Unknown || corrupt.Error != "" {
		t.Errorf("plain list loaded update manifest for corrupt app: %+v", corrupt)
	}

	filtered := runList("NU", "--json")
	if len(filtered) != 1 || filtered[0].Name != "nu" {
		t.Errorf("case-insensitive regex query = %+v", filtered)
	}
	outdated := runList("--outdated", "--json")
	if len(outdated) != 2 {
		t.Fatalf("outdated rows = %+v, want nu and gapp", outdated)
	}
	for _, r := range outdated {
		if r.Name != "nu" && r.Name != "gapp" {
			t.Errorf("unexpected outdated row %+v", r)
		}
		if !r.Outdated || r.LatestVersion == "" {
			t.Errorf("outdated row missing update info: %+v", r)
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("native list spawned subprocesses: %v", calls)
	}

	_, _, code := runCLI(t, "--config", cfg, "list", "[", "--json")
	if code != 2 {
		t.Errorf("invalid regex exit code = %d, want 2", code)
	}
}

func TestListNoNetworkNoGitAndMessages(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"version":"2.0"}`)
	}))
	defer srv.Close()

	writeCLIFile(t, filepath.Join(root, "apps", "remote", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "remote", "1.0", "scoop-install.json"),
		fmt.Sprintf(`{"url":%q}`, srv.URL+"/app.json"))
	writeCLIFile(t, filepath.Join(root, "apps", "unc", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "unc", "1.0", "scoop-install.json"),
		`{"url":"\\\\server\\share\\unc.json"}`)

	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "outdated.json"), `{"version":"2.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "outdated", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "outdated", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	for _, args := range [][]string{
		{"--config", cfg, "list", "--json"},
		{"--config", cfg, "list", "--outdated", "--json"},
	} {
		stdout, stderr, code := runCLI(t, args...)
		if code != 0 {
			t.Fatalf("%v code=%d stdout=%s stderr=%s", args, code, stdout, stderr)
		}
		if hits.Load() != 0 {
			t.Fatalf("%v made %d HTTP requests", args, hits.Load())
		}
		if calls := readFakeCalls(t, logPath); len(calls) != 0 {
			t.Fatalf("%v spawned subprocesses: %v", args, calls)
		}
		var rows []map[string]any
		if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
			t.Fatalf("%v invalid JSON: %v\n%s", args, err, stdout)
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("list commands spawned subprocesses: %v", calls)
	}

	// Plain list has no match vs outdated has no updates vs no apps.
	if out, _, code := runCLI(t, "--config", cfg, "list", "nomatch"); code != 0 || !strings.Contains(out, "没有匹配的软件") {
		t.Errorf("no-match text = %q (code %d)", out, code)
	}
	emptyRoot := t.TempDir()
	emptyCfg := setupCLIEnv(t, emptyRoot)
	installFakeTools(t)
	if err := os.MkdirAll(filepath.Join(emptyRoot, "apps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, _, code := runCLI(t, "--config", emptyCfg, "list"); code != 0 || !strings.Contains(out, "没有已安装的软件") {
		t.Errorf("empty list text = %q (code %d)", out, code)
	}
	upToDateRoot := t.TempDir()
	upToDateCfg := setupCLIEnv(t, upToDateRoot)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(upToDateRoot, "buckets", "main", "bucket", "same.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(upToDateRoot, "apps", "same", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(upToDateRoot, "apps", "same", "1.0", "scoop-install.json"), `{"bucket":"main"}`)
	if out, _, code := runCLI(t, "--config", upToDateCfg, "list", "--outdated"); code != 0 || !strings.Contains(out, "没有可更新的软件") {
		t.Errorf("no-update text = %q (code %d)", out, code)
	}
}

func TestListEmptyJSONIsArray(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	if err := os.MkdirAll(filepath.Join(root, "apps"), 0o755); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCLI(t, "--config", cfg, "list", "--json")
	if code != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if strings.TrimSpace(stdout) != "[]" {
		t.Errorf("empty list JSON = %q, want []", stdout)
	}
}

func TestListUsesPortableScoopConfig(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	portableGlobal := t.TempDir()
	xdgGlobal := t.TempDir()
	writeXDGScoopConfig(t, fmt.Sprintf(`{"NO_JUNCTION":false,"GLOBAL_PATH":%q}`, xdgGlobal))
	writeCLIFile(t, filepath.Join(root, "config.json"),
		fmt.Sprintf(`{"NO_JUNCTION":true,"GLOBAL_PATH":%q}`, portableGlobal))

	writeCLIFile(t, filepath.Join(root, "apps", "local1", "1.0", "scoop-install.json"), `{"bucket":"main"}`)
	writeCLIFile(t, filepath.Join(portableGlobal, "apps", "glob1", "2.0", "scoop-install.json"), `{"bucket":"main"}`)
	writeCLIFile(t, filepath.Join(xdgGlobal, "apps", "xdgapp", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "list", "--json")
	if code != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var rows []struct {
		Name   string `json:"name"`
		Global bool   `json:"global"`
		Failed bool   `json:"failed"`
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	byName := map[string]struct {
		Name   string `json:"name"`
		Global bool   `json:"global"`
		Failed bool   `json:"failed"`
	}{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	if _, ok := byName["xdgapp"]; ok {
		t.Errorf("XDG GLOBAL_PATH should be overridden: %+v", rows)
	}
	if l, ok := byName["local1"]; !ok || l.Failed {
		t.Errorf("portable NO_JUNCTION not used: %+v", rows)
	}
	if g, ok := byName["glob1"]; !ok || !g.Global {
		t.Errorf("portable GLOBAL_PATH not used: %+v", rows)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("native list spawned subprocesses: %v", calls)
	}
}

func TestListOfficialForwardingAndUnsupportedFlags(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "5")

	_, _, code := runCLI(t, "--config", cfg, "list", "--official", "nu")
	if code != 5 {
		t.Fatalf("official list exit code = %d, want 5", code)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop list nu" {
		t.Fatalf("calls = %v", calls)
	}

	for _, args := range [][]string{
		{"--config", cfg, "list", "--official", "--outdated"},
		{"--config", cfg, "list", "--official", "--json"},
	} {
		_, _, code := runCLI(t, args...)
		if code != 2 {
			t.Errorf("%v exit code = %d, want 2", args, code)
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 1 {
		t.Errorf("unsupported official flags spawned commands: %v", calls)
	}
}

func TestSearchNativeAndOfficial(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "nu.json"), `{"version":"1.0","description":"shell"}`)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "nunit.json"), `{"version":"2.0","description":"testing"}`)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "other.json"), `{"version":"3.0","description":"mentions nu"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "search", "NU", "--json")
	if code != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var rows []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("search JSON invalid: %v\n%s", err, stdout)
	}
	if len(rows) != 2 {
		t.Fatalf("search rows = %+v", rows)
	}
	for _, r := range rows {
		if r.Name == "other" {
			t.Errorf("description match leaked into name matches: %+v", rows)
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("native search spawned subprocesses: %v", calls)
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "6")
	_, _, code = runCLI(t, "--config", cfg, "search", "--official", "nu")
	if code != 6 {
		t.Fatalf("official search exit code = %d, want 6", code)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop search nu" {
		t.Fatalf("calls = %v", calls)
	}

	for _, args := range [][]string{
		{"--config", cfg, "search", "--official", "--bucket", "main", "nu"},
		{"--config", cfg, "search", "--official", "--json", "nu"},
	} {
		_, _, code := runCLI(t, args...)
		if code != 2 {
			t.Errorf("%v exit code = %d, want 2", args, code)
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 1 {
		t.Errorf("unsupported search flags spawned command: %v", calls)
	}
}

func TestLocalQueryAnnotationsLimitedToQueries(t *testing.T) {
	root := newRootCmd()
	queries := map[string]bool{"search": true, "list": true, "status": true}
	for _, name := range []string{
		"search", "list", "status",
		"config", "source", "version", "install", "update", "clean", "bucket", "doctor", "hold", "unhold", "manifest",
	} {
		cmd, _, err := root.Find([]string{name})
		if err != nil || cmd == nil {
			t.Fatalf("command %s not found: %v", name, err)
		}
		if got := isLocalQuery(cmd); got != queries[name] {
			t.Errorf("isLocalQuery(%s) = %v, want %v", name, got, queries[name])
		}
	}
}
