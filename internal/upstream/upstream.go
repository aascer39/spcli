// Package upstream tracks manifests copied from other Scoop buckets so they
// can be refreshed when the upstream manifest changes.
package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aascer39/spcli/internal/github"
)

// MetadataDir is relative to the personal bucket repository root. It must not
// live under bucket/, otherwise Scoop would treat metadata files as manifests.
const MetadataDir = ".spcli/upstream"

// DefaultRef follows the repository's default branch via raw.githubusercontent.com.
const DefaultRef = "HEAD"

// Sync modes control how an upstream manifest is merged into the local one.
const (
	// SyncModeFull syncs the complete upstream manifest, including generated
	// version/url/hash fields.
	SyncModeFull = "full"
	// SyncModeScriptOnly syncs installation logic and other manifest fields
	// while preserving local version/url/hash values.
	SyncModeScriptOnly = "script-only"
	// DefaultSyncMode is used when metadata does not specify a sync mode.
	DefaultSyncMode = SyncModeScriptOnly
)

// NormalizeSyncMode validates a sync mode and returns the stored form.
// An empty mode means DefaultSyncMode (script-only).
func NormalizeSyncMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", DefaultSyncMode:
		return DefaultSyncMode, nil
	case SyncModeFull:
		return SyncModeFull, nil
	default:
		return "", fmt.Errorf("不支持的同步模式: %q（可选 script-only 或 full）", mode)
	}
}

// OfficialRepos maps well-known bucket names to their GitHub repositories.
var OfficialRepos = map[string]string{
	"main":         "ScoopInstaller/Main",
	"extras":       "ScoopInstaller/Extras",
	"versions":     "ScoopInstaller/Versions",
	"java":         "ScoopInstaller/Java",
	"sysinternals": "ScoopInstaller/Sysinternals",
	"nerd-fonts":   "matthewjberger/scoop-nerd-fonts",
}

// Source describes where a personal bucket manifest was copied from.
type Source struct {
	Bucket         string          `json:"bucket"`
	Repo           string          `json:"repo"`
	Ref            string          `json:"ref"`
	Path           string          `json:"path"`
	UpstreamSHA256 string          `json:"upstreamSha256"`
	SyncedAt       string          `json:"syncedAt,omitempty"`
	SyncMode       string          `json:"syncMode,omitempty"`
	Baseline       json.RawMessage `json:"baseline"`
}

// MetadataRelPath returns the repo-relative metadata path for app.
func MetadataRelPath(app string) string {
	return filepath.ToSlash(filepath.Join(MetadataDir, app+".json"))
}

// MetadataPath returns the absolute metadata path for app under repoDir.
func MetadataPath(repoDir, app string) string {
	return filepath.Join(repoDir, filepath.FromSlash(MetadataRelPath(app)))
}

// Hash returns the lowercase SHA256 hex digest of data.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Now returns the timestamp format stored in metadata.
func Now() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// OfficialRepo returns the built-in repository for a known bucket name.
func OfficialRepo(bucket string) (github.RepoRef, bool) {
	full, ok := OfficialRepos[strings.ToLower(strings.TrimSpace(bucket))]
	if !ok {
		return github.RepoRef{}, false
	}
	ref, err := github.ParseRepoRef(full)
	if err != nil {
		return github.RepoRef{}, false
	}
	return ref, true
}

// FetchManifest downloads app's manifest from an upstream bucket repository.
// Both the modern bucket/<app>.json layout and legacy root layout are tried.
func FetchManifest(proxy string, ref github.RepoRef, branch, app string) (data []byte, path string, err error) {
	if branch == "" {
		branch = DefaultRef
	}
	var notFound []error
	for _, p := range []string{"bucket/" + app + ".json", app + ".json"} {
		data, ferr := github.FetchRawFile(proxy, ref, branch, p)
		if ferr == nil {
			return data, p, nil
		}
		if !errors.Is(ferr, github.ErrNotFound) {
			return nil, "", ferr
		}
		notFound = append(notFound, ferr)
	}
	return nil, "", fmt.Errorf("在上游 %s 中找不到 %s 的清单: %w", ref.String(), app, errors.Join(notFound...))
}

// LoadAll reads every tracking metadata file under repoDir.
func LoadAll(repoDir string) (map[string]Source, error) {
	dir := filepath.Join(repoDir, filepath.FromSlash(MetadataDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]Source{}, nil
		}
		return nil, err
	}
	out := map[string]Source{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		app := strings.TrimSuffix(e.Name(), ".json")
		src, err := readSource(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("读取上游元数据 %s 失败: %w", e.Name(), err)
		}
		out[app] = src
	}
	return out, nil
}

// Names returns sorted tracked app names.
func Names(sources map[string]Source) []string {
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Load reads the tracking metadata for app. The bool reports whether it exists.
func Load(repoDir, app string) (Source, bool, error) {
	path := MetadataPath(repoDir, app)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return Source{}, false, nil
		}
		return Source{}, false, err
	}
	src, err := readSource(path)
	if err != nil {
		return Source{}, false, err
	}
	return src, true, nil
}

func readSource(path string) (Source, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Source{}, err
	}
	var src Source
	if err := json.Unmarshal(data, &src); err != nil {
		return Source{}, err
	}
	if src.Repo == "" || src.Path == "" {
		return Source{}, fmt.Errorf("元数据缺少 repo 或 path")
	}
	if src.Ref == "" {
		src.Ref = DefaultRef
	}
	mode, err := NormalizeSyncMode(src.SyncMode)
	if err != nil {
		return Source{}, err
	}
	src.SyncMode = mode
	if len(src.Baseline) == 0 {
		return Source{}, fmt.Errorf("元数据缺少 baseline")
	}
	return src, nil
}

// Save writes tracking metadata for app.
func Save(repoDir, app string, src Source) error {
	if src.Ref == "" {
		src.Ref = DefaultRef
	}
	mode, err := NormalizeSyncMode(src.SyncMode)
	if err != nil {
		return err
	}
	src.SyncMode = mode
	if len(src.Baseline) == 0 {
		return fmt.Errorf("baseline 不能为空")
	}
	if !json.Valid(src.Baseline) {
		return fmt.Errorf("baseline 不是合法 JSON")
	}
	path := MetadataPath(repoDir, app)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(src, "", "    ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

// NewSource builds tracking metadata from a freshly fetched upstream manifest.
func NewSource(bucket string, ref github.RepoRef, branch, path string, raw []byte) Source {
	if branch == "" {
		branch = DefaultRef
	}
	return Source{
		Bucket:         bucket,
		Repo:           ref.String(),
		Ref:            branch,
		Path:           path,
		UpstreamSHA256: Hash(raw),
		SyncedAt:       Now(),
		SyncMode:       DefaultSyncMode,
		Baseline:       append(json.RawMessage(nil), raw...),
	}
}
