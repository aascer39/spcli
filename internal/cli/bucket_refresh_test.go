package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutomaticBucketRefresh(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
		call string
	}{
		{[]string{"search", "demo", "--bucket", "main"}, "3.1.0", ""},
		{[]string{"info", "main/demo"}, "3.1.0", ""},
		{[]string{"list", "--outdated"}, "1.0 -> 3.1.0", ""},
		{[]string{"install", "main/demo", "main/second"}, "", "scoop install main/demo main/second"},
		{[]string{"update", "demo"}, "", "scoop update demo"},
		{[]string{"update", "--all"}, "", "scoop update *"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			root := t.TempDir()
			cfg := setupCLIEnv(t, root)
			logPath := installFakeTools(t)
			dir := filepath.Join(root, "buckets", "main")
			old, next := strings.Repeat("1", 40), strings.Repeat("2", 40)
			writeStatusRepo(t, dir, "ref: refs/heads/main", "main", old, next)
			writeStatusApp(t, root, "demo", "1.0", "1.0", "main")
			if strings.Contains(strings.Join(tc.args, " "), "main/") || tc.args[0] == "search" {
				writeStatusRepo(t, filepath.Join(root, "buckets", "other"), "ref: refs/heads/main", "main", old, old)
			}
			var fetches, merges atomic.Int32
			stubStatusGit(t, func(wd string, args ...string) (string, error) {
				switch args[0] {
				case "fetch":
					fetches.Add(1)
					return "", nil
				case "log":
					return next, nil
				case "status":
					return "", nil
				case "merge":
					merges.Add(1)
					return "", os.WriteFile(filepath.Join(wd, "bucket", "demo.json"), []byte(`{"version":"3.1.0"}`), 0600)
				}
				return "", errors.New("unexpected git call")
			})
			out, stderr, code := runCLI(t, append([]string{"--config", cfg}, tc.args...)...)
			if code != 0 || !strings.Contains(out, tc.want) || fetches.Load() != 1 || merges.Load() != 1 {
				t.Fatalf("code=%d stdout=%q stderr=%q fetch=%d merge=%d", code, out, stderr, fetches.Load(), merges.Load())
			}
			if calls := readFakeCalls(t, logPath); strings.TrimPrefix(strings.Join(calls, ","), "scoop config proxy,") != tc.call {
				t.Fatalf("calls=%q want %q", calls, tc.call)
			}
		})
	}
}

func TestRefreshBeforePersonalSelection(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	logPath := installFakeTools(t)
	f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("\n[bucket]\nname = \"personal\"\nprefer_personal = true\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "buckets", "personal")
	writeStatusRepo(t, dir, "ref: refs/heads/main", "main", strings.Repeat("1", 40), strings.Repeat("2", 40))
	writeCLIFile(t, filepath.Join(dir, "bucket", "other.json"), "{}")
	stubStatusGit(t, func(wd string, args ...string) (string, error) {
		switch args[0] {
		case "fetch", "status":
			return "", nil
		case "log":
			return strings.Repeat("2", 40), nil
		case "merge":
			return "", os.WriteFile(filepath.Join(wd, "bucket", "demo.json"), []byte("{}"), 0600)
		}
		return "", errors.New("unexpected git call")
	})
	_, stderr, code := runCLI(t, "--config", cfg, "install", "demo")
	if code != 0 || !strings.HasSuffix(strings.Join(readFakeCalls(t, logPath), ","), "scoop install personal/demo") {
		t.Fatalf("code=%d stderr=%s calls=%v", code, stderr, readFakeCalls(t, logPath))
	}
}

func TestSkipAutomaticBucketRefresh(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	installFakeTools(t)
	dir := filepath.Join(root, "buckets", "main")
	sha := strings.Repeat("1", 40)
	writeStatusRepo(t, dir, "ref: refs/heads/main", "main", sha, sha)
	writeStatusApp(t, root, "demo", "1.0", "2.0", "main")
	var calls atomic.Int32
	stubStatusGit(t, func(dir string, args ...string) (string, error) { calls.Add(1); return "", nil })
	for _, args := range [][]string{
		{"search", "demo", "--json"}, {"info", "demo", "--json"}, {"list", "--outdated", "--json"},
		{"search", "demo", "--no-update"}, {"info", "demo", "--no-update"}, {"list", "--outdated", "--no-update"},
		{"list"}, {"install", "demo", "--no-update"}, {"install", "https://example.invalid/demo.json", "local.json"},
		{"update", "--all", "--no-update"}, {"update", "demo", "--no-update"},
	} {
		if out, stderr, code := runCLI(t, append([]string{"--config", cfg}, args...)...); code != 0 || calls.Load() != 0 {
			t.Fatalf("%v: code=%d stdout=%s stderr=%s git=%d", args, code, out, stderr, calls.Load())
		}
	}
	fetch := filepath.Join(dir, ".git", "FETCH_HEAD")
	writeCLIFile(t, fetch, sha+"\t\tbranch 'main'\n")
	runCLI(t, "--config", cfg, "search", "demo")
	if calls.Load() != 0 {
		t.Fatal("repeated fetch within one minute")
	}
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(fetch, old, old); err != nil {
		t.Fatal(err)
	}
	runCLI(t, "--config", cfg, "search", "demo")
	if calls.Load() != 1 {
		t.Fatal("expired fetch was reused")
	}
}
