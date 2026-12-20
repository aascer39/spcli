package scoop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestOfficialScoopStructuredDiff is an optional, read-only comparison against
// the official Scoop CLI. It builds isolated temporary local/global fixtures,
// invokes only the official `export` command through the installed
// bin/scoop.ps1, and compares the exported app list with ListApps as a
// multiset of (name, version, scope).
func TestOfficialScoopStructuredDiff(t *testing.T) {
	if os.Getenv("SPCLI_TEST_OFFICIAL_DIFF") != "1" {
		t.Skip("optional read-only official Scoop diff test disabled (set SPCLI_TEST_OFFICIAL_DIFF=1 to enable)")
	}
	if runtime.GOOS != "windows" {
		t.Skip("official Scoop structured diff requires Windows/PowerShell")
	}

	powerShell, ok := officialDiffFindPowerShell()
	if !ok {
		t.Skip("PowerShell (powershell.exe or pwsh.exe) not found; official Scoop export unavailable")
	}
	script, ok := officialDiffFindScoopScript()
	if !ok {
		t.Skip("official Scoop apps/scoop/current/bin/scoop.ps1 not found; install Scoop or expose its root via SCOOP/PATH")
	}

	base := t.TempDir()
	localRoot := filepath.Join(base, "local")
	globalRoot := filepath.Join(base, "global")
	configHome := filepath.Join(base, "config")
	cacheRoot := filepath.Join(base, "cache")
	homeRoot := filepath.Join(base, "home")
	appData := filepath.Join(homeRoot, "AppData", "Roaming")
	localAppData := filepath.Join(homeRoot, "AppData", "Local")
	tmpDir := filepath.Join(base, "tmp")
	runDir := filepath.Join(base, "run")
	emptyBin := filepath.Join(base, "empty-bin")
	for _, dir := range []string{
		localRoot, globalRoot, configHome, cacheRoot, homeRoot,
		appData, localAppData, tmpDir, runDir, emptyBin,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create temporary test directory %s: %v", dir, err)
		}
	}

	officialRoot := officialDiffScoopRoot(script)
	if officialDiffWithin(base, script) || officialDiffWithin(officialRoot, base) {
		t.Fatalf("temporary test root %s overlaps official Scoop installation %s", base, officialRoot)
	}

	// Local and global fixtures share names with distinct versions, and
	// "samever" also exercises scope separation when versions are equal.
	officialDiffInstallApp(t, localRoot, "shared", "1.0.0")
	officialDiffInstallApp(t, localRoot, "localonly", "1.1.0")
	officialDiffInstallApp(t, localRoot, "samever", "3.0.0")
	officialDiffInstallApp(t, globalRoot, "shared", "2.0.0")
	officialDiffInstallApp(t, globalRoot, "globalonly", "2.2.0")
	officialDiffInstallApp(t, globalRoot, "samever", "3.0.0")

	bucketDir := filepath.Join(localRoot, "buckets", "main", "bucket")
	officialDiffWriteFile(t, filepath.Join(bucketDir, "shared.json"),
		`{"version":"2.0.0","description":"official diff fixture"}`)
	officialDiffWriteFile(t, filepath.Join(bucketDir, "localonly.json"),
		`{"version":"1.1.0","description":"official diff fixture"}`)
	officialDiffWriteFile(t, filepath.Join(bucketDir, "globalonly.json"),
		`{"version":"2.2.0","description":"official diff fixture"}`)
	officialDiffWriteFile(t, filepath.Join(bucketDir, "samever.json"),
		`{"version":"3.0.0","description":"official diff fixture"}`)
	officialDiffWriteFile(t, filepath.Join(configHome, "scoop", "config.json"), `{}`)

	t.Setenv("SCOOP", localRoot)
	t.Setenv("SCOOP_GLOBAL", globalRoot)
	t.Setenv("SCOOP_CACHE", cacheRoot)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("ProgramData", tmpDir)
	t.Setenv("ROOT_PATH", "")
	t.Setenv("SCOOP_ROOT_PATH", "")

	env := officialDiffChildEnv(localRoot, globalRoot, configHome, cacheRoot, homeRoot, tmpDir, emptyBin)
	cmd := exec.Command(
		powerShell,
		"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", script, "export",
	)
	cmd.Dir = runDir
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("official Scoop export failed: %v\nstderr: %s", err, strings.TrimSpace(stderr.String()))
		}
		t.Skipf("official Scoop export could not start: %v", err)
	}

	want := officialDiffParseExport(t, out)

	s := &Scoop{Root: localRoot}
	apps, err := s.ListApps()
	if err != nil {
		t.Fatalf("ListApps failed on temporary fixtures: %v", err)
	}
	got := make(map[officialDiffKey]int, len(apps))
	for _, app := range apps {
		got[officialDiffKey{Name: app.Name, Version: app.Version, Global: app.Global}]++
	}
	officialDiffCompare(t, got, want)
}

