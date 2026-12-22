package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aascer39/spcli/internal/scoop"
)

func TestGitRefSHA(t *testing.T) {
	gitDir := filepath.Join(t.TempDir(), ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	loose := "1111111111111111111111111111111111111111"
	packed := "2222222222222222222222222222222222222222"
	if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", "master"), []byte(loose+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packedContent := "# pack-refs with: peeled\n" + packed + " refs/remotes/origin/master\n"
	if err := os.WriteFile(filepath.Join(gitDir, "packed-refs"), []byte(packedContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := scoop.GitRefSHA(gitDir, "refs/heads/master"); got != loose {
		t.Errorf("loose ref = %q, want %q", got, loose)
	}
	if got := scoop.GitRefSHA(gitDir, "refs/remotes/origin/master"); got != packed {
		t.Errorf("packed ref = %q, want %q", got, packed)
	}
	if got := scoop.GitRefSHA(gitDir, "refs/heads/missing"); got != "" {
		t.Errorf("missing ref = %q, want empty", got)
	}
}

func stubStatusGit(t *testing.T, fn func(dir string, args ...string) (string, error)) {
	t.Helper()
	oldGit := statusGit
	oldDelay := statusRetryDelay
	statusGit = fn
	statusRetryDelay = 0
	t.Cleanup(func() {
		statusGit = oldGit
		statusRetryDelay = oldDelay
	})
}

func setStatusScoopRoot(t *testing.T, root string) {
	t.Helper()
	old := st
	st = appState{sc: &scoop.Scoop{Root: root}}
	t.Cleanup(func() { st = old })
}

func writeStatusRepo(t *testing.T, dir, head, branch, headSHA, remoteSHA string) {
	t.Helper()
	writeCLIFile(t, filepath.Join(dir, ".git", "HEAD"), head+"\n")
	if branch != "" {
		writeCLIFile(t, filepath.Join(dir, ".git", "refs", "heads", branch), headSHA+"\n")
		writeCLIFile(t, filepath.Join(dir, ".git", "refs", "remotes", "origin", branch), remoteSHA+"\n")
	}
}

func TestStatusFetchRetriesTransientOnceAndRecovers(t *testing.T) {
	root := t.TempDir()
	sha := strings.Repeat("1", 40)
	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha, sha)
	setStatusScoopRoot(t, root)

	fetchCalls := 0
	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 || args[0] != "fetch" {
			return "", errors.New("unexpected git command")
		}
		fetchCalls++
		if fetchCalls == 1 {
			return "fatal: unable to access 'https://user:secret@example.com/repo.git/': The requested URL returned error: 503", errors.New("exit status 128")
		}
		return "", nil
	})

	scoopOutdated, bucketOutdated, errs := checkRemoteUpdates()
	if scoopOutdated || bucketOutdated || len(errs) != 0 {
		t.Fatalf("recovered fetch = outdated(%v,%v) errs=%v", scoopOutdated, bucketOutdated, errs)
	}
	if fetchCalls != 2 {
		t.Fatalf("fetch calls = %d, want 2", fetchCalls)
	}
}

