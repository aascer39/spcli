package scoop

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		ref, diff string
		want      int
	}{
		{"1.0", "1.0", 0},
		{"1.0", "1.0.1", 1},
		{"1.0.1", "1.0", -1},
		{"1.0", "1.0-beta", -1},
		{"1.0-beta", "1.0", 1},
		{"1.0-rc1", "1.0-rc2", 1},
		{"1.0-alpha", "1.0-beta", 1},
		{"1.0", "1.0-rc", -1},
		{"2023.1.1", "2023.1.2", 1},
		{"1.0_1", "1.0_2", 1},
		{"1.0+build", "1.0-build", 0},
		{"1.10", "1.9", -1},
		{"01.002", "1.2", 0},
		{"1.2", "1.2.0", 1},
		{"1..2", "1.2", 0},
		{"1.9223372036854775809", "1.9223372036854775808", -1},
		{"17.0.17-10-0.56.0", "17.0.18-8-0.57.0", 1},
		{"8.0.472-8", "8.0.514-1", 1},
		{"21.0.9-10-100000002.0", "21.0.13-100000002.0", 1},
		{"nightly-20240101", "nightly-20240102", 0},
		{"1.0", "2.0", 1},
		{"2.0", "1.0", -1},
	}
	for _, tc := range tests {
		if got := CompareVersions(tc.ref, tc.diff, false); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.ref, tc.diff, got, tc.want)
		}
	}
	if got := CompareVersions("nightly-20240101", "nightly-20240102", true); got != 1 {
		t.Errorf("nightly update compare = %d, want 1", got)
	}
	if got := CompareVersions("nightly", "nightly", false); got != 0 {
		t.Errorf("nightly equal compare = %d, want 0", got)
	}
}

func BenchmarkCompareDottedVersions(b *testing.B) {
	for b.Loop() {
		if CompareVersions("2026.07.12.1", "2026.07.12.10", false) != 1 {
			b.Fatal("unexpected version ordering")
		}
	}
}

func writeFile(t testing.TB, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLocalStatuses(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "cfg"))
	t.Setenv("SCOOP_GLOBAL", filepath.Join(root, "global"))
	sc := &Scoop{Root: root}
	bucket := filepath.Join(root, "buckets", "main", "bucket")

	// foo: outdated + held
	writeFile(t, filepath.Join(bucket, "foo.json"), `{"version":"1.2.0"}`)
	writeFile(t, filepath.Join(root, "apps", "foo", "current", "scoop-manifest.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "foo", "1.0.0", "scoop-install.json"), `{"bucket":"main","hold":true}`)

	// bar: up to date and held -> should not be listed
	writeFile(t, filepath.Join(bucket, "bar.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "bar", "current", "scoop-manifest.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "bar", "1.0.0", "scoop-install.json"), `{"bucket":"main","hold":true}`)

	// baz: missing dependency
	writeFile(t, filepath.Join(bucket, "baz.json"), `{"version":"1.0.0","depends":["extras/dep@1.0","present"]}`)
	writeFile(t, filepath.Join(root, "apps", "baz", "current", "scoop-manifest.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "baz", "1.0.0", "scoop-install.json"), `{"bucket":"main"}`)
	writeFile(t, filepath.Join(root, "apps", "present", "current", "scoop-manifest.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "present", "1.0.0", "scoop-install.json"), `{"bucket":"main"}`)
	writeFile(t, filepath.Join(bucket, "present.json"), `{"version":"1.0.0"}`)

	// gone: manifest removed
	writeFile(t, filepath.Join(root, "apps", "gone", "current", "scoop-manifest.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "gone", "1.0.0", "scoop-install.json"), `{"bucket":"main"}`)

	// old: deprecated
	writeFile(t, filepath.Join(bucket, "old.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "buckets", "main", "deprecated", "old.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "old", "current", "scoop-manifest.json"), `{"version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "apps", "old", "1.0.0", "scoop-install.json"), `{"bucket":"main"}`)

	// fail: no current link and no version dirs
	writeFile(t, filepath.Join(bucket, "fail.json"), `{"version":"1.0.0"}`)
	if err := os.MkdirAll(filepath.Join(root, "apps", "fail"), 0o755); err != nil {
		t.Fatal(err)
	}

	statuses := sc.LocalStatuses()
	var names []string
	byName := map[string]AppStatus{}
	for _, s := range statuses {
		names = append(names, s.Name)
		byName[s.Name] = s
	}
	wantNames := []string{"baz", "fail", "foo", "gone", "old"}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("names = %v, want %v", names, wantNames)
	}

	foo := byName["foo"]
	if !foo.Outdated || foo.InstalledVersion != "1.0.0" || foo.LatestVersion != "1.2.0" || !foo.Hold {
		t.Errorf("foo = %+v", foo)
	}
	if baz := byName["baz"]; !slices.Equal(baz.MissingDeps, []string{"extras/dep@1.0"}) {
		t.Errorf("baz missing deps = %v", baz.MissingDeps)
	}
	if gone := byName["gone"]; !gone.Removed {
		t.Errorf("gone = %+v", gone)
	}
	if old := byName["old"]; !old.Deprecated {
		t.Errorf("old = %+v", old)
	}
	if fail := byName["fail"]; !fail.Failed {
		t.Errorf("fail = %+v", fail)
	}
}
