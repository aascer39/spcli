package repo

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aascer39/spcli/internal/config"
	"github.com/aascer39/spcli/internal/execx"
)

// Repo manages the local clone of the personal bucket repository.
type Repo struct {
	Dir    string
	Remote string
	Branch string
	Runner *execx.Runner
}

func New(cfg *config.Config, r *execx.Runner) *Repo {
	return &Repo{
		Dir:    cfg.Bucket.LocalPath,
		Remote: cfg.Bucket.Repo,
		Branch: cfg.Bucket.Branch,
		Runner: r,
	}
}

func (r *Repo) Git(args ...string) (string, error) {
	return r.Runner.RunDir(r.Dir, "git", args...)
}

func (r *Repo) GitStream(args ...string) error {
	return r.Runner.StreamDir(r.Dir, "git", args...)
}

func (r *Repo) Exists() bool {
	st, err := os.Stat(filepath.Join(r.Dir, ".git"))
	return err == nil && st.IsDir()
}

// Ensure clones the repo if the local clone is missing.
func (r *Repo) Ensure() error {
	if r.Exists() {
		return nil
	}
	if r.Dir == "" {
		return fmt.Errorf("未配置 bucket.local_path")
	}
	if err := os.MkdirAll(filepath.Dir(r.Dir), 0o755); err != nil {
		return err
	}
	args := []string{"clone", "--branch", r.Branch, r.Remote, r.Dir}
	if err := r.Runner.Stream("git", args...); err != nil {
		return fmt.Errorf("克隆 %s 失败: %w", r.Remote, err)
	}
	return nil
}

// IsDirty reports whether the working tree has uncommitted changes.
func (r *Repo) IsDirty() (bool, error) {
	out, err := r.Git("status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// Pull fast-forwards the local branch, refusing to run on a dirty tree.
func (r *Repo) Pull() error {
	dirty, err := r.IsDirty()
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("仓库 %s 有未提交的改动，请先处理后再试", r.Dir)
	}
	if out, err := r.Git("pull", "--ff-only", "origin", r.Branch); err != nil {
		return fmt.Errorf("git pull 失败: %w\n%s", err, out)
	}
	return nil
}

// Fetch updates remote tracking refs without touching the working tree.
func (r *Repo) Fetch() error {
	if out, err := r.Git("fetch", "origin", r.Branch); err != nil {
		return fmt.Errorf("git fetch 失败: %w\n%s", err, out)
	}
	return nil
}

func (r *Repo) CurrentBranch() string {
	out, err := r.Git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (r *Repo) Head() string {
	out, err := r.Git("rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (r *Repo) RemoteHead() string {
	out, err := r.Git("rev-parse", "--short", "origin/"+r.Branch)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// HasChanges reports whether the working tree has any changes.
func (r *Repo) HasChanges() (bool, error) {
	return r.IsDirty()
}

func (r *Repo) Add(paths ...string) error {
	args := append([]string{"add", "--"}, paths...)
	if out, err := r.Git(args...); err != nil {
		return fmt.Errorf("git add 失败: %w\n%s", err, out)
	}
	return nil
}

func (r *Repo) Commit(msg string) error {
	if out, err := r.Git("commit", "-m", msg); err != nil {
		return fmt.Errorf("git commit 失败: %w\n%s", err, out)
	}
	return nil
}

func (r *Repo) Push() error {
	if err := r.GitStream("push", "origin", r.Branch); err != nil {
		return fmt.Errorf("git push 失败: %w", err)
	}
	return nil
}

// RestorePaths reverts tracked files to HEAD and removes untracked ones.
func (r *Repo) RestorePaths(paths ...string) {
	for _, p := range paths {
		if _, err := r.Git("ls-files", "--error-unmatch", p); err == nil {
			_, _ = r.Git("checkout", "--", p)
		} else {
			_ = os.Remove(filepath.Join(r.Dir, p))
		}
	}
}

// Lock is a simple cross-process lock stored in the temp directory.
type Lock struct {
	path string
}

// AcquireLock prevents concurrent mutating scoop-sp runs.
func AcquireLock() (*Lock, error) {
	path := filepath.Join(os.TempDir(), "scoop-sp.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			data, _ := os.ReadFile(path)
			pid := strings.TrimSpace(string(data))
			if pid != "" {
				if _, statErr := os.Stat(filepath.Join("/proc", pid)); statErr == nil {
					return nil, fmt.Errorf("另一个 scoop-sp 正在运行（pid %s）", pid)
				}
			}
			return nil, fmt.Errorf("另一个 scoop-sp 正在运行（如确认没有，请删除 %s）", path)
		}
		return nil, err
	}
	_, _ = f.WriteString(strconv.Itoa(os.Getpid()))
	_ = f.Close()
	return &Lock{path: path}, nil
}

func (l *Lock) Release() {
	if l != nil && l.path != "" {
		_ = os.Remove(l.path)
	}
}
