package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("SPCLI_FAKE_ENABLE") == "1" {
		runFakeTool()
		return
	}
	os.Exit(m.Run())
}

func runFakeTool() {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0])))
	if logPath := os.Getenv("SPCLI_FAKE_LOG"); logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintln(f, strings.TrimSpace(base+" "+strings.Join(os.Args[1:], " ")))
			_ = f.Close()
		}
	}
	if argvLog := os.Getenv("SPCLI_FAKE_ARGV_LOG"); argvLog != "" {
		if f, err := os.OpenFile(argvLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			args := os.Args[1:]
			if args == nil {
				args = []string{}
			}
			entry, _ := json.Marshal(struct {
				Tool string   `json:"tool"`
				Args []string `json:"args"`
			}{Tool: base, Args: args})
			fmt.Fprintln(f, string(entry))
			_ = f.Close()
		}
	}
	if base == "scoop" && len(os.Args) == 2 && os.Args[1] == "update" {
		if root := os.Getenv("SPCLI_FAKE_EXPECT_ROOT"); root != "" && root != os.Getenv("SCOOP") {
			os.Exit(4)
		}
		if root := os.Getenv("SPCLI_FAKE_UPDATE_ROOT"); root != "" {
			if root != os.Getenv("SCOOP") {
				os.Exit(4)
			}
			path := filepath.Join(root, "buckets", "main", "bucket", "app.json")
			if err := os.WriteFile(path, []byte(`{"version":"3.0"}`), 0600); err != nil {
				os.Exit(5)
			}
		}
	}
	code := 0
	for _, key := range []string{"SPCLI_FAKE_EXIT_" + strings.ToUpper(base), "SPCLI_FAKE_EXIT"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				code = n
			}
			break
		}
	}
	os.Exit(code)
}

// installFakeTools copies the current test binary onto PATH as scoop and git.
// When invoked, the copies log their argv and exit with the configured code,
// giving tests a stand-in process that never touches real Scoop or git.
func installFakeTools(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	for _, name := range []string{"scoop", "git"} {
		dst := filepath.Join(binDir, name+ext)
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			if err := os.Chmod(dst, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	logPath := filepath.Join(t.TempDir(), "fake-calls.log")
	t.Setenv("PATH", binDir)
	t.Setenv("SPCLI_FAKE_UPDATE_ROOT", "")
	t.Setenv("SPCLI_FAKE_EXPECT_ROOT", "")
	t.Setenv("SPCLI_FAKE_ENABLE", "1")
	t.Setenv("SPCLI_FAKE_LOG", logPath)
	t.Setenv("SPCLI_FAKE_ARGV_LOG", logPath+".argv")
	t.Setenv("SPCLI_FAKE_EXIT", "0")
	t.Setenv("SPCLI_FAKE_EXIT_SCOOP", "")
	t.Setenv("SPCLI_FAKE_EXIT_GIT", "")
	return logPath
}

func readFakeCalls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

type fakeArgvCall struct {
	Tool string   `json:"tool"`
	Args []string `json:"args"`
}

func readFakeArgvCalls(t *testing.T, logPath string) []fakeArgvCall {
	t.Helper()
	data, err := os.ReadFile(logPath + ".argv")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var calls []fakeArgvCall
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var call fakeArgvCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatalf("invalid fake argv log line %q: %v", line, err)
		}
		calls = append(calls, call)
	}
	return calls
}

func setupCLIEnv(t *testing.T, root string) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SCOOP_GLOBAL", "")
	t.Setenv("ProgramData", t.TempDir())
	t.Setenv("SCOOP", "")
	t.Setenv("ROOT_PATH", "")
	t.Setenv("SCOOP_ROOT_PATH", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("https_proxy", "")
	t.Setenv("http_proxy", "")
	t.Setenv("all_proxy", "")
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	content := "[scoop]\nroot = " + strconv.Quote(root) + "\n[network]\nproxy = \"none\"\n[ui]\ncolor = \"never\"\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func writeCLIFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runCLI(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "stdout.txt")
	errPath := filepath.Join(dir, "stderr.txt")
	outF, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	errF, err := os.Create(errPath)
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	oldArgs := os.Args
	os.Stdout, os.Stderr = outF, errF
	os.Args = append([]string{"scoop-sp"}, args...)
	st = appState{}
	code = Execute()
	_ = outF.Close()
	_ = errF.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	os.Args = oldArgs
	outData, _ := os.ReadFile(outPath)
	errData, _ := os.ReadFile(errPath)
	return string(outData), string(errData), code
}
