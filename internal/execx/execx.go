package execx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Runner wraps external process execution with proxy injection and verbose logging.
type Runner struct {
	Proxy   string
	Verbose bool
	Dir     string
	// Env holds extra environment overrides applied only to child processes.
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

func New() *Runner {
	return &Runner{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
}

func (r *Runner) env() []string {
	env := os.Environ()
	if p := strings.TrimSpace(r.Proxy); p != "" && p != "none" {
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			env = append(env, k+"="+p)
		}
	}
	// os/exec uses the last entry for duplicate environment keys.
	return append(env, r.Env...)
}

func (r *Runner) log(name string, args []string) {
	if r.Verbose {
		fmt.Fprintf(os.Stderr, "+ %s %s\n", name, strings.Join(args, " "))
	}
}

func (r *Runner) LookPath(name string) (string, bool) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	return p, true
}

// Run captures combined stdout/stderr.
func (r *Runner) Run(name string, args ...string) (string, error) {
	return r.RunDir(r.Dir, name, args...)
}

// RunDir captures combined stdout/stderr with an explicit working directory.
func (r *Runner) RunDir(dir, name string, args ...string) (string, error) {
	r.log(name, args)
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = r.env()
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}

// Stream passes stdout/stderr/stdin through to the user.
func (r *Runner) Stream(name string, args ...string) error {
	return r.StreamDir(r.Dir, name, args...)
}

// StreamDir passes stdout/stderr/stdin through with an explicit working directory.
func (r *Runner) StreamDir(dir, name string, args ...string) error {
	r.log(name, args)
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = r.env()
	cmd.Stdin = r.Stdin
	cmd.Stdout = r.Stdout
	cmd.Stderr = r.Stderr
	return cmd.Run()
}

// ExitCode extracts a process exit code, defaulting to 1.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return 1
}