func TestStatusFetchFailureClassification(t *testing.T) {
	const retried = "网络临时故障（已重试一次）"
	for _, tc := range []struct {
		name     string
		output   string
		category string
		calls    int
	}{
		{
			name:     "missing_origin",
			output:   "fatal: 'origin' does not appear to be a git repository\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.",
			category: "请检查 origin 配置",
			calls:    1,
		},
		{
			name:     "no_such_remote",
			output:   "error: No such remote 'origin'",
			category: "请检查 origin 配置",
			calls:    1,
		},
		{
			name:     "auth",
			output:   "fatal: Authentication failed for 'https://user:secret@example.com/private.git/'",
			category: "认证失败",
			calls:    1,
		},
		{
			name:     "local",
			output:   "fatal: not a git repository (or any of the parent directories): .git",
			category: "本地仓库错误",
			calls:    1,
		},
		{
			name:     "unknown_no_false_transient",
			output:   "fatal: server replied status 503 and error 503; try again later at https://example.com/timeout/repo.git",
			category: "未知错误",
			calls:    1,
		},
		{
			name:     "unknown",
			output:   "fatal: unexpected failure in C:\\Users\\secret\\repo",
			category: "未知错误",
			calls:    1,
		},
		{
			name:     "http_503_exhausted",
			output:   "fatal: unable to access 'https://user:secret@example.com/repo.git/': The requested URL returned error: 503",
			category: retried,
			calls:    2,
		},
		{
			name:     "curl_28",
			output:   "fatal: unable to access 'https://example.com/r.git/': Failed to connect to example.com port 443 after 21000 ms: curl 28 Operation timed out",
			category: retried,
			calls:    2,
		},
		{
			name:     "curl_56_reset",
			output:   "error: RPC failed; curl 56 Recv failure: Connection was reset",
			category: retried,
			calls:    2,
		},
		{
			name:     "http2_stream_reset",
			output:   "fatal: unable to access 'https://example.com/r.git/': HTTP/2 stream 1 was not closed cleanly: INTERNAL_ERROR (err 2); stream reset",
			category: retried,
			calls:    2,
		},
		{
			name:     "early_eof",
			output:   "fatal: early EOF",
			category: retried,
			calls:    2,
		},
		{
			name:     "timed_out",
			output:   "fatal: unable to access 'https://example.com/r.git/': Operation timed out after 1000 milliseconds",
			category: retried,
			calls:    2,
		},
		{
			name:     "connection_reset",
			output:   "fatal: unable to access 'https://example.com/r.git/': Recv failure: Connection reset by peer",
			category: retried,
			calls:    2,
		},
		{
			name:     "could_not_resolve_host",
			output:   "fatal: unable to access 'https://example.com/r.git/': Could not resolve host: example.com",
			category: retried,
			calls:    2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			sha := strings.Repeat("1", 40)
			writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha, sha)
			setStatusScoopRoot(t, root)

			fetchCalls := 0
			stubStatusGit(t, func(dir string, args ...string) (string, error) {
				if len(args) == 0 || args[0] != "fetch" {
					return "", errors.New("unexpected git command")
				}
				fetchCalls++
				return tc.output, errors.New("exit status 128")
			})

			scoopOutdated, bucketOutdated, errs := checkRemoteUpdates()
			if scoopOutdated || bucketOutdated {
				t.Fatalf("failed fetch reported outdated(%v,%v)", scoopOutdated, bucketOutdated)
			}
			if len(errs) != 1 {
				t.Fatalf("errs=%v, want one error", errs)
			}
			if fetchCalls != tc.calls {
				t.Fatalf("fetch calls = %d, want %d", fetchCalls, tc.calls)
			}
			if !strings.Contains(errs[0], "Scoop fetch 失败：") || !strings.Contains(errs[0], tc.category) {
				t.Errorf("error = %q, want repo/operation/category %q", errs[0], tc.category)
			}
			lower := strings.ToLower(errs[0])
			for _, secret := range []string{
				"http", "example.com", "secret", "c:\\", "fatal", "timed out", "not a git repository",
				"authentication failed", "does not appear", "no such remote", "could not read",
				"try again", "503", "early eof", "connection reset", "curl",
			} {
				if strings.Contains(lower, secret) {
					t.Errorf("error leaked raw detail %q: %s", secret, errs[0])
				}
			}
		})
	}
}

