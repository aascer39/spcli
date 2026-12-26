package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func exitCodeOf(err error) int {
	var ee *exitErr
	if errors.As(err, &ee) {
		return ee.code
	}
	return -1
}

func TestTooManyArgsReturnsExitCode2(t *testing.T) {
	root := newRootCmd()
	src, _, err := root.Find([]string{"source"})
	if err != nil {
		t.Fatal(err)
	}
	if src == nil || src.Name() != "source" {
		t.Fatalf("source command not found: %v", src)
	}
	err = src.Args(src, []string{"a", "b", "c"})
	if code := exitCodeOf(err); code != 2 {
		t.Errorf("too many args: exit code = %d (err=%v), want 2", code, err)
	}
}

func TestUninstallRequiresApp(t *testing.T) {
	root := newRootCmd()
	cmd, _, err := root.Find([]string{"uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd == nil || cmd.Name() != "uninstall" {
		t.Fatalf("uninstall command not found: %v", cmd)
	}
	err = cmd.Args(cmd, nil)
	if code := exitCodeOf(err); code != 2 {
		t.Errorf("no args: exit code = %d (err=%v), want 2", code, err)
	}
}

func TestHoldCommandsRegistered(t *testing.T) {
	root := newRootCmd()
	for _, name := range []string{"hold", "unhold"} {
		cmd, _, err := root.Find([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		if cmd == nil || cmd.Name() != name {
			t.Fatalf("%s command not found: %v", name, cmd)
		}
		if code := exitCodeOf(cmd.Args(cmd, nil)); code != 2 {
			t.Errorf("%s with no args: exit code = %d, want 2", name, code)
		}
	}
}

func TestUnknownFlagReturnsExitCode2(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	rootPath := strings.ReplaceAll(dir, `\`, `\\`)
	content := "[scoop]\nroot = \"" + rootPath + "\"\n[network]\nproxy = \"none\"\n"
	if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	root := newRootCmd()
	root.SetArgs([]string{"--config", cfg, "source", "--bogus"})
	err := root.Execute()
	if code := exitCodeOf(err); code != 2 {
		t.Errorf("unknown flag: exit code = %d (err=%v), want 2", code, err)
	}
}

func TestVersionAndConfigPathSkipInitialization(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "broken.toml")
	if err := os.WriteFile(cfg, []byte("[invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := runCLI(t, "--config", cfg, "version", "--json")
	if code != 0 || !strings.Contains(out, "\"version\"") || stderr != "" {
		t.Fatalf("version: code=%d stdout=%q stderr=%q", code, out, stderr)
	}
	out, stderr, code = runCLI(t, "--config", cfg, "config", "path")
	if code != 0 || strings.TrimSpace(out) != cfg || stderr != "" {
		t.Fatalf("config path: code=%d stdout=%q stderr=%q", code, out, stderr)
	}
	if _, _, code := runCLI(t, "--config", cfg, "config", "list"); code == 0 {
		t.Fatal("config list must still validate the file")
	}
}

func TestStyledHelpKeepsSubcommandFlags(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, tc := range []struct {
		cmd  string
		want []string
	}{
		{"", []string{"常用示例", "search", "install", "--config", "--json"}},
		{"search", []string{"--bucket", "--no-update", "--official", "--json"}},
		{"install", []string{"--verify", "--no-update", "--config"}},
	} {
		args := []string{"--help"}
		if tc.cmd != "" {
			args = append([]string{tc.cmd}, args...)
		}
		out, stderr, code := runCLI(t, args...)
		if code != 0 || stderr != "" || strings.Contains(out, "\x1b") {
			t.Fatalf("%v: %d %q %q", args, code, out, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%v missing %q: %s", args, want, out)
			}
		}
	}
}
