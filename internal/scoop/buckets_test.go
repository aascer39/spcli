package scoop

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeDirLink(t *testing.T, link, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestListBucketsAndInfoLinkedRoots(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()

	modernTarget := t.TempDir()
	writeFile(t, filepath.Join(modernTarget, "bucket", "a.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(modernTarget, "bucket", "nested", "b.json"), `{"version":"2"}`)
	writeFile(t, filepath.Join(modernTarget, "bucket", "deprecated", "old.json"), `{"version":"0"}`)
	modernLink := filepath.Join(root, "buckets", "linkedmodern")
	makeDirLink(t, modernLink, modernTarget)

	legacyTarget := t.TempDir()
	writeFile(t, filepath.Join(legacyTarget, "nested", "sample.json"), `{"version":"3"}`)
	writeFile(t, filepath.Join(legacyTarget, "deprecated", "old.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(legacyTarget, ".git", "hidden.json"), `{"version":"1"}`)
	legacyLink := filepath.Join(root, "buckets", "linkedlegacy")
	makeDirLink(t, legacyLink, legacyTarget)

	// A nested link must not be followed recursively.
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.json"), `{"version":"9"}`)
	makeDirLink(t, filepath.Join(legacyTarget, "linkednested"), outside)
	makeDirLink(t, filepath.Join(legacyTarget, "directory.JSON"), outside)

	s := &Scoop{Root: root}
	infos, err := s.ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 || infos[0].Name != "linkedlegacy" || infos[1].Name != "linkedmodern" {
		t.Fatalf("infos = %+v, want linkedlegacy and linkedmodern", infos)
	}
	if infos[0].Manifests != 1 || infos[0].Path != legacyLink {
		t.Errorf("linkedlegacy = %+v, want 1 manifest at original path %q", infos[0], legacyLink)
	}
	if infos[1].Manifests != 2 || infos[1].Path != modernLink {
		t.Errorf("linkedmodern = %+v, want 2 manifests at original path %q", infos[1], modernLink)
	}

	sample := s.Info("sample")
	if sample.ManifestStatus != "ok" || sample.ManifestSource != "linkedlegacy" || sample.ManifestVersion != "3" {
		t.Errorf("sample info = %+v", sample)
	}
	if want := filepath.Join(legacyLink, "nested", "sample.json"); sample.ManifestPath != want {
		t.Errorf("sample ManifestPath = %q, want original path %q", sample.ManifestPath, want)
	}
	nested := s.Info("b")
	if nested.ManifestStatus != "ok" || nested.ManifestSource != "linkedmodern" || nested.ManifestVersion != "2" {
		t.Errorf("b info = %+v", nested)
	}
	if want := filepath.Join(modernLink, "bucket", "nested", "b.json"); nested.ManifestPath != want {
		t.Errorf("b ManifestPath = %q, want original path %q", nested.ManifestPath, want)
	}
	if secret := s.Info("secret"); secret.ManifestStatus != "missing" {
		t.Errorf("nested link was followed: %+v", secret)
	}
}

func BenchmarkCountBucketManifests(b *testing.B) {
	dir := b.TempDir()
	const manifests = 2000
	for i := range manifests {
		subdir := filepath.Join(dir, fmt.Sprintf("group-%02d", i/100))
		writeFile(b, filepath.Join(subdir, fmt.Sprintf("tool-%04d.json", i)), `{"version":"1"}`)
	}
	b.ReportAllocs()
	for b.Loop() {
		count, err := countBucketManifests(dir)
		if err != nil || count != manifests {
			b.Fatalf("count = %d, %v; want %d", count, err, manifests)
		}
	}
}

func TestListBucketsBrokenLinkReported(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(root, "buckets", "broken")
	makeDirLink(t, link, target)
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}

	s := &Scoop{Root: root}
	if _, err := s.ListBuckets(); err == nil {
		t.Fatal("broken bucket link should be reported as an error")
	}
	if res := s.Info("app"); res.ManifestStatus != "error" || res.ManifestError == "" {
		t.Errorf("info with broken bucket link = %+v, want manifest error", res)
	}
}

func TestListBucketsDanglingModernLinkNotCountedAsLegacy(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	bucketDir := filepath.Join(root, "buckets", "brokenmodern")
	writeFile(t, filepath.Join(bucketDir, "legacy.json"), `{"version":"1"}`)
	target := t.TempDir()
	modern := filepath.Join(bucketDir, "bucket")
	makeDirLink(t, modern, target)
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}

	s := &Scoop{Root: root}
	if _, err := s.ListBuckets(); err == nil {
		t.Fatal("dangling modern bucket link should fail instead of counting legacy JSON")
	}
	if res := s.Info("legacy"); res.ManifestStatus != "error" || res.ManifestError == "" {
		t.Errorf("info with dangling modern link = %+v, want manifest error", res)
	}
}

func TestListBucketsModernDirStatErrorNotCountedAsLegacy(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	bucketDir := filepath.Join(root, "buckets", "perm")
	writeFile(t, filepath.Join(bucketDir, "legacy.json"), `{"version":"1"}`)
	modern := filepath.Join(bucketDir, "bucket")

	origStat := localStat
	t.Cleanup(func() { localStat = origStat })
	localStat = func(p string) (os.FileInfo, error) {
		if p == modern {
			return nil, fs.ErrPermission
		}
		return origStat(p)
	}

	if _, err := (&Scoop{Root: root}).ListBuckets(); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("ListBuckets err = %v, want wrapped permission error", err)
	}
}

func TestListBucketsModernLegacyPlainAndCounts(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()

	// Modern layout: only bucket/ is counted; .git/ and deprecated/ excluded.
	mainDir := filepath.Join(root, "buckets", "main")
	writeFile(t, filepath.Join(mainDir, ".git", "config"), "[core]\n")
	writeFile(t, filepath.Join(mainDir, "bucket", "a.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(mainDir, "bucket", "nested", "b.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(mainDir, "bucket", "deprecated", "old.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(mainDir, "bucket", ".git", "hidden.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(mainDir, "bucket", "notes.txt"), "ignored")
	writeFile(t, filepath.Join(mainDir, "rootonly.json"), `{"version":"1"}`)

	// Legacy layout: manifests live in the bucket root; still exclude
	// .git/ and deprecated/. Official counts 0 here because it only looks in
	// <bucket>/bucket.
	legacyDir := filepath.Join(root, "buckets", "legacy")
	writeFile(t, filepath.Join(legacyDir, ".git", "config"), "[core]\n")
	writeFile(t, filepath.Join(legacyDir, "a.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(legacyDir, "sub", "b.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(legacyDir, "deprecated", "old.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(legacyDir, ".git", "inside.json"), `{"version":"1"}`)

	// Plain directory without .git.
	plainDir := filepath.Join(root, "buckets", "plain")
	writeFile(t, filepath.Join(plainDir, "bucket", "p.json"), `{"version":"1"}`)

	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	var callsMu sync.Mutex
	var calls []string
	bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
		callsMu.Lock()
		calls = append(calls, filepath.Base(dir)+" "+strings.Join(args, " "))
		callsMu.Unlock()
		switch args[0] {
		case "config":
			return "https://example.com/main.git", nil
		case "log":
			return "2026-12-20T23:04:59+08:00", nil
		}
		return "", errors.New("unexpected git command")
	}

	s := &Scoop{Root: root}
	infos, err := s.ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 3 {
		t.Fatalf("infos = %+v, want 3", infos)
	}
	byName := map[string]BucketInfo{}
	for _, info := range infos {
		byName[info.Name] = info
	}
	if infos[0].Name != "legacy" || infos[1].Name != "main" || infos[2].Name != "plain" {
		t.Errorf("order = %v, want [legacy main plain]", []string{infos[0].Name, infos[1].Name, infos[2].Name})
	}

	m := byName["main"]
	if !m.Git || m.Source != "https://example.com/main.git" || m.SourceUnknown || m.UpdatedUnknown ||
		m.Manifests != 2 || m.Path != mainDir {
		t.Errorf("main = %+v", m)
	}
	if want, _ := time.Parse(time.RFC3339, "2026-12-20T23:04:59+08:00"); !m.Updated.Equal(want) {
		t.Errorf("main updated = %v, want %v", m.Updated, want)
	}

	l := byName["legacy"]
	if !l.Git || l.Manifests != 2 || l.SourceUnknown || l.UpdatedUnknown {
		t.Errorf("legacy = %+v, want 2 manifests from legacy root", l)
	}

	p := byName["plain"]
	if p.Git || p.SourceUnknown || p.UpdatedUnknown || p.Manifests != 1 {
		t.Errorf("plain = %+v", p)
	}
	if p.Source != friendlyPath(plainDir) || p.Updated.IsZero() {
		t.Errorf("plain source/updated = %q / %v", p.Source, p.Updated)
	}

	for _, c := range calls {
		if strings.Contains(c, "fetch") || strings.Contains(c, "pull") || strings.Contains(c, "scoop") {
			t.Errorf("unexpected git call %q", c)
		}
	}
}

func TestListBucketsGitFailuresMarkUnknownNotDirTime(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "broken")
	writeFile(t, filepath.Join(dir, ".git", "config"), "[core]\n")
	writeFile(t, filepath.Join(dir, "bucket", "a.json"), `{"version":"1"}`)

	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
		if args[0] == "config" {
			return "", errors.New("git missing")
		}
		return "not-a-date", nil
	}

	s := &Scoop{Root: root}
	infos, err := s.ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 {
		t.Fatalf("infos = %+v", infos)
	}
	info := infos[0]
	if !info.Git || !info.SourceUnknown || !info.UpdatedUnknown {
		t.Errorf("info = %+v, want git with unknown source/updated", info)
	}
	if !info.Updated.IsZero() {
		t.Errorf("Updated = %v, must not fall back to directory time", info.Updated)
	}
}

func TestListBucketsMissingEmptyAndUnreadable(t *testing.T) {
	isolateScoopEnv(t)

	missingRoot := t.TempDir()
	s := &Scoop{Root: missingRoot}
	infos, err := s.ListBuckets()
	if err != nil {
		t.Fatalf("missing buckets dir should be empty list: %v", err)
	}
	if infos == nil || len(infos) != 0 {
		t.Errorf("infos = %#v, want non-nil empty", infos)
	}

	emptyRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(emptyRoot, "buckets"), 0o755); err != nil {
		t.Fatal(err)
	}
	infos, err = (&Scoop{Root: emptyRoot}).ListBuckets()
	if err != nil || infos == nil || len(infos) != 0 {
		t.Errorf("empty buckets dir = %#v, err=%v", infos, err)
	}

	badRoot := t.TempDir()
	writeFile(t, filepath.Join(badRoot, "buckets"), "not a directory")
	if _, err := (&Scoop{Root: badRoot}).ListBuckets(); err == nil {
		t.Fatal("unreadable buckets dir should fail")
	}
}

func TestFriendlyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	if got := friendlyPath(filepath.Join(home, "scoop", "buckets", "main")); got != "~"+string(filepath.Separator)+filepath.Join("scoop", "buckets", "main") {
		t.Errorf("friendlyPath under home = %q", got)
	}
	other := filepath.Join(t.TempDir(), "other")
	if got := friendlyPath(other); got != other {
		t.Errorf("friendlyPath outside home = %q, want %q", got, other)
	}
}

func TestParseGitOriginURL(t *testing.T) {
	cases := []struct {
		name string
		cfg  string
		want string
		ok   bool
	}{
		{
			name: "basic",
			cfg:  "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = https://github.com/a/b.git\n",
			want: "https://github.com/a/b.git",
			ok:   true,
		},
		{
			name: "quoted with comment and CRLF",
			cfg:  "[remote \"origin\"]\r\n\turl = \"https://example.com/a#b\" ; trailing\r\n",
			want: "https://example.com/a#b",
			ok:   true,
		},
		{
			name: "duplicate last wins",
			cfg:  "[remote \"origin\"]\n\turl = https://old.example/a\n[remote \"origin\"]\n\turl = https://new.example/b\n",
			want: "https://new.example/b",
			ok:   true,
		},
		{
			name: "unquoted hash is a comment",
			cfg:  "[remote \"origin\"]\n\turl = https://example.com/a#frag\n",
			want: "https://example.com/a",
			ok:   true,
		},
		{
			name: "other remote ignored",
			cfg:  "[remote \"upstream\"]\n\turl = https://up.example/a\n",
			ok:   false,
		},
		{
			name: "empty url",
			cfg:  "[remote \"origin\"]\n\turl =\n",
			ok:   false,
		},
	}
	for _, tc := range cases {
		got, ok := parseGitOriginURL([]byte(tc.cfg))
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: parseGitOriginURL = %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestListBucketsReadsOriginConfigWithoutGitSubprocess(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main")
	writeFile(t, filepath.Join(dir, ".git", "config"),
		"[core]\n\tbare = false\n[remote \"origin\"]\n\turl = https://example.com/main.git\n")
	writeFile(t, filepath.Join(dir, "bucket", "a.json"), `{"version":"1"}`)

	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	var calls []string
	bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "config" {
			return "", errors.New("config should be read from .git/config")
		}
		return "2026-12-20T23:04:59+08:00", nil
	}

	infos, err := (&Scoop{Root: root}).ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Source != "https://example.com/main.git" || infos[0].SourceUnknown {
		t.Fatalf("infos = %+v", infos)
	}
	if len(calls) != 1 || calls[0] != "log --format=%aI -n 1" {
		t.Errorf("git calls = %v, want only git log", calls)
	}
}

func writeLooseCommit(t *testing.T, gitDir, authorDate string) string {
	t.Helper()
	body := "tree 0123456789012345678901234567890123456789\n" +
		"author Test <test@example.com> " + authorDate + "\n" +
		"committer Test <test@example.com> " + authorDate + "\n\n" +
		"commit message\n"
	raw := append([]byte("commit "+strconv.Itoa(len(body))+"\x00"), []byte(body)...)
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(raw)
	sha := hex.EncodeToString(sum[:])
	p := filepath.Join(gitDir, "objects", sha[:2], sha[2:])
	writeFile(t, p, buf.String())
	return sha
}

func TestListBucketsReadsLooseCommitWithoutGitSubprocess(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main")
	gitDir := filepath.Join(dir, ".git")
	writeFile(t, filepath.Join(gitDir, "config"),
		"[core]\n[remote \"origin\"]\n\turl = https://example.com/main.git\n")
	writeFile(t, filepath.Join(dir, "bucket", "a.json"), `{"version":"1"}`)
	sha := writeLooseCommit(t, gitDir, "1797856098 +0800")
	writeFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/master\n")
	writeFile(t, filepath.Join(gitDir, "refs", "heads", "master"), sha+"\n")

	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
		t.Errorf("unexpected git subprocess: %v", args)
		return "", errors.New("no subprocess expected")
	}

	infos, err := (&Scoop{Root: root}).ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 {
		t.Fatalf("infos = %+v", infos)
	}
	want := time.Unix(1797856098, 0)
	if !infos[0].Updated.Equal(want) || infos[0].UpdatedUnknown {
		t.Errorf("Updated = %v, want %v", infos[0].Updated, want)
	}
	if infos[0].Source != "https://example.com/main.git" {
		t.Errorf("Source = %q", infos[0].Source)
	}
}

func TestListBucketsFallsBackToGitForPackedHead(t *testing.T) {
	isolateScoopEnv(t)
	root := t.TempDir()
	dir := filepath.Join(root, "buckets", "main")
	gitDir := filepath.Join(dir, ".git")
	writeFile(t, filepath.Join(gitDir, "config"),
		"[remote \"origin\"]\n\turl = https://example.com/main.git\n")
	writeFile(t, filepath.Join(dir, "bucket", "a.json"), `{"version":"1"}`)
	writeFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/master\n")
	writeFile(t, filepath.Join(gitDir, "packed-refs"), "# pack-refs\n0123456789012345678901234567890123456789 refs/heads/master\n")

	orig := bucketGit
	t.Cleanup(func() { bucketGit = orig })
	var calls []string
	bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "2026-12-20T23:04:59+08:00", nil
	}

	infos, err := (&Scoop{Root: root}).ListBuckets()
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "log --format=%aI -n 1" {
		t.Errorf("git calls = %v, want only git log fallback", calls)
	}
	want, _ := time.Parse(time.RFC3339, "2026-12-20T23:04:59+08:00")
	if len(infos) != 1 || !infos[0].Updated.Equal(want) {
		t.Errorf("infos = %+v", infos)
	}
}
