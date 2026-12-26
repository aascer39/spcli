package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBucketListNativeJSONAndNoRemoteCommands(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	plainDir := filepath.Join(root, "buckets", "plain")
	writeCLIFile(t, filepath.Join(plainDir, "bucket", "a.json"), `{"version":"1"}`)
	writeCLIFile(t, filepath.Join(plainDir, "bucket", "nested", "b.json"), `{"version":"1"}`)
	writeCLIFile(t, filepath.Join(plainDir, "bucket", "deprecated", "old.json"), `{"version":"1"}`)

	mainDir := filepath.Join(root, "buckets", "main")
	writeCLIFile(t, filepath.Join(mainDir, ".git", "config"), "[core]\n")
	writeCLIFile(t, filepath.Join(mainDir, "bucket", "x.json"), `{"version":"1"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "bucket", "list", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	var rows []struct {
		Name           string `json:"name"`
		Source         string `json:"source"`
		Updated        string `json:"updated"`
		Manifests      int    `json:"manifests"`
		Git            bool   `json:"git"`
		Path           string `json:"path"`
		SourceUnknown  bool   `json:"sourceUnknown"`
		UpdatedUnknown bool   `json:"updatedUnknown"`
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if len(rows) != 2 || rows[0].Name != "main" || rows[1].Name != "plain" {
		t.Fatalf("rows = %+v, want [main plain]", rows)
	}
	m := rows[0]
	if !m.Git || !m.SourceUnknown || !m.UpdatedUnknown || m.Manifests != 1 || m.Path != mainDir {
		t.Errorf("main row = %+v", m)
	}
	p := rows[1]
	if p.Git || p.SourceUnknown || p.UpdatedUnknown || p.Manifests != 2 || p.Source != plainDir || p.Updated == "" {
		t.Errorf("plain row = %+v", p)
	}

	calls := readFakeCalls(t, logPath)
	if len(calls) != 2 || calls[0] != "git config remote.origin.url" || calls[1] != "git log --format=%aI -n 1" {
		t.Errorf("calls = %v, want only local git config/log", calls)
	}
	for _, c := range calls {
		for _, forbidden := range []string{"fetch", "pull", "scoop", "update"} {
			if strings.Contains(c, forbidden) {
				t.Errorf("unexpected call %q (contains %q)", c, forbidden)
			}
		}
	}
}

func TestBucketListTextAndEmpty(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "x.json"), `{"version":"1"}`)
	writeCLIFile(t, filepath.Join(root, "buckets", "gitmain", ".git", "config"), "[core]\n")
	writeCLIFile(t, filepath.Join(root, "buckets", "gitmain", "bucket", "y.json"), `{"version":"1"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "bucket", "list")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, want := range []string{"Name", "Source", "Updated", "Manifests", "main", "unknown"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("text output missing %q:\n%s", want, stdout)
		}
	}

	emptyRoot := t.TempDir()
	emptyCfg := setupCLIEnv(t, emptyRoot)
	if err := os.MkdirAll(filepath.Join(emptyRoot, "buckets"), 0o755); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runCLI(t, "--config", emptyCfg, "bucket", "list", "--json")
	if code != 0 {
		t.Fatalf("empty code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	if strings.TrimSpace(stdout) != "[]" {
		t.Errorf("empty JSON = %q, want []", stdout)
	}
}

func TestBucketListUnreadableFails(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(root, "buckets"), "not a directory")

	stdout, stderr, code := runCLI(t, "--config", cfg, "bucket", "list", "--json")
	if code != 5 {
		t.Fatalf("code = %d, want 5 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if stdout != "" || stderr == "" {
		t.Errorf("stdout=%q stderr=%q, want empty stdout and diagnostic stderr", stdout, stderr)
	}
}

func TestBucketListOfficialForwardsAndRejectsJSON(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	_, _, code := runCLI(t, "--config", cfg, "bucket", "list", "--official")
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop bucket list" {
		t.Fatalf("calls = %v, want [scoop bucket list]", calls)
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "7")
	_, _, code = runCLI(t, "--config", cfg, "bucket", "list", "--official")
	if code != 7 {
		t.Errorf("official exit code = %d, want 7", code)
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "0")
	before := len(readFakeCalls(t, logPath))
	stdout, _, code := runCLI(t, "--config", cfg, "bucket", "list", "--official", "--json")
	if code != 2 || stdout != "" {
		t.Errorf("official --json: code=%d stdout=%q, want 2/empty", code, stdout)
	}
	if after := len(readFakeCalls(t, logPath)); after != before {
		t.Errorf("official --json launched scoop: %v", readFakeCalls(t, logPath)[before:])
	}
}

func TestBucketListVerboseTimings(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	writeCLIFile(t, filepath.Join(root, "buckets", "main", "bucket", "demo.json"), "{}")
	out, stderr, code := runCLI(t, "--config", cfg, "bucket", "list", "--verbose", "--json")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(stderr, "bucket list: total=") ||
		!strings.Contains(stderr, "main: manifests=") || !strings.Contains(stderr, "metadata=") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, stderr)
	}
}
