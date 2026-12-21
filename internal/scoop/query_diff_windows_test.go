package scoop

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Use a plain bucket and a URL-free installed manifest so official info has
// no download to inspect. Only the fixture shims are on the child PATH.
func TestOfficialLocalQueries(t *testing.T) {
	if os.Getenv("SPCLI_TEST_OFFICIAL_DIFF") != "1" {
		t.Skip("set SPCLI_TEST_OFFICIAL_DIFF=1 to compare local queries with Scoop")
	}
	script, ok := officialDiffFindScoopScript()
	if !ok {
		t.Skip("official bin/scoop.ps1 not found")
	}
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			exe, err := exec.LookPath(shell)
			if err != nil {
				t.Skipf("%s unavailable: %v", shell, err)
			}
			root, global, config := t.TempDir(), t.TempDir(), t.TempDir()
			home, cache, tmp := t.TempDir(), t.TempDir(), t.TempDir()
			for _, dir := range []string{"Roaming", "Local"} {
				if err := os.MkdirAll(filepath.Join(home, "AppData", dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			const app = "spcli-fixture"
			const version = "1.2.3"
			officialDiffInstallApp(t, root, app, version)
			officialDiffWriteFile(t, filepath.Join(config, "scoop", "config.json"), `{}`)
			officialDiffWriteFile(t, filepath.Join(root, "buckets", "main", "bucket", app+".json"),
				`{"version":"1.2.3","description":"query fixture"}`)
			shims := filepath.Join(root, "shims")
			target := filepath.Join(root, "apps", app, "current", "fixture.exe")
			officialDiffWriteFile(t, target, "")
			officialDiffWriteFile(t, filepath.Join(shims, app+".exe"), "")
			officialDiffWriteFile(t, filepath.Join(shims, app+".shim"), `path = "`+target+`"`)
			t.Setenv("SCOOP_GLOBAL", global)
			t.Setenv("XDG_CONFIG_HOME", config)
			t.Setenv("PATH", shims)
			t.Setenv("PSModulePath", filepath.Join(filepath.Dir(exe), "Modules"))
			env := officialDiffChildEnv(root, global, config, cache, home, tmp, shims)
			run := func(command, arg string, dest any) {
				t.Helper()
				const query = `[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$ErrorActionPreference = 'Stop'
Import-Module Microsoft.PowerShell.Security
$result = & $env:SPCLI_DIFF_SCRIPT $env:SPCLI_DIFF_CMD $env:SPCLI_DIFF_ARG
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
if ($env:SPCLI_DIFF_CMD -eq 'bucket') { $result = @($result | Select-Object Name,Manifests) }
if ($env:SPCLI_DIFF_CMD -eq 'info') { $result = $result | Select-Object Name,Version,Source,Description }
ConvertTo-Json -InputObject $result -Compress`
				cmd := exec.Command(exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", query)
				cmd.Dir = tmp
				cmd.Env = append(env, "SPCLI_DIFF_SCRIPT="+script, "SPCLI_DIFF_CMD="+command, "SPCLI_DIFF_ARG="+arg)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil || stderr.Len() != 0 {
					t.Fatalf("official %s: %v, stderr=%s stdout=%s", command, err, stderr.String(), out)
				}
				if err := json.Unmarshal(stripBOM(out), dest); err != nil {
					t.Fatalf("official %s: %v, stdout=%s", command, err, out)
				}
			}
			s := &Scoop{Root: root}
			var prefix, which string
			run("prefix", app, &prefix)
			p, err := s.Prefix(app)
			if err != nil || p.Path != prefix || p.Global {
				t.Errorf("prefix: %+v, %v; official %q", p, err, prefix)
			}
			run("which", app, &which)
			w, err := s.Which(app)
			if err != nil || w.Path != which || w.Kind != "shim" {
				t.Errorf("which: %+v, %v; official %q", w, err, which)
			}
			var wantBuckets []BucketInfo
			run("bucket", "list", &wantBuckets)
			buckets, err := s.ListBuckets()
			if err != nil || len(buckets) != 1 || len(wantBuckets) != 1 || buckets[0].Name != wantBuckets[0].Name ||
				buckets[0].Manifests != 1 || buckets[0].Manifests != wantBuckets[0].Manifests {
				t.Errorf("bucket list: %+v, %v; official %+v", buckets, err, wantBuckets)
			}
			var want struct{ Name, Version, Source, Description string }
			run("info", app, &want)
			info := s.Info(app)
			if !info.Installed || info.App != want.Name || info.ManifestVersion != want.Version || info.InstalledVersion != version ||
				info.ManifestSource != want.Source || info.Description != want.Description {
				t.Errorf("info: %+v; official %+v", info, want)
			}
		})
	}
}
