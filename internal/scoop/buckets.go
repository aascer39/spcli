package scoop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	names, err := s.bucketNamesChecked()
	if err != nil {
		return nil, err
	}
	out := make([]BucketInfo, 0, len(names))
	for _, name := range names {
		info, err := s.bucketInfo(name)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// bucketNamesChecked enumerates registered bucket directories, following
// links only to determine whether the entry is a directory. It is shared by
// bucket list and info so both report the same set of buckets and errors.
func (s *Scoop) bucketNamesChecked() ([]string, error) {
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
	manifests, err := countBucketManifests(manifestsDir)
	if err != nil {
		return BucketInfo{}, err
	}
	info := BucketInfo{Name: name, Path: dir, Manifests: manifests}

	_, gitErr := localStat(filepath.Join(dir, ".git"))
	switch {
	case gitErr == nil:
		info.Git = true
		out, err := bucketGit(s, dir, "config", "remote.origin.url")
		if err == nil && strings.TrimSpace(out) != "" {
			info.Source = strings.TrimSpace(out)
		} else {
			info.SourceUnknown = true
		}
		out, err = bucketGit(s, dir, "log", "--format=%aI", "-n", "1")
		if err == nil && strings.TrimSpace(out) != "" {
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
	info, err := localLstat(root)
	if err != nil {
		return err
	}
	walkRoot := root
	if !info.IsDir() {
		st, statErr := localStat(root)
		if statErr != nil {
			return statErr
		}
		if !st.IsDir() {
			return fmt.Errorf("%s 不是目录", root)
		}
		resolved := resolveLink(root)
		if resolved == "" {
			return fmt.Errorf("无法解析链接 %s", root)
		}
		walkRoot = resolved
	}
	return localWalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != walkRoot && d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 && d.IsDir() {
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
		return fn(orig, d, nil)
	})
}

func countBucketManifests(dir string) (int, error) {
	count := 0
	err := walkRootNoFollowLinks(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir {
				switch strings.ToLower(d.Name()) {
				case ".git", "deprecated":
					return fs.SkipDir
				}
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".json") {
			count++
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("统计 bucket 清单 %s 失败: %w", dir, err)
	}
	return count, nil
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
