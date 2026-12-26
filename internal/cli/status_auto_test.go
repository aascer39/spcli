package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aascer39/spcli/internal/scoop"
)

func writeStatusApp(t *testing.T, root, app, installed, latest, bucket string) {
	t.Helper()
	writeCLIFile(t, filepath.Join(root, "apps", app, "current", "scoop-manifest.json"), `{"version":"`+installed+`"}`)
	writeCLIFile(t, filepath.Join(root, "apps", app, installed, "scoop-install.json"), `{"bucket":"`+bucket+`"}`)
	if latest != "" {
		writeCLIFile(t, filepath.Join(root, "buckets", bucket, "bucket", app+".json"), `{"version":"`+latest+`"}`)
	}
}

func TestStatusAutoUpdateMultipleReposOnceThenSyncedNoCalls(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	scoopDir := filepath.Join(root, "apps", "scoop", "current")
	mainDir := filepath.Join(root, "buckets", "main")
	extraDir := filepath.Join(root, "buckets", "extras")
	writeStatusRepo(t, scoopDir, "ref: refs/heads/master", "master", sha1, sha2)
	writeStatusRepo(t, mainDir, "ref: refs/heads/master", "master", sha1, sha2)
	writeStatusRepo(t, extraDir, "ref: refs/heads/master", "master", sha1, sha2)
	writeStatusApp(t, root, "app", "1.0", "2.0", "main")

	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("empty git command")
		}
		switch args[0] {
		case "fetch":
			return "", nil
		case "log":
			if len(args) != 4 || args[1] != "-1" || args[2] != "--format=%H" || args[3] != "HEAD..origin/master" {
				return "", errors.New("unexpected log arguments")
			}
			return sha2 + "\n", nil
		}
		return "", errors.New("unexpected git command")
	})

	t.Setenv("SPCLI_FAKE_UPDATE_ROOT", root)

	out, errOut, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, errOut)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop update" {
		t.Fatalf("calls = %v, want exactly [scoop update]", calls)
	}
	if !strings.Contains(out, "3.0") || strings.Contains(out, "2.0") {
		t.Errorf("first output should reflect updated manifest 3.0 only:\n%s", out)
	}
	installed, err := os.ReadFile(filepath.Join(root, "apps", "app", "current", "scoop-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(installed), "1.0") {
		t.Errorf("installed app was changed by status: %s", installed)
	}

	// Sync the refs and query again: nothing should call scoop update.
	writeStatusRepo(t, scoopDir, "ref: refs/heads/master", "master", sha2, sha2)
	writeStatusRepo(t, mainDir, "ref: refs/heads/master", "master", sha2, sha2)
	writeStatusRepo(t, extraDir, "ref: refs/heads/master", "master", sha2, sha2)
	out2, errOut2, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("second status code=%d stdout=%s stderr=%s", code, out2, errOut2)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 1 {
		t.Fatalf("second query calls = %v, want no additional scoop update", calls)
	}
	if !strings.Contains(out2, "3.0") {
		t.Errorf("second output should still show manifest 3.0:\n%s", out2)
	}
}

func TestStatusUpToDateListsOutdatedAppWithoutUpdate(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	sha1 := strings.Repeat("1", 40)

	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha1)
	writeStatusRepo(t, filepath.Join(root, "buckets", "main"), "ref: refs/heads/master", "master", sha1, sha1)
	writeStatusApp(t, root, "app", "1.0", "2.0", "main")

	var logCalls atomic.Int32
	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("empty git command")
		}
		switch args[0] {
		case "fetch":
			return "", nil
		case "log":
			logCalls.Add(1)
			return "", errors.New("log should be skipped when refs are equal")
		}
		return "", errors.New("unexpected git command")
	})

	out, errOut, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, errOut)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("calls = %v, want none", calls)
	}
	if logCalls.Load() != 0 {
		t.Errorf("git log called %d times, want 0 for equal refs", logCalls.Load())
	}
	if !strings.Contains(out, "up to date") || !strings.Contains(out, "app") || !strings.Contains(out, "2.0") {
		t.Errorf("output missing up-to-date summary or outdated app:\n%s", out)
	}
	if strings.Contains(errOut, "WARN") {
		t.Errorf("unexpected warning: %s", errOut)
	}
}

