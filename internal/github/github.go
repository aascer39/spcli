// Package github provides a small GitHub Releases client used by
// `scoop-sp manifest add --github`.
package github

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aascer39/spcli/internal/execx"
)

// ErrUnsupported marks release layouts that scoop-sp cannot turn into a manifest
// automatically (for example an archive without a Windows executable).
var ErrUnsupported = errors.New("不支持的 GitHub Release 资产")

// RepoRef identifies a GitHub repository.
type RepoRef struct {
	Owner string
	Repo  string
}

func (r RepoRef) String() string {
	return r.Owner + "/" + r.Repo
}

var repoPartRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ParseRepoRef accepts owner/repo, GitHub HTTPS URLs and GitHub SSH URLs.
func ParseRepoRef(input string) (RepoRef, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return RepoRef{}, fmt.Errorf("GitHub 仓库不能为空")
	}

	switch {
	case strings.HasPrefix(s, "git@github.com:"):
		s = strings.TrimPrefix(s, "git@github.com:")
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return RepoRef{}, fmt.Errorf("解析 GitHub 仓库地址失败: %w", err)
		}
		if !strings.EqualFold(u.Host, "github.com") && !strings.EqualFold(u.Host, "www.github.com") {
			return RepoRef{}, fmt.Errorf("只支持 github.com 仓库地址: %s", input)
		}
		s = strings.Trim(u.Path, "/")
	default:
		s = strings.TrimPrefix(s, "www.github.com/")
		s = strings.TrimPrefix(s, "github.com/")
	}

	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return RepoRef{}, fmt.Errorf("GitHub 仓库格式应为 owner/repo 或 https://github.com/owner/repo")
	}
	owner, repo := parts[0], parts[1]
	if !repoPartRe.MatchString(owner) || !repoPartRe.MatchString(repo) {
		return RepoRef{}, fmt.Errorf("GitHub 仓库名不合法: %s/%s", owner, repo)
	}
	return RepoRef{Owner: owner, Repo: repo}, nil
}

// License is the subset of the GitHub license object we use.
type License struct {
	SPDXID string `json:"spdx_id"`
	Name   string `json:"name"`
}

// RepoInfo is the subset of GET /repos/{owner}/{repo} used by scoop-sp.
type RepoInfo struct {
	Name        string   `json:"name"`
	FullName    string   `json:"full_name"`
	Description string   `json:"description"`
	Homepage    string   `json:"homepage"`
	HTMLURL     string   `json:"html_url"`
	License     *License `json:"license"`
}

// Asset is one release asset.
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
}

// Release is the subset of GET /repos/{owner}/{repo}/releases/latest used by scoop-sp.
type Release struct {
	TagName    string  `json:"tag_name"`
	Name       string  `json:"name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// Client talks to the GitHub API, preferring `gh api` when configured and
// available, with a direct HTTP fallback.
type Client struct {
	Ref     RepoRef
	Runner  *execx.Runner
	UseGH   bool
	Proxy   string
	APIBase string
	HTTP    *http.Client

	apiOnce        sync.Once
	apiClient      *http.Client
	downloadOnce   sync.Once
	downloadClient *http.Client
}

// NewClient creates a client for ref.
func NewClient(runner *execx.Runner, useGH bool, ref RepoRef, proxy string) *Client {
	return &Client{
		Ref:    ref,
		Runner: runner,
		UseGH:  useGH,
		Proxy:  proxy,
	}
}

func newHTTPClient(proxy string, timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if p := strings.TrimSpace(proxy); p != "" && p != "none" {
		if pu, err := url.Parse(p); err == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	transport.MaxIdleConnsPerHost = 8
	return &http.Client{Timeout: timeout, Transport: transport}
}

func (c *Client) apiHTTPClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	c.apiOnce.Do(func() {
		c.apiClient = newHTTPClient(c.Proxy, 60*time.Second)
	})
	return c.apiClient
}

func (c *Client) downloadHTTPClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	c.downloadOnce.Do(func() {
		c.downloadClient = newHTTPClient(c.Proxy, 30*time.Minute)
	})
	return c.downloadClient
}

func (c *Client) apiGet(path string, v any) error {
	var ghErr error
	if c.UseGH && c.Runner != nil {
		if _, ok := c.Runner.LookPath("gh"); ok {
			out, err := c.Runner.Run("gh", "api", path)
			if err != nil {
				ghErr = err
			} else if out != "" {
				if jerr := json.Unmarshal([]byte(out), v); jerr == nil {
					return nil
				} else {
					ghErr = fmt.Errorf("解析 gh api 输出失败: %w", jerr)
				}
			}
		}
	}
	if err := c.httpGet(path, v); err != nil {
		if ghErr != nil {
			return fmt.Errorf("%w（gh api 也失败: %v）", err, ghErr)
		}
		return err
	}
	return nil
}

func (c *Client) httpGet(path string, v any) error {
	base := c.APIBase
	if base == "" {
		base = "https://api.github.com"
	}
	endpoint := strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "scoop-sp")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if tok := githubToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.apiHTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("请求 GitHub API 失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("读取 GitHub API 响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		hint := ""
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			hint = "（可能触发了 GitHub API 限流，请登录 gh 或稍后重试）"
		}
		return fmt.Errorf("GitHub API %s 返回 HTTP %d%s: %s", path, resp.StatusCode, hint, msg)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("解析 GitHub API 响应失败: %w", err)
	}
	return nil
}

func githubToken() string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// FetchRepo returns repository metadata.
func (c *Client) FetchRepo() (*RepoInfo, error) {
	var info RepoInfo
	if err := c.apiGet(fmt.Sprintf("repos/%s/%s", c.Ref.Owner, c.Ref.Repo), &info); err != nil {
		return nil, err
	}
	if info.Name == "" {
		info.Name = c.Ref.Repo
	}
	if info.HTMLURL == "" {
		info.HTMLURL = "https://github.com/" + c.Ref.String()
	}
	return &info, nil
}

// FetchLatestRelease returns the latest non-draft, non-prerelease release.
func (c *Client) FetchLatestRelease() (*Release, error) {
	var rel Release
	path := fmt.Sprintf("repos/%s/%s/releases/latest", c.Ref.Owner, c.Ref.Repo)
	if err := c.apiGet(path, &rel); err != nil {
		return nil, fmt.Errorf("读取最新 Release 失败: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("仓库 %s 的最新 Release 没有 tag_name", c.Ref)
	}
	return &rel, nil
}

// DownloadToFile downloads rawURL to dest and returns the lowercase SHA256 hex.
func (c *Client) DownloadToFile(rawURL, dest string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "scoop-sp")
	if tok := githubToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.downloadHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, 256<<10)
	_, copyErr := io.CopyBuffer(io.MultiWriter(f, h), resp.Body, buf)
	closeErr := f.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
