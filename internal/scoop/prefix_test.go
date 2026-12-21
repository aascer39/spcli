package scoop

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func writeInstallVersion(t *testing.T, appDir, version string, mod time.Time) {
	t.Helper()
	writeFile(t, filepath.Join(appDir, version, "scoop-install.json"), `{"bucket":"main"}`)
	if !mod.IsZero() {
		if err := os.Chtimes(filepath.Join(appDir, version, "scoop-install.json"), mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrefixLocalWinsOverGlobalAndSupportsScoop(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)

	writeFile(t, filepath.Join(root, "apps", "nu", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(global, "apps", "nu", "current", "scoop-manifest.json"), `{"version":"2.0"}`)
	writeFile(t, filepath.Join(global, "apps", "gapp", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	writeFile(t, filepath.Join(root, "apps", "scoop", "current", "scoop-manifest.json"), `{"version":"0.5"}`)

	s := &Scoop{Root: root}
	got, err := s.Prefix("nu")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "apps", "nu", "current")
	if got.Path != want || got.Global {
		t.Errorf("Prefix(nu) = %+v, want local %q", got, want)
	}

	got, err = s.Prefix("gapp")
	if err != nil {
		t.Fatal(err)
	}
	want = filepath.Join(global, "apps", "gapp", "current")
	if got.Path != want || !got.Global {
		t.Errorf("Prefix(gapp) = %+v, want global %q", got, want)
	}

	got, err = s.Prefix("scoop")
	if err != nil {
		t.Fatal(err)
	}
	want = filepath.Join(root, "apps", "scoop", "current")
	if got.Path != want || got.Global {
		t.Errorf("Prefix(scoop) = %+v, want %q", got, want)
	}

	if _, err := s.Prefix("missing"); !errors.Is(err, ErrAppNotFound) {
		t.Errorf("Prefix(missing) err = %v, want ErrAppNotFound", err)
	}
}

func TestPrefixNoJunctionUsesCurrentdirRules(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)
	writeFile(t, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)

	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-1 * time.Hour)
	appDir := filepath.Join(root, "apps", "multi")
	writeInstallVersion(t, appDir, "1.0", older)
	writeInstallVersion(t, appDir, "2.0", newer)
	writeInstallVersion(t, appDir, "_1.0.old", newer.Add(time.Hour))
	writeFile(t, filepath.Join(appDir, "current", "scoop-manifest.json"), `{"version":"1.0"}`)

	gappDir := filepath.Join(global, "apps", "gmulti")
	writeInstallVersion(t, gappDir, "3.0", older)
	writeInstallVersion(t, gappDir, "4.0", newer)

	// Scoop itself keeps using current even when NO_JUNCTION is enabled.
	writeFile(t, filepath.Join(root, "apps", "scoop", "current", "scoop-manifest.json"), `{"version":"0.5"}`)
	writeInstallVersion(t, filepath.Join(root, "apps", "scoop"), "0.4", newer)

	s := &Scoop{Root: root}
	got, err := s.Prefix("multi")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(appDir, "2.0"); got.Path != want || got.Global {
		t.Errorf("Prefix(multi) = %+v, want %q", got, want)
	}

	got, err = s.Prefix("gmulti")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(gappDir, "4.0"); got.Path != want || !got.Global {
		t.Errorf("Prefix(gmulti) = %+v, want %q", got, want)
	}

	got, err = s.Prefix("scoop")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "apps", "scoop", "current"); got.Path != want || got.Global {
		t.Errorf("Prefix(scoop) = %+v, want %q", got, want)
	}

	if _, err := s.Prefix("nover"); !errors.Is(err, ErrAppNotFound) {
		t.Errorf("Prefix(nover) err = %v, want ErrAppNotFound", err)
	}
}

func TestPrefixChineseAndSpaces(t *testing.T) {
	isolateScoopEnv(t)
	root := filepath.Join(t.TempDir(), "Scoop 根目录")
	t.Setenv("SCOOP_GLOBAL", filepath.Join(t.TempDir(), "全局 目录"))
	app := "中文 应用"
	writeFile(t, filepath.Join(root, "apps", app, "current", "scoop-manifest.json"), `{"version":"1.0"}`)

	s := &Scoop{Root: root}
	got, err := s.Prefix(app)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "apps", app, "current")
	if got.Path != want || got.Global {
		t.Errorf("Prefix(%q) = %+v, want %q", app, got, want)
	}
}

