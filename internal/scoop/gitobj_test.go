package scoop

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitRefPermissionErrorDoesNotUseStalePackedRef(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "packed-refs"), strings.Repeat("a", 40)+" refs/heads/main\n")
	path := filepath.Join(dir, "refs", "heads", "main")
	orig := localReadFile
	t.Cleanup(func() { localReadFile = orig })
	localReadFile = func(p string) ([]byte, error) {
		if p == path {
			return nil, os.ErrPermission
		}
		return orig(p)
	}
	if sha, ok := gitResolveRef(dir, "refs/heads/main", 0); ok {
		t.Fatalf("read stale ref %q", sha)
	}
}

func TestGitConfigNeedsGit(t *testing.T) {
	for _, extra := range []string{
		"[include]\npath = extra.cfg",
		"[includeIf \"gitdir:*/main/\"]\npath = extra.cfg",
		"url = https://host/part\\\nnext",
		"url = file:\\\\example",
		"url = \"a\\q\"",
		"[remote.origin]\nurl = override",
		"[extensions]\nworktreeConfig = true",
	} {
		if s, ok := parseGitOriginURL([]byte("[remote \"origin\"]\nurl = first\n" + extra)); ok {
			t.Errorf("config %q unexpectedly resolved to %q", extra, s)
		}
	}
}

// The fixture has one target at the end of a large sorted v2 index.
func BenchmarkListBucketsPackIndex(b *testing.B) {
	const n = 200000
	data := make([]byte, 1032+n*28+40)
	copy(data, "\xfftOc\x00\x00\x00\x02")
	for i := range 256 {
		binary.BigEndian.PutUint32(data[8+i*4:], n)
	}
	target := make([]byte, 20)
	for i := range n {
		binary.BigEndian.PutUint32(target[16:], uint32(i))
		copy(data[1032+i*20:], target)
	}
	binary.BigEndian.PutUint32(data[1032+n*24+(n-1)*4:], 12)
	path := filepath.Join(b.TempDir(), "test.idx")
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if off, ok := findPackOffset(path, target, len(target)); !ok || off != 12 {
			b.Fatalf("offset %d, %v", off, ok)
		}
	}
}

func TestListBucketsReadsPackedCommitNatively(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	isolateScoopEnv(t)
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main")
	bucketDir := filepath.Join(dir, "bucket")
	if err := os.MkdirAll(bucketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bucketDir, "a.json"), `{"version":"1"}`)

	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitPath, args...)
		cmd.Dir = dir
		for _, v := range os.Environ() {
			if !strings.HasPrefix(strings.ToUpper(v), "GIT_") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_DATE=2020-01-02T03:04:05+0530", "GIT_COMMITTER_DATE=2021-02-03T04:05:06+0000")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	runGit("init", "-q", "--template=")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	runGit("remote", "add", "origin", "https://example.com/main.git")
	runGit("add", "bucket/a.json")
	runGit("commit", "-qm", "initial")
	// Force an ordinary packed commit. Delta fallback is tested separately.
	runGit("repack", "-adq", "--window=0")
	runGit("prune-packed", "-q")

	wantStr := bytes.TrimSpace([]byte(runGit("log", "-1", "--format=%aI")))
	want, err := time.Parse(time.RFC3339, string(wantStr))
	if err != nil {
		t.Fatal(err)
	}

	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
		t.Errorf("unexpected git subprocess: %v", args)
		return "", os.ErrInvalid
	}

	infos, err := (&Scoop{Root: root}).ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 {
		t.Fatalf("infos = %+v", infos)
	}
	if infos[0].Updated.Format(time.RFC3339) != want.Format(time.RFC3339) || infos[0].UpdatedUnknown {
		t.Errorf("Updated = %v, want %v", infos[0].Updated, want)
	}
	if infos[0].Source != "https://example.com/main.git" {
		t.Errorf("Source = %q", infos[0].Source)
	}

	writeFile(t, filepath.Join(dir, ".git", "override.cfg"), "[remote \"origin\"]\nurl = https://example.invalid/override\n")
	runGit("config", "include.path", "override.cfg")
	wantURL := strings.TrimSpace(runGit("config", "remote.origin.url"))
	calls := 0
	bucketGit = func(_ *Scoop, _ string, args ...string) (string, error) {
		calls++
		if args[0] != "config" {
			t.Errorf("unexpected git %v", args)
		}
		return runGit(args...), nil
	}
	info, err := (&Scoop{Root: root}).bucketInfo("main")
	if err != nil || calls != 1 || info.Source != wantURL || wantURL != "https://example.invalid/override" {
		t.Fatalf("source %q want %q, calls=%d err=%v", info.Source, wantURL, calls, err)
	}
}

func TestListBucketsFallsBackForUnsupportedGitLayouts(t *testing.T) {
	isolateScoopEnv(t)
	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	for _, kind := range []string{"worktree", "delta", "truncated", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "buckets", "main")
			writeFile(t, filepath.Join(dir, "bucket", "sample.json"), "{}")
			git := filepath.Join(dir, ".git")
			if kind == "worktree" {
				writeFile(t, git, "gitdir: ../common/worktrees/main\n")
			} else {
				writeFile(t, filepath.Join(git, "config"), "[remote \"origin\"]\nurl = local\n")
				writeFile(t, filepath.Join(git, "HEAD"), strings.Repeat("0", 40))
				idx := make([]byte, 1032+28+40)
				copy(idx, "\xfftOc\x00\x00\x00\x02")
				for i := range 256 {
					binary.BigEndian.PutUint32(idx[8+i*4:], 1)
				}
				binary.BigEndian.PutUint32(idx[1056:], 12)
				base := filepath.Join(git, "objects", "pack", "sample")
				writeFile(t, base+".idx", string(idx))
				hdr := map[string]string{"delta": "\x70", "truncated": "\x90", "oversize": "\x90\xff\xff\x7f"}[kind]
				writeFile(t, base+".pack", "PACK\x00\x00\x00\x02\x00\x00\x00\x01"+hdr)
			}
			var calls []string
			bucketGit = func(_ *Scoop, _ string, args ...string) (string, error) {
				calls = append(calls, args[0])
				if args[0] == "config" {
					return "remote", nil
				}
				return "2020-01-02T03:04:05+05:30", nil
			}
			info, err := (&Scoop{Root: root}).bucketInfo("main")
			want := "log"
			if kind == "worktree" {
				want = "config log"
			}
			if err != nil || info.UpdatedUnknown || info.SourceUnknown || strings.Join(calls, " ") != want {
				t.Fatalf("%s: %+v %v calls=%v", kind, info, err, calls)
			}
		})
	}
}