func TestStatusAutoUpdatesOutdatedBuckets(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha1)
	writeStatusRepo(t, filepath.Join(root, "buckets", "main"), "ref: refs/heads/master", "master", sha1, sha2)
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

	// JSON mode stays side-effect free and only reports the outdated flag.
	stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--json")
	if code != 0 {
		t.Fatalf("json code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("json status spawned subprocesses: %v", calls)
	}
	var payload struct {
		Remote struct {
			BucketsOutdated bool `json:"bucketsOutdated"`
		} `json:"remote"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if !payload.Remote.BucketsOutdated {
		t.Errorf("remote = %+v, want bucketsOutdated", payload.Remote)
	}

	// Human mode updates Scoop/buckets directly instead of warning.
	humanOut, humanErr, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("human code = %d, stdout=%s stderr=%s", code, humanOut, humanErr)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop update" {
		t.Fatalf("calls = %v, want [scoop update]", calls)
	}
	if !strings.Contains(humanOut, "已更新") {
		t.Errorf("stdout missing update confirmation:\n%s", humanOut)
	}
	if strings.Contains(humanOut+humanErr, "out of date") || strings.Contains(humanOut+humanErr, "WARN") {
		t.Errorf("output still warns instead of updating:\nstdout=%s\nstderr=%s", humanOut, humanErr)
	}
}

func TestStatusAutoUpdateFailureFallsBackToWarning(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "7")
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	writeStatusRepo(t, filepath.Join(root, "apps", "scoop", "current"), "ref: refs/heads/master", "master", sha1, sha1)
	writeStatusRepo(t, filepath.Join(root, "buckets", "main"), "ref: refs/heads/master", "master", sha1, sha2)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "app.json"), `{"version":"2.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "app", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeCLIFile(t, filepath.Join(root, "apps", "app", "1.0", "scoop-install.json"), `{"bucket":"main"}`)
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

	humanOut, humanErr, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("human code = %d, stdout=%s stderr=%s", code, humanOut, humanErr)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 1 || calls[0] != "scoop update" {
		t.Fatalf("calls = %v, want exactly one scoop update without retry", calls)
	}
	if !strings.Contains(humanErr, "自动 scoop update 失败") {
		t.Errorf("stderr missing auto update failure:\n%s", humanErr)
	}
	if !strings.Contains(humanOut, "out of date") {
		t.Errorf("stdout missing fallback warning:\n%s", humanOut)
	}
	if !strings.Contains(humanOut, "2.0") {
		t.Errorf("stdout missing local status from existing manifest:\n%s", humanOut)
	}
}

func TestStatusMixedReposDeterministicSafeErrors(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)

	scoopDir := filepath.Join(root, "apps", "scoop", "current")
	writeStatusRepo(t, scoopDir, "ref: refs/heads/master", "master", sha1, sha2)
	alphaDir := filepath.Join(root, "buckets", "alpha")
	writeStatusRepo(t, alphaDir, "ref: refs/heads/master", "master", sha1, sha1)
	betaDir := filepath.Join(root, "buckets", "beta")
	writeStatusRepo(t, betaDir, "ref: refs/heads/master", "master", sha1, sha1)
	gammaDir := filepath.Join(root, "buckets", "gamma")
	writeStatusRepo(t, gammaDir, sha1, "", "", "")
	zetaDir := filepath.Join(root, "buckets", "zeta")
	writeStatusRepo(t, zetaDir, "ref: refs/heads/master", "master", sha1, sha2)

	var mu sync.Mutex
	counts := map[string]int{}
	stubStatusGit(t, func(dir string, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("empty git command")
		}
		mu.Lock()
		counts[dir+" "+args[0]]++
		mu.Unlock()
		switch dir {
		case scoopDir:
			switch args[0] {
			case "fetch":
				return "", nil
			case "log":
				return sha2 + "\n", nil
			}
		case alphaDir:
			if args[0] == "fetch" {
				return "", nil
			}
		case betaDir:
			if args[0] == "fetch" {
				return "fatal: Authentication failed for 'https://user:secret@example.com/private.git/'", errors.New("exit status 128")
			}
		case gammaDir:
			if args[0] == "fetch" {
				return "", nil
			}
		case zetaDir:
			switch args[0] {
			case "fetch":
				return "", nil
			case "log":
				return "fatal: bad revision 'HEAD..origin/master' at C:\\Users\\secret\\zeta", errors.New("exit status 128")
			}
		}
		return "", errors.New("unexpected git command")
	})

	wantParts := []struct {
		repo string
		op   string
		cat  string
	}{
		{"bucket beta", "fetch", "认证失败"},
		{"bucket gamma", "branch", "detached HEAD"},
		{"bucket zeta", "compare", "无法比较远程分支"},
	}

	stdout, stderr, code := runCLI(t, "--config", cfg, "status", "--json")
	if code != 0 {
		t.Fatalf("json code = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload struct {
		Remote struct {
			Checked         bool   `json:"checked"`
			ScoopOutdated   bool   `json:"scoopOutdated"`
			BucketsOutdated bool   `json:"bucketsOutdated"`
			NetworkFailure  bool   `json:"networkFailure"`
			Error           string `json:"error"`
		} `json:"remote"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if !payload.Remote.Checked || !payload.Remote.ScoopOutdated || payload.Remote.BucketsOutdated || !payload.Remote.NetworkFailure {
		t.Errorf("remote = %+v", payload.Remote)
	}
	jsonLines := strings.Split(payload.Remote.Error, "\n")
	if len(jsonLines) != len(wantParts) {
		t.Fatalf("remote.error lines = %q, want %d", payload.Remote.Error, len(wantParts))
	}
	for i, want := range wantParts {
		if !strings.Contains(jsonLines[i], want.repo+" "+want.op+" 失败：") || !strings.Contains(jsonLines[i], want.cat) {
			t.Errorf("remote.error[%d] = %q, want %s/%s/%s", i, jsonLines[i], want.repo, want.op, want.cat)
		}
	}
	mu.Lock()
	betaCalls := counts[betaDir+" fetch"]
	mu.Unlock()
	if betaCalls != 1 {
		t.Fatalf("beta fetch calls = %d, want 1 (no retry for auth)", betaCalls)
	}

	humanOut, humanErr, code := runCLI(t, "--config", cfg, "status")
	if code != 0 {
		t.Fatalf("text code = %d, stdout=%s stderr=%s", code, humanOut, humanErr)
	}
	if strings.Contains(strings.ToLower(humanOut), "up to date") {
		t.Errorf("text output falsely reported up to date:\n%s", humanOut)
	}
	if got := strings.Count(humanErr, "WARN"); got != len(wantParts) {
		t.Errorf("WARN lines = %d, want %d\n%s", got, len(wantParts), humanErr)
	}
	last := -1
	for i, want := range wantParts {
		marker := want.repo + " " + want.op + " 失败："
		idx := strings.Index(humanErr, marker)
		if idx < 0 || !strings.Contains(humanErr[idx:], want.cat) {
			t.Errorf("stderr missing %s/%s: %s", want.repo, want.op, humanErr)
		}
		if idx <= last {
			t.Errorf("stderr error %d (%s) out of deterministic order:\n%s", i, marker, humanErr)
		}
		last = idx
	}
	mu.Lock()
	betaCalls = counts[betaDir+" fetch"]
	mu.Unlock()
	if betaCalls != 2 {
		t.Fatalf("beta fetch calls after two runs = %d, want 2 (one per run)", betaCalls)
	}

	combined := strings.ToLower(stdout + stderr + humanOut + humanErr)
	for _, secret := range []string{"http", "example.com", "secret", "c:\\", "fatal", "bad revision", root, ".git"} {
		if strings.Contains(combined, strings.ToLower(secret)) {
			t.Errorf("output leaked raw detail %q:\n%s", secret, combined)
		}
	}
}
