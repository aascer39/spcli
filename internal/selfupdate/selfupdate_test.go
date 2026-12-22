package selfupdate

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeVersion(t *testing.T) {
	cases := map[string]string{
		"v0.1.10":   "0.1.10",
		"V0.1.10":   "0.1.10",
		" 0.1.9 ":   "0.1.9",
		"v1.2.3-rc": "1.2.3-rc",
		"dev":       "dev",
	}
	for in, want := range cases {
		if got := NormalizeVersion(in); got != want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.1.10", "0.1.9", true},
		{"0.2.0", "v0.1.99", true},
		{"v1.0.0", "0.9.9", true},
		{"v0.1.9", "0.1.9", false},
		{"v0.1.8", "0.1.9", false},
		{"v0.1.10", "", true},
		{"v0.1.10", "dev", true},
		{"not-a-version", "0.1.9", false},
		{"v0.1.10", "0.1.10", false},
	}
	for _, tc := range cases {
		if got := IsNewer(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestAssetNames(t *testing.T) {
	zipName, sumsName := AssetNames("v0.1.10", "amd64")
	if zipName != "scoop-sp_0.1.10_windows_amd64.zip" || sumsName != "scoop-sp_0.1.10_checksums.txt" {
		t.Errorf("AssetNames = %q, %q", zipName, sumsName)
	}
}

func TestParseChecksums(t *testing.T) {
	data := strings.Join([]string{
		strings.Repeat("A", 64) + "  scoop-sp_0.1.10_windows_amd64.zip",
		strings.Repeat("b", 64) + " *scoop-sp_0.1.10_windows_arm64.zip\r",
		"",
		"malformed",
		"zzzz  bad.zip",
	}, "\n")
	got := ParseChecksums(data)
	if len(got) != 2 {
		t.Fatalf("ParseChecksums = %v", got)
	}
	if got["scoop-sp_0.1.10_windows_amd64.zip"] != strings.Repeat("a", 64) {
		t.Errorf("amd64 hash = %q", got["scoop-sp_0.1.10_windows_amd64.zip"])
	}
	if got["scoop-sp_0.1.10_windows_arm64.zip"] != strings.Repeat("b", 64) {
		t.Errorf("arm64 hash = %q", got["scoop-sp_0.1.10_windows_arm64.zip"])
	}
}

func writeZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractExecutable(t *testing.T) {
	zipPath := writeZip(t, map[string]string{
		"scoop-sp.exe": "MZnew-binary",
		"LICENSE":      "MIT",
	})
	destDir := t.TempDir()
	got, err := ExtractExecutable(zipPath, "scoop-sp.exe", destDir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "MZnew-binary" {
		t.Errorf("extracted = %q", data)
	}
	if filepath.Dir(got) != destDir {
		t.Errorf("extracted to %s, want dir %s", got, destDir)
	}
}

func TestExtractExecutableRejectsMissingAndNonExecutable(t *testing.T) {
	destDir := t.TempDir()
	missing := writeZip(t, map[string]string{"LICENSE": "MIT"})
	if _, err := ExtractExecutable(missing, "scoop-sp.exe", destDir); err == nil {
		t.Error("expected error for missing exe")
	}
	bad := writeZip(t, map[string]string{"scoop-sp.exe": "not an exe"})
	if _, err := ExtractExecutable(bad, "scoop-sp.exe", destDir); err == nil {
		t.Error("expected error for non-PE content")
	}
	entries, _ := os.ReadDir(destDir)
	if len(entries) != 0 {
		t.Errorf("left temporary files: %v", entries)
	}
}

func TestReplaceExecutable(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "scoop-sp.exe")
	if err := os.WriteFile(target, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Stale .old from a previous update must be cleaned first.
	if err := os.WriteFile(target+".old", []byte("MZstale"), 0o755); err != nil {
		t.Fatal(err)
	}
	newExe := filepath.Join(dir, ".scoop-sp-new.exe")
	if err := os.WriteFile(newExe, []byte("MZnew"), 0o755); err != nil {
		t.Fatal(err)
	}
	leftover, err := ReplaceExecutable(target, newExe)
	if err != nil {
		t.Fatal(err)
	}
	if leftover != "" {
		t.Errorf("leftover = %q, want empty", leftover)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "MZnew" {
		t.Errorf("target = %q", data)
	}
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Errorf(".old still exists: %v", err)
	}
}

func TestReplaceExecutableMissingTarget(t *testing.T) {
	dir := t.TempDir()
	newExe := filepath.Join(dir, "new.exe")
	if err := os.WriteFile(newExe, []byte("MZnew"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReplaceExecutable(filepath.Join(dir, "missing.exe"), newExe); err == nil {
		t.Error("expected error for missing target")
	}
}