func TestStatusNonGitBucketSkipped(t *testing.T) {
	t.Run("ordinary_bucket_only", func(t *testing.T) {
		root := t.TempDir()
		cfg := setupCLIEnv(t, root)
		logPath := installFakeTools(t)
		sha1 := strings.Repeat("1", 40)

		writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha1)
		plainDir := filepath.Join(root, "buckets", "plain")
		writeStatusApp(t, root, "app", "1.0", "2.0", "plain")
		if _, err := os.Stat(filepath.Join(plainDir, ".git")); !os.IsNotExist(err) {
			t.Fatalf("fixture should be a plain non-git bucket: %v", err)
		}

		var gitCalls atomic.Int32
		stubStatusGit(t, func(dir string, args ...string) (string, error) {
			if sameDir(dir, plainDir) {
				return "", errors.New("plain bucket must not invoke git")
			}
			if len(args) == 0 || args[0] != "fetch" {
				return "", errors.New("unexpected git command")
			}
			gitCalls.Add(1)
			return "", nil
		})

		out, errOut, code := runCLI(t, "--config", cfg, "status")
		if code != 0 {
			t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, errOut)
		}
		if calls := readFakeCalls(t, logPath); len(calls) != 0 {
			t.Fatalf("calls = %v, want none", calls)
		}
		if strings.Contains(errOut, "WARN") || strings.Contains(out, "WARN") {
			t.Errorf("plain bucket produced warning:\nstdout=%s\nstderr=%s", out, errOut)
		}
		if !strings.Contains(out, "app") || !strings.Contains(out, "2.0") {
			t.Errorf("output missing local manifest status:\n%s", out)
		}
		if gitCalls.Load() != 1 {
			t.Errorf("git calls = %d, want only Scoop fetch", gitCalls.Load())
		}
	})

	t.Run("other_bucket_still_updates", func(t *testing.T) {
		root := t.TempDir()
		cfg := setupCLIEnv(t, root)
		logPath := installFakeTools(t)
		sha1 := strings.Repeat("1", 40)
		sha2 := strings.Repeat("2", 40)

		writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha1)
		plainDir := filepath.Join(root, "buckets", "plain")
		writeStatusApp(t, root, "app", "1.0", "2.0", "plain")
		writeStatusRepo(t, filepath.Join(root, "buckets", "extras"), "ref: refs/heads/master", "master", sha1, sha2)

		stubStatusGit(t, func(dir string, args ...string) (string, error) {
			if sameDir(dir, plainDir) {
				return "", errors.New("plain bucket must not invoke git")
			}
			if len(args) == 0 {
				return "", errors.New("empty git command")
			}
			switch args[0] {
			case "fetch":
				return "", nil
			case "log":
				return sha2 + "\n", nil
			}
			return "", errors.New("unexpected git command")
		})

		out, errOut, code := runCLI(t, "--config", cfg, "status")
		if code != 0 {
			t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, errOut)
		}
		calls := readFakeCalls(t, logPath)
		if len(calls) != 1 || calls[0] != "scoop update" {
			t.Fatalf("calls = %v, want [scoop update]", calls)
		}
		if strings.Contains(errOut, "WARN") {
			t.Errorf("unexpected warning: %s", errOut)
		}
		if !strings.Contains(out, "app") || !strings.Contains(out, "2.0") {
			t.Errorf("output missing local manifest status:\n%s", out)
		}
	})
}

