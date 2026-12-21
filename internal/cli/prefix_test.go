package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPrefixNativeOutputsSinglePathWithoutSubprocess(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	app := "中文 应用"
	current := filepath.Join(root, "apps", app, "current")
	writeCLIFile(t, filepath.Join(current, "scoop-manifest.json"), `{"version":"1.0"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "prefix", app)
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stdout != current+"\n" {
		t.Errorf("stdout = %q, want %q", stdout, current+"\n")
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("prefix spawned subprocesses: %v", calls)
	}
}

func TestPrefixNativeGlobalAndMissing(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)

	globalCurrent := filepath.Join(global, "apps", "gapp", "current")
	writeCLIFile(t, filepath.Join(globalCurrent, "scoop-manifest.json"), `{"version":"2.0"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "prefix", "gapp")
	if code != 0 || stdout != globalCurrent+"\n" || stderr != "" {
		t.Fatalf("global prefix: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	stdout, stderr, code = runCLI(t, "--config", cfg, "prefix", "missing")
	if code == 0 {
		t.Fatalf("missing app should fail, stdout=%q", stdout)
	}
	if stdout != "" {
		t.Errorf("missing app wrote guessed path to stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "missing") {
		t.Errorf("stderr = %q, want diagnostic mentioning app", stderr)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("prefix spawned subprocesses: %v", calls)
	}
}

func TestPrefixJSON(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)

	current := filepath.Join(root, "apps", "nu", "current")
	writeCLIFile(t, filepath.Join(current, "scoop-manifest.json"), `{"version":"1.0"}`)

	stdout, stderr, code := runCLI(t, "--config", cfg, "--json", "prefix", "nu")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	var payload struct {
		App    string `json:"app"`
		Path   string `json:"path"`
		Global bool   `json:"global"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if payload.App != "nu" || payload.Path != current || payload.Global {
		t.Errorf("payload = %+v, want app=nu path=%q global=false", payload, current)
	}
}

func TestPrefixOfficialForwardsArgsAndExitCode(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	stdout, stderr, code := runCLI(t, "--config", cfg, "prefix", "--official", "nu")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stdout != "" {
		t.Errorf("unexpected stdout: %q", stdout)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop prefix nu" {
		t.Fatalf("calls = %v, want [scoop prefix nu]", calls)
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "7")
	_, _, code = runCLI(t, "--config", cfg, "prefix", "--official", "nu")
	if code != 7 {
		t.Errorf("official exit code = %d, want 7", code)
	}
}

func TestPrefixOfficialForwardsSpecialArgsAsArgv(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	special := []string{"-weird name", "two words", `semi;colon & pipe|`, `spaced "quote"`}
	for _, arg := range special {
		stdout, stderr, code := runCLI(t, "--config", cfg, "prefix", "--official", "--", arg)
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("prefix --official %q: code=%d stdout=%q stderr=%q", arg, code, stdout, stderr)
		}
	}
	calls := readFakeArgvCalls(t, logPath)
	if len(calls) != len(special) {
		t.Fatalf("argv calls = %+v, want %d", calls, len(special))
	}
	for i, arg := range special {
		want := []string{"prefix", arg}
		if calls[i].Tool != "scoop" || !slices.Equal(calls[i].Args, want) {
			t.Errorf("call %d = %+v, want tool=scoop args=%q", i, calls[i], want)
		}
	}
}

func TestPrefixOfficialRejectsJSONBeforeLaunch(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	stdout, _, code := runCLI(t, "--config", cfg, "prefix", "--official", "--json", "nu")
	if code != 2 {
		t.Fatalf("code = %d, want 2 (stdout=%q)", code, stdout)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("official prefix with --json spawned: %v", calls)
	}
}

func TestPrefixUsageErrors(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)

	for _, args := range [][]string{
		{"prefix"},
		{"prefix", "a", "b"},
		{"prefix", `..\..\escape`},
	} {
		stdout, _, code := runCLI(t, append([]string{"--config", cfg}, args...)...)
		if code != 2 {
			t.Errorf("%v: code = %d, want 2", args, code)
		}
		if stdout != "" {
			t.Errorf("%v: stdout = %q, want empty", args, stdout)
		}
	}
}

func TestPrefixNoJunctionPortableConfig(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)

	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-1 * time.Hour)
	for version, mod := range map[string]time.Time{"1.0": older, "2.0": newer} {
		p := filepath.Join(root, "apps", "multi", version, "scoop-install.json")
		writeCLIFile(t, p, `{"bucket":"main"}`)
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	stdout, stderr, code := runCLI(t, "--config", cfg, "prefix", "multi")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	want := filepath.Join(root, "apps", "multi", "2.0") + "\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}
