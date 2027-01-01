package scoop

import (
	"bytes"
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/aascer39/spcli/internal/manifest"
)

// Search returns manifests matching keyword.
// Name matches take priority; description, executable and shortcut matches
// are only returned when no name matches exist. bucket == "" searches all buckets.
// Manifests are filtered by filename before parsing, so a name query only
// parses candidate manifests.
// Manifests are read concurrently by a small worker pool.
func (s *Scoop) Search(keyword, bucket string) []manifest.Meta {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if isUNCPath(s.Root) || (bucket != "" &&
		(!filepath.IsLocal(bucket) || bucket == "." || strings.ContainsAny(bucket, `/\`))) {
		return nil
	}
	buckets := []string{bucket}
	if bucket == "" {
		buckets = s.Buckets()
	}

	var directories []searchDirectory
	var candidates []searchTask
	for _, b := range buckets {
		dir, err := s.manifestsDirChecked(b)
		if err != nil {
			continue
		}
		collectSearchDirectories(dir, b, &directories)
	}
	for _, dir := range directories {
		start := len(candidates)
		for _, file := range dir.files {
			name := searchAppName(file)
			if strings.Contains(strings.ToLower(name), kw) {
				candidates = append(candidates, searchTask{dir.bucket, name, filepath.Join(dir.path, file)})
			}
		}
		// Sort only matching filenames, preserving directory traversal order.
		slices.SortStableFunc(candidates[start:], func(a, b searchTask) int {
			return strings.Compare(a.name, b.name)
		})
	}
	nameMatches := parseSearchTasks(candidates, "", nil)
	if len(nameMatches) > 0 {
		slices.SortStableFunc(nameMatches, func(a, b manifest.Meta) int {
			return cmp.Compare(matchRank(a.Name, kw), matchRank(b.Name, kw))
		})
		return nameMatches
	}
	if kw == "" {
		return nil
	}

	// Skip corrupt name candidates already attempted above. Read bounded
	// batches in directory order so the limit is deterministic across workers.
	architecture := sync.OnceValue(s.searchArchitecture)
	const limit = 50
	var hits []manifest.Meta
	batch := make([]searchTask, 0, 128)
	for _, dir := range directories {
		// Sort by app name, so app precedes app-tools even though app.json
		// follows app-tools.json in directory order.
		slices.SortStableFunc(dir.files, func(a, b string) int {
			return strings.Compare(searchAppName(a), searchAppName(b))
		})
		for _, file := range dir.files {
			name := searchAppName(file)
			if strings.Contains(strings.ToLower(name), kw) {
				continue
			}
			batch = append(batch, searchTask{dir.bucket, name, filepath.Join(dir.path, file)})
			if len(batch) == cap(batch) {
				hits = append(hits, parseSearchTasks(batch, kw, architecture)...)
				if len(hits) >= limit {
					return hits[:limit]
				}
				batch = batch[:0]
			}
		}
	}
	hits = append(hits, parseSearchTasks(batch, kw, architecture)...)
	return hits[:min(len(hits), limit)]
}

type searchDirectory struct {
	bucket string
	path   string
	files  []string
}

type searchTask struct {
	bucket string
	name   string
	path   string
}

func collectSearchDirectories(dir, bucket string, out *[]searchDirectory) {
	entries, _ := localReadDir(dir)
	if len(entries) == 0 {
		return
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			files = append(files, entry.Name())
		}
	}
	if len(files) > 0 {
		*out = append(*out, searchDirectory{bucket, dir, files})
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			continue
		}
		if strings.EqualFold(entry.Name(), ".git") || strings.EqualFold(entry.Name(), "deprecated") {
			continue
		}
		collectSearchDirectories(filepath.Join(dir, entry.Name()), bucket, out)
	}
}

func searchAppName(file string) string {
	return file[:len(file)-len(".json")]
}

func parseSearchTasks(tasks []searchTask, needle string, architecture func() string) []manifest.Meta {
	if len(tasks) == 0 {
		return nil
	}
	out := make([]manifest.Meta, len(tasks))
	runParallel(len(tasks), func(j int) {
		t := tasks[j]
		data, err := localReadFile(t.path)
		if err != nil || (needle != "" && !mayContainSearchText(data, needle)) {
			return
		}
		var meta manifest.Meta
		if needle == "" {
			meta, err = manifest.ParseMeta(data)
			if err != nil {
				return
			}
		} else {
			var matched bool
			meta, matched = manifest.MatchSearchMeta(data, needle, architecture)
			if !matched {
				return
			}
		}
		meta.Name, meta.Bucket, meta.Path = t.name, t.bucket, t.path
		out[j] = meta
	})
	return slices.DeleteFunc(out, func(m manifest.Meta) bool { return m.Path == "" })
}

// The configured architecture takes precedence over the native Windows architecture.
func (s *Scoop) searchArchitecture() string {
	cfg := readScoopConfigForRoot(s.effectiveRoot())
	switch strings.ToLower(configString(cfg, "default_architecture")) {
	case "64bit", "64", "x64", "amd64", "x86_64", "x86-64":
		return "64bit"
	case "32bit", "32", "x86", "i386", "386", "i686":
		return "32bit"
	case "arm64", "arm", "aarch64":
		return "arm64"
	}
	if os.Getenv("ProgramFiles(Arm)") != "" || runtime.GOARCH == "arm64" {
		return "arm64"
	}
	switch strings.ToUpper(os.Getenv("PROCESSOR_ARCHITEW6432")) {
	case "ARM64":
		return "arm64"
	case "AMD64":
		return "64bit"
	}
	if runtime.GOARCH == "386" || runtime.GOARCH == "arm" {
		return "32bit"
	}
	return "64bit"
}

// A Unicode escape can produce any character. Other JSON escapes only matter
// when the query contains a character that one of those escapes can produce.
func mayContainSearchText(data []byte, needle string) bool {
	if i := bytes.IndexByte(data, '\\'); i >= 0 &&
		(bytes.Contains(data[i:], []byte(`\u`)) || strings.ContainsAny(needle, "\\/\"\b\f\n\r\t")) {
		return true
	}
	for i, c := range data {
		if c >= 128 {
			return true
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == needle[0] && len(data)-i >= len(needle) && bytes.EqualFold(data[i:i+len(needle)], []byte(needle)) {
			return true
		}
	}
	return false
}

func matchRank(name, kw string) int {
	lower := strings.ToLower(name)
	switch {
	case lower == kw:
		return 0
	case strings.HasPrefix(lower, kw):
		return 1
	default:
		return 2
	}
}
