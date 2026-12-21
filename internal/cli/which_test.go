package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func copyTestBinary(t *testing.T, dst string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestWhichNativeResolvesShimWithoutExecutingTarget(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	fixtureDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	target := filepath.Join(fixtureDir, "target 中文"+ext)
	copyTestBinary(t, target)
	shims := filepath.Join(root, "shims")
	writeCLIFile(t, filepath.Join(shims, "foo.exe"), "shim")
	writeCLIFile(t, filepath.Join(shims, "foo.shim"), "path = \""+target+"\"\n")

	t.Setenv("PATH", shims+string(os.PathListSeparator)+os.Getenv("PATH"))
	stdout, stderr, code := runCLI(t, "--config", cfg, "which", "foo")
	if code != 0 {
		t.Fatalf("code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stdout != target+"\n" {
		t.Errorf("stdout = %q, want %q", stdout, target+"\n")
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("which spawned processes (including target): %v", calls)
	}

	stdout, stderr, code = runCLI(t, "--config", cfg, "which", "foo", "--json")
	if code != 0 {
		t.Fatalf("json code = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	var payload struct {
		Command string `json:"command"`
		Path    string `json:"path"`
		Shim    string `json:"shim"`
		Kind    string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if payload.Command != "foo" || payload.Path != target || payload.Shim != filepath.Join(shims, "foo.shim") || payload.Kind != "shim" {
		t.Errorf("payload = %+v", payload)
	}
}

func TestWhichNativeFailures(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	shims := filepath.Join(root, "shims")
	writeCLIFile(t, filepath.Join(shims, "broken.exe"), "shim")
	writeCLIFile(t, filepath.Join(shims, "broken.shim"), "path = \""+filepath.Join(t.TempDir(), "missing.exe")+"\"\n")
	t.Setenv("PATH", shims)

	stdout, stderr, code := runCLI(t, "--config", cfg, "which", "absent")
	if code != 2 || stdout != "" || stderr == "" {
		t.Errorf("absent: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, "--config", cfg, "which", "broken")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "shim") {
		t.Errorf("broken: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, args := range [][]string{{"which"}, {"which", "a", "b"}} {
		stdout, _, code = runCLI(t, append([]string{"--config", cfg}, args...)...)
		if code != 2 || stdout != "" {
			t.Errorf("%v: code=%d stdout=%q", args, code, stdout)
		}
	}
}

func TestWhichOfficialForwardsSpecialArgsAndExitCode(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)

	_, _, code := runCLI(t, "--config", cfg, "which", "--official", "--", "-weird name")
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	calls := readFakeCalls(t, logPath)
	if len(calls) != 1 || calls[0] != "scoop which -weird name" {
		t.Fatalf("calls = %v", calls)
	}
	argv := readFakeArgvCalls(t, logPath)
	if len(argv) != 1 || argv[0].Tool != "scoop" || !slices.Equal(argv[0].Args, []string{"which", "-weird name"}) {
		t.Fatalf("argv calls = %+v, want exact boundaries for -weird name", argv)
	}

	for _, arg := range []string{"two words", `semi;colon & pipe|`, `spaced "quote"`} {
		_, _, code := runCLI(t, "--config", cfg, "which", "--official", "--", arg)
		if code != 0 {
			t.Fatalf("which --official %q: code=%d", arg, code)
		}
	}
	argv = readFakeArgvCalls(t, logPath)
	special := []string{"-weird name", "two words", `semi;colon & pipe|`, `spaced "quote"`}
	if len(argv) != len(special) {
		t.Fatalf("argv calls = %+v, want %d", argv, len(special))
	}
	for i, arg := range special {
		if argv[i].Tool != "scoop" || !slices.Equal(argv[i].Args, []string{"which", arg}) {
			t.Errorf("argv call %d = %+v, want exact boundaries for %q", i, argv[i], arg)
		}
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "7")
	_, _, code = runCLI(t, "--config", cfg, "which", "--official", "nu")
	if code != 7 {
		t.Errorf("official exit code = %d, want 7", code)
	}

	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "0")
	before := len(readFakeCalls(t, logPath))
	stdout, _, code := runCLI(t, "--config", cfg, "which", "--official", "--json", "nu")
	if code != 2 || stdout != "" {
		t.Errorf("official --json: code=%d stdout=%q", code, stdout)
	}
	if after := len(readFakeCalls(t, logPath)); after != before {
		t.Errorf("official --json launched scoop: %v", readFakeCalls(t, logPath)[before:])
	}
}
