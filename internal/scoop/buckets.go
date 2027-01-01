package scoop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// BucketInfo describes one locally installed bucket. It only uses local data:
// git config/log for Git repositories and the local directory for plain
// folders. SourceUnknown/UpdatedUnknown mark values that could not be
// determined without guessing.
type BucketInfo struct {
	Name           string
	Path           string
	Git            bool
	Source         string
	SourceUnknown  bool
	Updated        time.Time
	UpdatedUnknown bool
	Manifests      int
	ManifestTime   time.Duration `json:"-"`
	MetadataTime   time.Duration `json:"-"`
}

// bucketGit runs a read-only local git command for bucket inspection. It is a
// variable so tests can stub git without creating real repositories.
var bucketGit = func(s *Scoop, dir string, args ...string) (string, error) {
	if s.Runner == nil {
		return "", fmt.Errorf("git runner unavailable")
	}
	return s.Runner.RunDir(dir, "git", args...)
}

// ListBuckets lists local buckets in stable name order, reporting their
// source, update time and active manifest count. It never fetches or pulls.
func (s *Scoop) ListBuckets() ([]BucketInfo, error) {
	names, err := s.BucketNamesChecked()
	if err != nil {
		return nil, err
	}
	out := make([]BucketInfo, len(names))
	errs := make([]error, len(names))
	runParallel(len(names), func(i int) {
		out[i], errs[i] = s.bucketInfo(names[i])
	})
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// BucketNamesChecked enumerates registered bucket directories, following
// links only to determine whether the entry is a directory. It is shared by
// bucket list, status and info so both report the same set of buckets and errors.
func (s *Scoop) BucketNamesChecked() ([]string, error) {
	dir := s.BucketsDir()
	st, err := localStat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取 buckets 目录 %s 失败: %w", dir, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("读取 buckets 目录 %s 失败: 不是目录", dir)
	}
	entries, err := localReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取 buckets 目录 %s 失败: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		ok, err := bucketEntryIsDir(dir, e)
		if err != nil {
			return nil, err
		}
		if ok {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func bucketEntryIsDir(parent string, e fs.DirEntry) (bool, error) {
	if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		p := filepath.Join(parent, e.Name())
		st, err := localStat(p)
		if err != nil {
			return false, fmt.Errorf("读取 bucket 链接 %s 失败: %w", p, err)
		}
		return st.IsDir(), nil
	}
	return e.IsDir(), nil
}

func (s *Scoop) bucketInfo(name string) (BucketInfo, error) {
	dir := s.BucketDir(name)
	manifestsDir, err := s.manifestsDirChecked(name)
	if err != nil {
		return BucketInfo{}, err
	}
	start := time.Now()
	manifests, err := countBucketManifests(manifestsDir)
	if err != nil {
		return BucketInfo{}, err
	}
	info := BucketInfo{Name: name, Path: dir, Manifests: manifests}

	metadataStart := time.Now()
	_, gitErr := localStat(filepath.Join(dir, ".git"))
	switch {
	case gitErr == nil:
		info.Git = true
		// Read remote.origin.url straight from .git/config. Most buckets have a
		// plain config file, so this avoids a git subprocess per bucket; unusual
		// layouts (gitfile/worktree, includes) still fall back to git.
		if url, ok := readGitOriginURL(dir); ok {
			info.Source = url
		} else if out, err := bucketGit(s, dir, "config", "remote.origin.url"); err == nil && strings.TrimSpace(out) != "" {
			info.Source = strings.TrimSpace(out)
		} else {
			info.SourceUnknown = true
		}
		if t, ok := readGitCommitAuthorTime(dir); ok {
			info.Updated = t
		} else if out, err := bucketGit(s, dir, "log", "--format=%aI", "-n", "1"); err == nil && strings.TrimSpace(out) != "" {
			if t, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(out)); parseErr == nil {
				info.Updated = t
			} else {
				info.UpdatedUnknown = true
			}
		} else {
			info.UpdatedUnknown = true
		}
	case errors.Is(gitErr, fs.ErrNotExist):
		// Plain directory bucket: the source is the local path and the
		// update time is the manifest directory's modification time.
		info.Source = friendlyPath(dir)
		fi, statErr := localStat(manifestsDir)
		if statErr == nil {
			info.Updated = fi.ModTime()
		} else if errors.Is(statErr, fs.ErrNotExist) {
			info.UpdatedUnknown = true
		} else {
			return BucketInfo{}, fmt.Errorf("读取 bucket %s 失败: %w", name, statErr)
		}
	default:
		return BucketInfo{}, fmt.Errorf("读取 bucket %s 的 .git 失败: %w", name, gitErr)
	}
	if s.Runner != nil && s.Runner.Verbose {
		info.ManifestTime = metadataStart.Sub(start)
		info.MetadataTime = time.Since(metadataStart)
	}
	return info, nil
}

// manifestsDirChecked resolves the directory holding a bucket's manifests.
// Modern buckets use <bucket>/bucket; legacy layouts use the bucket root. A
// stat error or a dangling modern bucket link is returned instead of silently
// falling back to legacy JSON in the bucket root.
func (s *Scoop) manifestsDirChecked(bucket string) (string, error) {
	dir := s.BucketDir(bucket)
	modern := filepath.Join(dir, "bucket")
	st, err := localStat(modern)
	return resolveManifestsDir(dir, modern, st, err)
}