func TestStatusRemoteFailureKeepsOutdatedWithoutUpdate(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	scoopDir := filepath.Join(root, "apps", "scoop", "current")
	mainDir := filepath.Join(root, "buckets", "main")
	writeStatusRepo(t, scoopDir, "ref: refs/heads/master", "master", sha1, sha2)
	writeStatusRepo(t, mainDir, "ref: refs/heads/master", "master", sha1, sha1)
	writeStatusApp(t, root, "app", "1.0", "2.0", "main")

	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("empty git command")
		}
		switch dir {
		case scoopDir:
			switch args[0] {
			case "fetch":
				return "", nil
			case "log":
				return sha2 + "\n", nil
			}
		case mainDir:
			if args[0] == "fetch" {
				return "fatal: Authentication failed", errors.New("exit status 128")
			}
		}
		return "", errors.New("unexpected git command")
	})

	out, errOut, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, errOut)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("calls = %v, want none when remote check is incomplete", calls)
	}
	if !strings.Contains(out, "Scoop out of date") {
		t.Errorf("confirmed outdated info was not preserved:\n%s", out)
	}
	if !strings.Contains(out, "app") || !strings.Contains(out, "2.0") {
		t.Errorf("local results missing:\n%s", out)
	}
	if !strings.Contains(errOut, "bucket main fetch 失败") {
		t.Errorf("missing diagnostic for unchecked repo:\n%s", errOut)
	}
}