func officialDiffFindPowerShell() (string, bool) {
	for _, name := range []string{"powershell.exe", "pwsh.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			return filepath.Clean(p), true
		}
	}
	if root := strings.TrimSpace(os.Getenv("SystemRoot")); root != "" {
		p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return filepath.Clean(p), true
		}
	}
	return "", false
}

func officialDiffFindScoopScript() (string, bool) {
	seen := map[string]bool{}
	try := func(p string) (string, bool) {
		if strings.TrimSpace(p) == "" {
			return "", false
		}
		p = filepath.Clean(p)
		if !officialDiffIsScoopScript(p) {
			return "", false
		}
		key := strings.ToLower(p)
		if seen[key] {
			return "", false
		}
		seen[key] = true
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return "", false
		}
		return p, true
	}
	addRoot := func(root string) (string, bool) {
		root = strings.TrimSpace(root)
		if root == "" {
			return "", false
		}
		return try(filepath.Join(root, "apps", "scoop", "current", "bin", "scoop.ps1"))
	}

	if p, ok := try(os.Getenv("SPCLI_TEST_OFFICIAL_SCOOP_PS1")); ok {
		return p, true
	}
	if p, ok := addRoot(os.Getenv("SCOOP")); ok {
		return p, true
	}
	if p, err := exec.LookPath("scoop"); err == nil {
		if script, ok := try(p); ok {
			return script, true
		}
		if strings.EqualFold(filepath.Base(filepath.Dir(p)), "shims") {
			if script, ok := addRoot(filepath.Dir(filepath.Dir(p))); ok {
				return script, true
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if script, ok := addRoot(filepath.Join(home, "scoop")); ok {
			return script, true
		}
	}
	if programData := strings.TrimSpace(os.Getenv("ProgramData")); programData != "" {
		if script, ok := addRoot(filepath.Join(programData, "scoop")); ok {
			return script, true
		}
	}
	return "", false
}

func officialDiffIsScoopScript(p string) bool {
	p = filepath.Clean(p)
	if !strings.EqualFold(filepath.Base(p), "scoop.ps1") {
		return false
	}
	dir := filepath.Dir(p)
	for _, want := range []string{"bin", "current", "scoop", "apps"} {
		if !strings.EqualFold(filepath.Base(dir), want) {
			return false
		}
		dir = filepath.Dir(dir)
	}
	return true
}

func officialDiffScoopRoot(script string) string {
	root := filepath.Clean(script)
	for range 5 {
		root = filepath.Dir(root)
	}
	return root
}

func officialDiffWithin(base, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func officialDiffWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create fixture directory for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
}

func officialDiffInstallApp(t *testing.T, root, name, version string) {
	t.Helper()
	officialDiffWriteFile(t, filepath.Join(root, "apps", name, "current", "scoop-manifest.json"),
		fmt.Sprintf(`{"version":%q}`, version))
	officialDiffWriteFile(t, filepath.Join(root, "apps", name, version, "scoop-install.json"),
		`{"bucket":"main","architecture":"64bit"}`)
}

func officialDiffChildEnv(localRoot, globalRoot, configHome, cacheRoot, homeRoot, tmpDir, emptyBin string) []string {
	overrides := map[string]string{
		"SCOOP":           localRoot,
		"SCOOP_GLOBAL":    globalRoot,
		"SCOOP_CACHE":     cacheRoot,
		"XDG_CONFIG_HOME": configHome,
		"USERPROFILE":     homeRoot,
		"HOME":            homeRoot,
		"APPDATA":         filepath.Join(homeRoot, "AppData", "Roaming"),
		"LOCALAPPDATA":    filepath.Join(homeRoot, "AppData", "Local"),
		"TEMP":            tmpDir,
		"TMP":             tmpDir,
		"PROGRAMDATA":     tmpDir,
		"PATH":            emptyBin,
		"HTTP_PROXY":      "",
		"HTTPS_PROXY":     "",
		"ALL_PROXY":       "",
		"NO_PROXY":        "",
	}
	env := make([]string, 0, len(os.Environ())+len(overrides))
	seen := make(map[string]bool, len(overrides))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if value, replace := overrides[upper]; replace {
			if !seen[upper] {
				env = append(env, key+"="+value)
				seen[upper] = true
			}
			continue
		}
		env = append(env, entry)
	}
	for key, value := range overrides {
		if !seen[key] {
			env = append(env, key+"="+value)
		}
	}
	return env
}