func resolveManifestsDir(dir, modern string, st fs.FileInfo, err error) (string, error) {
	if err == nil {
		if st.IsDir() {
			return modern, nil
		}
		return dir, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("读取 bucket 清单目录 %s 失败: %w", modern, err)
	}
	lst, lerr := localLstat(modern)
	if lerr == nil {
		if lst.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return "", fmt.Errorf("读取 bucket 清单目录 %s 失败: 链接无法解析", modern)
		}
		return dir, nil
	}
	if !errors.Is(lerr, fs.ErrNotExist) {
		return "", fmt.Errorf("读取 bucket 清单目录 %s 失败: %w", modern, lerr)
	}
	return dir, nil
}

// walkRootNoFollowLinks walks root, resolving only root itself when it is a
// symlink/junction/reparse point so linked bucket roots work. Nested links are
// never followed recursively, and callback paths keep the original root prefix.
func walkRootNoFollowLinks(root string, fn fs.WalkDirFunc) error {
	walkRoot, err := resolveWalkRoot(root)
	if err != nil {
		return err
	}
	return localWalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != walkRoot && d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 && d.IsDir() {
			return fs.SkipDir
		}
		orig := p
		if walkRoot != root {
			rel, relErr := filepath.Rel(walkRoot, p)
			if relErr != nil {
				return relErr
			}
			if rel == "." {
				orig = root
			} else {
				orig = filepath.Join(root, rel)
			}
		}
		return fn(orig, d, err)
	})
}

func resolveWalkRoot(root string) (string, error) {
	info, err := localLstat(root)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return root, nil
	}
	st, err := localStat(root)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s 不是目录", root)
	}
	resolved := resolveLink(root)
	if resolved == "" {
		return "", fmt.Errorf("无法解析链接 %s", root)
	}
	return resolved, nil
}

func countBucketManifests(dir string) (int, error) {
	count, err := countManifestsInDir(dir)
	if err != nil {
		return 0, fmt.Errorf("统计 bucket 清单 %s 失败: %w", dir, err)
	}
	return count, nil
}

// Directory enumeration already gives us the names and types needed for a
// count. Build paths only when descending or checking a manifest link.
func countManifestsInDir(dir string) (int, error) {
	entries, err := localReadDir(dir)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		linked := entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0
		if entry.IsDir() {
			if linked || strings.EqualFold(name, ".git") || strings.EqualFold(name, "deprecated") {
				continue
			}
			n, err := countManifestsInDir(filepath.Join(dir, name))
			if err != nil {
				return 0, err
			}
			count += n
			continue
		}
		if !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		if linked {
			isDir, err := bucketEntryIsDir(dir, entry)
			if err != nil || isDir {
				continue
			}
		}
		count++
	}
	return count, nil
}

var gitConfigSectionRe = regexp.MustCompile(`^\[\s*([A-Za-z0-9-]+)(?:\s+"([^"\\]*)")?\s*\]\s*(?:[#;].*)?$`)

// readGitOriginURL reads remote.origin.url from a repository's config without
// spawning git. It returns false when the config cannot be read or has no
// non-empty origin url so callers can fall back to `git config`.
func readGitOriginURL(repoDir string) (string, bool) {
	gitDir, ok := resolveGitDir(repoDir)
	if !ok {
		return "", false
	}
	data, err := localReadFile(filepath.Join(gitDir, "config"))
	if err != nil {
		return "", false
	}
	return parseGitOriginURL(data)
}

// Only handle simple, self-contained configs. A later include or a
// worktree override can change the effective URL even after we found it.
func parseGitOriginURL(data []byte) (string, bool) {
	var url string
	var origin bool
	for raw := range strings.Lines(string(stripBOM(data))) {
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.ContainsRune(line, '\\') {
			return "", false
		}
		if line[0] == '[' {
			m := gitConfigSectionRe.FindStringSubmatch(line)
			if m == nil {
				return "", false
			}
			switch strings.ToLower(m[1]) {
			case "include", "includeif", "extensions":
				return "", false
			}
			origin = strings.EqualFold(m[1], "remote") && m[2] == "origin"
			continue
		}
		if !origin {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		if !ok {
			return "", false
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, "\"") {
			v, tail, closed := strings.Cut(value[1:], "\"")
			tail = strings.TrimSpace(tail)
			if !closed || (tail != "" && tail[0] != '#' && tail[0] != ';') {
				return "", false
			}
			value = v
		} else {
			if i := strings.IndexAny(value, "#;"); i >= 0 {
				value = value[:i]
			}
			if strings.ContainsRune(value, '"') {
				return "", false
			}
		}
		url = strings.TrimSpace(value)
	}
	return url, url != ""
}

func friendlyPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return path
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(path)
	rel, err := filepath.Rel(home, clean)
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return clean
	}
	if rel == "." {
		return "~"
	}
	return "~" + string(filepath.Separator) + rel
}
