package github

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// rawClients caches HTTP clients per proxy so sequential raw file downloads
// reuse connections (keep-alive) instead of doing a fresh handshake each time.
var rawClients sync.Map

func rawHTTPClient(proxy string) *http.Client {
	if c, ok := rawClients.Load(proxy); ok {
		return c.(*http.Client)
	}
	c := newHTTPClient(proxy, 30*time.Second)
	actual, _ := rawClients.LoadOrStore(proxy, c)
	return actual.(*http.Client)
}

// ErrNotFound is returned when a raw repository file does not exist.
var ErrNotFound = errors.New("上游文件不存在")

// FetchRawFile downloads a file from a GitHub repository at the given branch
// (or "HEAD" for the default branch) via raw.githubusercontent.com.
func FetchRawFile(proxy string, ref RepoRef, branch, path string) ([]byte, error) {
	return fetchRawFile("", proxy, ref, branch, path)
}

func fetchRawFile(baseURL, proxy string, ref RepoRef, branch, path string) ([]byte, error) {
	if baseURL == "" {
		baseURL = "https://raw.githubusercontent.com"
	}
	if branch == "" {
		branch = "HEAD"
	}
	segs := strings.Split(strings.Trim(path, "/"), "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/" + url.PathEscape(ref.Owner) + "/" +
		url.PathEscape(ref.Repo) + "/" + url.PathEscape(branch) + "/" + strings.Join(segs, "/")

	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "scoop-sp")
	if tok := githubToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := rawHTTPClient(proxy)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求上游文件失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s/%s %s@%s", ErrNotFound, ref.Owner, ref.Repo, path, branch)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			msg = ": " + msg
		}
		return nil, fmt.Errorf("下载上游文件失败: HTTP %d%s", resp.StatusCode, msg)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("读取上游文件失败: %w", err)
	}
	return data, nil
}