func TestStatusJSONLocalOfflineNoAutoUpdate(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha2)
	writeStatusRepo(t, filepath.Join(root, "buckets", "main"), "ref: refs/heads/master", "master", sha1, sha2)
	writeStatusApp(t, root, "app", "1.0", "2.0", "main")

	var fetches atomic.Int32
	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("empty git command")
		}
		switch args[0] {
		case "fetch":
			fetches.Add(1)
			return "", nil
		case "log":
			return sha2 + "\n", nil
		}
		return "", errors.New("unexpected git command")
	})

	out, errOut, code := runCLI(t, "--config", cfg, "status", "--json")
	if code != 0 {
		t.Fatalf("json status code=%d stdout=%s stderr=%s", code, out, errOut)
	}
	var payload struct {
		Remote struct {
			Checked       bool `json:"checked"`
			ScoopOutdated bool `json:"scoopOutdated"`
		} `json:"remote"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if !payload.Remote.Checked || !payload.Remote.ScoopOutdated {
		t.Errorf("remote = %+v", payload.Remote)
	}
	if fetches.Load() != 2 {
		t.Fatalf("json fetches = %d, want 2", fetches.Load())
	}

	for _, flag := range []string{"--local", "--offline"} {
		out, errOut, code := runCLI(t, "--config", cfg, "status", flag)
		if code != 0 {
			t.Fatalf("%s code=%d stdout=%s stderr=%s", flag, code, out, errOut)
		}
		if !strings.Contains(out, "app") || !strings.Contains(out, "2.0") {
			t.Errorf("%s output missing local status:\n%s", flag, out)
		}
		if fetches.Load() != 2 {
			t.Errorf("%s ran git fetch: total fetches = %d", flag, fetches.Load())
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("calls = %v, want no scoop update for json/local/offline", calls)
	}
}

func TestStatusInspectRepoDiagnostics(t *testing.T) {
	plain := t.TempDir()
	if res := inspectRepo("bucket plain", plain); res.needsUpdate || res.errMsg != "" {
		t.Errorf("plain dir = %+v, want skipped without error", res)
	}

	if res := inspectRepo("Scoop", plain); res.needsUpdate || res.errMsg == "" {
		t.Errorf("Scoop without git metadata should report unknown: %+v", res)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if res := inspectRepo("Scoop", missing); res.needsUpdate || !strings.Contains(res.errMsg, "Scoop check 失败") || !strings.Contains(res.errMsg, "目录不存在") {
		t.Errorf("missing dir = %+v, want diagnostic", res)
	}

	notDir := filepath.Join(t.TempDir(), "file")
	writeCLIFile(t, notDir, "x")
	if res := inspectRepo("bucket file", notDir); res.needsUpdate || !strings.Contains(res.errMsg, "不是目录") {
		t.Errorf("file path = %+v, want diagnostic", res)
	}

	origStat := statusStat
	t.Cleanup(func() { statusStat = origStat })
	statusStat = func(path string) (os.FileInfo, error) {
		if strings.HasSuffix(filepath.ToSlash(path), "/.git") {
			return nil, fs.ErrPermission
		}
		return origStat(path)
	}
	restricted := t.TempDir()
	if res := inspectRepo("bucket restricted", restricted); res.needsUpdate || !strings.Contains(res.errMsg, "无法访问") {
		t.Errorf("permission failure = %+v, want diagnostic", res)
	}
}

func TestStatusCommitHashValidation(t *testing.T) {
	sha1 := strings.Repeat("a", 40)
	sha256 := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name string
		out  string
		want string
	}{
		{"valid_sha1", sha1 + "\n", sha1},
		{"valid_sha256", sha256 + "\r\n", sha256},
		{"warning_before_hash", "warning: something\n" + sha1 + "\n", sha1},
		{"warning_only", "warning: refname 'origin/master' is ambiguous.\n", ""},
		{"empty", "\n", ""},
		{"short", "abc123 update\n", ""},
		{"non_hex", strings.Repeat("g", 40) + "\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstCommitHash(tc.out); got != tc.want {
				t.Errorf("firstCommitHash(%q) = %q, want %q", tc.out, got, tc.want)
			}
		})
	}
}

func TestStatusAutoUpdateUsesConfiguredRootForChild(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	t.Setenv("SCOOP", other)
	t.Setenv("SPCLI_FAKE_EXPECT_ROOT", root)
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha2)
	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("empty git command")
		}
		switch args[0] {
		case "fetch":
			return "", nil
		case "log":
			return sha2 + "\n", nil
		}
		return "", errors.New("unexpected git command")
	})

	out, errOut, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, errOut)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 1 || calls[0] != "scoop update" {
		t.Fatalf("calls = %v, want [scoop update]", calls)
	}

	if strings.Contains(errOut, "WARN") || !strings.Contains(out, "已更新") {
		t.Fatalf("child process did not see the configured root: %s %s", out, errOut)
	}
	if got := os.Getenv("SCOOP"); got != other {
		t.Errorf("process SCOOP = %q, want unchanged %q", got, other)
	}
}

func TestStatusLongSListOutdatedAndInfo(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "nested", "test-\u017f.json"), `{"version":"2.0"}`)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "deprecated", "test-\u017f.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "test-s", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "test-s", "1.0", "scoop-install.json"), `{"bucket":"main"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--local", "--json")
	if code != 0 {
		t.Fatalf("status --local code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var statusPayload struct {
		Apps []struct {
			Name          string `json:"name"`
			LatestVersion string `json:"latestVersion"`
			Outdated      bool   `json:"outdated"`
			Removed       bool   `json:"removed"`
			Deprecated    bool   `json:"deprecated"`
		} `json:"apps"`
	}
	if err := json.Unmarshal([]byte(stdout), &statusPayload); err != nil {
		t.Fatalf("status json: %v\n%s", err, stdout)
	}
	found := false
	for _, app := range statusPayload.Apps {
		if app.Name != "test-s" {
			continue
		}
		found = true
		if !app.Outdated || app.Removed || app.LatestVersion != "2.0" || !app.Deprecated {
			t.Errorf("status app = %+v", app)
		}
	}
	if !found {
		t.Fatalf("status output missing test-s:\n%s", stdout)
	}

	stdout, stderr, code = runCLI(t, "--config", cfg, "list", "--outdated", "--json")
	if code != 0 {
		t.Fatalf("list --outdated code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var rows []listRow
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("list json: %v\n%s", err, stdout)
	}
	if len(rows) != 1 || rows[0].Name != "test-s" || !rows[0].Outdated || rows[0].LatestVersion != "2.0" || !rows[0].Deprecated {
		t.Errorf("list --outdated rows = %+v", rows)
	}

	stdout, stderr, code = runCLI(t, "--config", cfg, "info", "test-s", "--json")
	if code != 0 {
		t.Fatalf("info code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var info scoop.InfoResult
	if err := json.Unmarshal([]byte(stdout), &info); err != nil {
		t.Fatalf("info json: %v\n%s", err, stdout)
	}
	if info.ManifestStatus != "ok" || info.ManifestVersion != "2.0" || !info.Deprecated || !info.Installed {
		t.Errorf("info = %+v", info)
	}
}

func sameDir(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func TestStatusPartialFetchUpdatesOnlyCleanBuckets(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	old, next := strings.Repeat("1", 40), strings.Repeat("2", 40)
	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/main", "main", old, old)
	for _, name := range []string{"private", "main", "dirty", "diverged"} {
		writeStatusRepo(t, filepath.Join(root, "buckets", name), "ref: refs/heads/main", "main", old, next)
	}
	writeStatusApp(t, root, "app", "1.0", "2.0", "main")
	var merges []string
	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		name := filepath.Base(dir)
		switch args[0] {
		case "fetch":
			if name == "private" {
				return "fatal: Authentication failed", errors.New("exit status 128")
			}
			return "", nil
		case "log":
			return next, nil
		case "status":
			if name == "dirty" {
				return " M bucket/app.json", nil
			}
			return "", nil
		case "merge":
			merges = append(merges, name)
			if name == "diverged" {
				return "secret path", errors.New("exit status 128")
			}
			if name != "main" || strings.Join(args, " ") != "merge --ff-only --no-autostash --no-overwrite-ignore refs/remotes/origin/main" {
				return "", errors.New("unexpected merge")
			}
			return "", os.WriteFile(filepath.Join(dir, "bucket", "app.json"), []byte(`{"version":"3.0"}`), 0600)
		}
		return "", errors.New("unexpected git command")
	})

	out, stderr, code := runCLI(t, "--config", cfg, "status", "--json")
	if code != 0 || !strings.Contains(out, "2.0") || len(merges) > 0 {
		t.Fatalf("json code=%d stdout=%s stderr=%s merges=%v", code, out, stderr, merges)
	}
	out, stderr, code = runCLI(t, "--config", cfg, "status")
	if code != 0 || !strings.Contains(out, "3.0") || strings.Contains(out, "2.0") ||
		!strings.Contains(out, "bucket main 已更新") || strings.Contains(out, "Everything is ok") {
		t.Fatalf("status code=%d stdout=%s stderr=%s", code, out, stderr)
	}
	if strings.Join(merges, ",") != "diverged,main" || len(readFakeCalls(t, logPath)) != 0 {
		t.Fatalf("unexpected syncs: %v, tools=%v", merges, readFakeCalls(t, logPath))
	}
	for _, want := range []string{"bucket private", "bucket dirty", "bucket diverged"} {
		if !strings.Contains(stderr, want) || strings.Contains(stderr, "secret path") {
			t.Fatalf("expected safe diagnostic for %s, got %s", want, stderr)
		}
	}
}

func TestUpdateShowsFreshStatusWithoutSecondFetch(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	t.Setenv("SCOOP", t.TempDir())
	t.Setenv("SPCLI_FAKE_EXPECT_ROOT", root)
	t.Setenv("SPCLI_FAKE_UPDATE_ROOT", root)
	writeStatusApp(t, root, "app", "1.0", "2.0", "main")
	out, stderr, code := runCLI(t, "--config", cfg, "update")
	if code != 0 || !strings.Contains(out, "3.0") || strings.Contains(out, "2.0") {
		t.Fatalf("update code=%d stdout=%s stderr=%s", code, out, stderr)
	}
	var updates []string
	for _, call := range readFakeCalls(t, logPath) {
		if strings.HasPrefix(call, "git ") || strings.HasPrefix(call, "scoop update") || strings.HasPrefix(call, "scoop status") {
			updates = append(updates, call)
		}
	}
	if strings.Join(updates, ",") != "scoop update" {
		t.Fatalf("unexpected update calls: %v", updates)
	}
}