func TestPrefixRejectsFilePathsWithoutFallingBackToGlobal(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)

	writeFile(t, filepath.Join(root, "apps", "bad", "current"), "not a directory")
	writeFile(t, filepath.Join(global, "apps", "bad", "current", "scoop-manifest.json"), `{"version":"1.0"}`)
	s := &Scoop{Root: root}
	if _, err := s.Prefix("bad"); err == nil || errors.Is(err, ErrAppNotFound) {
		t.Errorf("Prefix(bad current file) err = %v, want non-notfound error", err)
	}

	// With NO_JUNCTION, an app directory replaced by a file is a read/stat
	// error and must not silently fall through to the global installation.
	writeFile(t, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)
	writeFile(t, filepath.Join(root, "apps", "blocked"), "not a directory")
	writeFile(t, filepath.Join(global, "apps", "blocked", "2", "install.json"), `{"bucket":"main"}`)
	if _, err := s.Prefix("blocked"); err == nil || errors.Is(err, ErrAppNotFound) {
		t.Errorf("Prefix(blocked app dir file) err = %v, want non-notfound error", err)
	}
}

func TestPrefixPermissionErrorDoesNotFallBack(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)
	writeFile(t, filepath.Join(root, "config.json"), `{"NO_JUNCTION":true}`)

	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-1 * time.Hour)
	appDir := filepath.Join(root, "apps", "perm")
	writeInstallVersion(t, appDir, "1.0", older)
	writeInstallVersion(t, appDir, "2.0", newer)
	writeInstallVersion(t, filepath.Join(global, "apps", "perm"), "3.0", older)

	target := filepath.Join(appDir, "2.0", "scoop-install.json")
	origStat := localStat
	t.Cleanup(func() { localStat = origStat })
	localStat = func(p string) (os.FileInfo, error) {
		if p == target {
			return nil, fs.ErrPermission
		}
		return origStat(p)
	}

	s := &Scoop{Root: root}
	if _, err := s.Prefix("perm"); err == nil || !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrAppNotFound) {
		t.Fatalf("Prefix(perm) err = %v, want wrapped permission error", err)
	}

	apps, err := s.ListApps()
	if err != nil {
		t.Fatal(err)
	}
	var got *InstalledApp
	for i := range apps {
		if apps[i].Name == "perm" {
			got = &apps[i]
			break
		}
	}
	if got == nil || got.Version != "1.0" || got.Failed {
		t.Errorf("ListApps best-effort fallback = %+v, want version 1.0", got)
	}

	statuses, err := s.ListStatuses(StatusOptions{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	var statusVersion string
	for _, st := range statuses {
		if st.Name == "perm" {
			statusVersion = st.InstalledVersion
			break
		}
	}
	if statusVersion != "1.0" {
		t.Errorf("ListStatuses best-effort version = %q, want 1.0", statusVersion)
	}
}

func TestPrefixBrokenJunctionFallsBackToGlobal(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows junction fixture test requires Windows (mklink /J)")
	}
	isolateScoopEnv(t)
	root := t.TempDir()
	global := t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)

	// Local app has a dangling current junction.
	target := filepath.Join(root, "apps", "broken", "1.0")
	writeFile(t, filepath.Join(target, "scoop-install.json"), `{"bucket":"main"}`)
	current := filepath.Join(root, "apps", "broken", "current")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", current, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v\n%s", err, out)
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}

	// Without a global copy a broken junction must not be reported as a path.
	s := &Scoop{Root: root}
	if _, err := s.Prefix("broken"); !errors.Is(err, ErrAppNotFound) {
		t.Errorf("Prefix(broken) err = %v, want ErrAppNotFound", err)
	}

	// With a healthy global copy the official fallback order finds global.
	writeFile(t, filepath.Join(global, "apps", "broken", "current", "scoop-manifest.json"), `{"version":"2.0"}`)
	got, err := s.Prefix("broken")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(global, "apps", "broken", "current")
	if got.Path != want || !got.Global {
		t.Errorf("Prefix(broken) = %+v, want global %q", got, want)
	}
}