type officialDiffApp struct {
	Name    *string `json:"Name"`
	Version *string `json:"Version"`
	Info    *string `json:"Info"`
}

type officialDiffExport struct {
	Apps *[]officialDiffApp `json:"apps"`
}

type officialDiffKey struct {
	Name    string
	Version string
	Global  bool
}

func officialDiffParseExport(t *testing.T, out []byte) map[officialDiffKey]int {
	t.Helper()
	data := bytes.TrimSpace(stripBOM(out))
	if len(data) == 0 {
		t.Fatal("official Scoop export produced no output")
	}
	var exported officialDiffExport
	if err := json.Unmarshal(data, &exported); err != nil {
		t.Fatalf("official Scoop export returned invalid JSON: %v\noutput: %s", err, string(data))
	}
	if exported.Apps == nil {
		t.Fatalf("official Scoop export JSON is missing the apps array\noutput: %s", string(data))
	}
	if len(*exported.Apps) == 0 {
		t.Fatal("official Scoop export returned no apps for the temporary fixtures")
	}
	want := make(map[officialDiffKey]int, len(*exported.Apps))
	for i, app := range *exported.Apps {
		if app.Name == nil || strings.TrimSpace(*app.Name) == "" {
			t.Fatalf("official Scoop export app %d is missing Name", i)
		}
		if app.Version == nil || strings.TrimSpace(*app.Version) == "" {
			t.Fatalf("official Scoop export app %q is missing Version", *app.Name)
		}
		if app.Info == nil {
			t.Fatalf("official Scoop export app %q is missing Info", *app.Name)
		}
		key := officialDiffKey{
			Name:    *app.Name,
			Version: *app.Version,
			Global:  officialDiffInfoIsGlobal(*app.Info),
		}
		want[key]++
	}
	return want
}

func officialDiffInfoIsGlobal(info string) bool {
	for _, part := range strings.Split(info, ",") {
		if strings.EqualFold(strings.TrimSpace(part), "Global install") {
			return true
		}
	}
	return false
}

func officialDiffCompare(t *testing.T, got, want map[officialDiffKey]int) {
	t.Helper()
	keys := make([]officialDiffKey, 0, len(got)+len(want))
	seen := make(map[officialDiffKey]bool, len(got)+len(want))
	for key := range got {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for key := range want {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b officialDiffKey) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := strings.Compare(a.Version, b.Version); c != 0 {
			return c
		}
		if a.Global == b.Global {
			return 0
		}
		if !a.Global {
			return -1
		}
		return 1
	})
	for _, key := range keys {
		gotCount, wantCount := got[key], want[key]
		if gotCount == wantCount {
			continue
		}
		scope := "local"
		if key.Global {
			scope = "global"
		}
		t.Errorf("%s app %q %q: ListApps=%d official=%d", scope, key.Name, key.Version, gotCount, wantCount)
	}
}
