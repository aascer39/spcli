package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPrefixRejectsInvalidInstallDirectories(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	writeCLIFile(t, filepath.Join(root, "apps", "bad", "current"), "not a directory")
	stdout, stderr, code := runCLI(t, "--config", cfg, "prefix", "bad")
	if code == 0 || stdout != "" || stderr == "" {
		t.Errorf("current file: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)
	writeCLIFile(t, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)
	writeCLIFile(t, filepath.Join(root, "apps", "blocked"), "not a directory")
	writeCLIFile(t, filepath.Join(global, "apps", "blocked", "2", "install.json"), `{"bucket":"main"}`)
	stdout, stderr, code = runCLI(t, "--config", cfg, "prefix", "blocked")
	if code != 5 || stdout != "" || stderr == "" {
		t.Errorf("invalid local directory: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestWhichRejectsUnrelatedQuotedPaths(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	shims := filepath.Join(root, "shims")
	t.Setenv("PATH", shims)
	data := filepath.Join(root, "settings.json")
	writeCLIFile(t, data, "{}")
	writeCLIFile(t, filepath.Join(shims, "broken.exe"), "shim")
	writeCLIFile(t, filepath.Join(shims, "broken.shim"), `args = "`+data+`"`)
	writeCLIFile(t, filepath.Join(shims, "custom.ps1"), `Write-Output "`+data+`"`)
	for _, name := range []string{"broken", "custom"} {
		stdout, stderr, code := runCLI(t, "--config", cfg, "which", name)
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", name, code, stdout, stderr)
		}
	}
	if calls := readFakeCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("unexpected calls: %v", calls)
	}
}

func TestWhichExplicitExtensionWins(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	want := filepath.Join(bin, "tool.exe")
	writeCLIFile(t, want, "binary")
	writeCLIFile(t, want+".ps1", "script")
	stdout, stderr, code := runCLI(t, "--config", cfg, "which", "tool.exe")
	if code != 0 || stderr != "" || stdout != want+"\n" {
		t.Fatalf("explicit extension: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestWhichPowerShellLookup(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell command lookup requires Windows")
	}
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			exe, err := exec.LookPath(shell)
			if err != nil {
				t.Skipf("%s unavailable: %v", shell, err)
			}
			bin := t.TempDir()
			cfg := setupCLIEnv(t, t.TempDir())
			for _, suffix := range []string{".exe", ".ps1", ".exe.ps1"} {
				writeCLIFile(t, filepath.Join(bin, "spcli-fixture"+suffix), "")
			}
			t.Setenv("PATH", bin)
			t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
			const lookup = `$ErrorActionPreference = 'Stop'
$PSVersionTable.PSVersion.ToString()
(Get-Command spcli-fixture).Name
(Get-Command spcli-fixture.exe).Name`
			out, err := exec.Command(exe, "-NoProfile", "-NonInteractive", "-Command", lookup).CombinedOutput()
			lines := strings.Fields(string(out))
			if err != nil || len(lines) != 3 {
				t.Fatalf("Get-Command: %v: %s", err, out)
			}
			t.Logf("PowerShell %s: %v", lines[0], lines[1:])
			for i, name := range []string{"spcli-fixture", "spcli-fixture.exe"} {
				stdout, stderr, code := runCLI(t, "--config", cfg, "which", name)
				if code != 0 || stderr != "" || stdout != filepath.Join(bin, lines[i+1])+"\n" {
					t.Errorf("which %s: code=%d stdout=%q stderr=%q; Get-Command chose %s", name, code, stdout, stderr, lines[i+1])
				}
			}
		})
	}
}

func TestLinkedLegacyBucketQueries(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	target := t.TempDir()
	writeCLIFile(t, filepath.Join(target, "nested", "sample.json"), `{"version":"2"}`)
	writeCLIFile(t, filepath.Join(target, "deprecated", "old.json"), `{"version":"1"}`)
	link := filepath.Join(root, "buckets", "linked")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	installFakeTools(t)
	stdout, stderr, code := runCLI(t, "--config", cfg, "bucket", "list", "--json")
	var rows []bucketListRow
	if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &rows) != nil || len(rows) != 1 || rows[0].Name != "linked" || rows[0].Manifests != 1 {
		t.Errorf("bucket list: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, "--config", cfg, "info", "sample", "--json")
	var result struct{ ManifestSource, ManifestVersion string }
	if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &result) != nil || result.ManifestSource != "linked" || result.ManifestVersion != "2" {
		t.Errorf("info: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
