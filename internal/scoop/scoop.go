package scoop

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/manifest"
)

// Scoop describes a local Scoop installation.
type Scoop struct {
	Root   string
	Runner *execx.Runner
}

// DetectRoot finds the Scoop root: explicit config first, then `scoop prefix scoop`,
// then $SCOOP, then ~/scoop.
func DetectRoot(r *execx.Runner, configured string) string {
	if strings.TrimSpace(configured) != "" {
		return filepath.Clean(configured)
	}
	if out, err := r.Run("scoop", "prefix", "scoop"); err == nil && out != "" {
		line := strings.Split(strings.TrimSpace(out), "\n")[0]
		p := filepath.Clean(strings.TrimSpace(line))
		// <root>\apps\scoop\current -> <root>
		return filepath.Dir(filepath.Dir(filepath.Dir(p)))
	}
	if p := os.Getenv("SCOOP"); p != "" {
		return filepath.Clean(p)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "scoop")
}

func (s *Scoop) BucketsDir() string           { return filepath.Join(s.Root, "buckets") }
func (s *Scoop) BucketDir(name string) string { return filepath.Join(s.BucketsDir(), name) }
func (s *Scoop) CacheDir() string             { return filepath.Join(s.Root, "cache") }
func (s *Scoop) AppsDir() string              { return filepath.Join(s.Root, "apps") }

// ManifestsDir returns the directory holding manifests of a bucket.
// Modern buckets keep them in <bucket>/bucket; older layouts use the root.
func (s *Scoop) ManifestsDir(bucket string) string {
	dir := s.BucketDir(bucket)
	sub := filepath.Join(dir, "bucket")
	if st, err := os.Stat(sub); err == nil && st.IsDir() {
		return sub
	}
	return dir
}

// Buckets lists installed bucket names sorted alphabetically.
func (s *Scoop) Buckets() []string {
	entries, err := os.ReadDir(s.BucketsDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

func (s *Scoop) HasBucket(name string) bool {
	st, err := os.Stat(s.BucketDir(name))
	return err == nil && st.IsDir()
}

func (s *Scoop) ManifestPath(bucket, app string) (string, bool) {
	p := filepath.Join(s.ManifestsDir(bucket), app+".json")
	st, err := os.Stat(p)
	return p, err == nil && !st.IsDir()
}

// ManifestNames lists app names available in a bucket.
func (s *Scoop) ManifestNames(bucket string) []string {
	entries, err := os.ReadDir(s.ManifestsDir(bucket))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Strings(names)
	return names
}

// InstalledApps lists app directories under <root>\apps.
func (s *Scoop) InstalledApps() []string {
	entries, err := os.ReadDir(s.AppsDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// ScoopProxy returns the proxy configured in Scoop, if any.
func (s *Scoop) ScoopProxy() string {
	out, err := s.Runner.Run("scoop", "config", "proxy")
	if err != nil {
		return ""
	}
	out = strings.TrimSpace(out)
	if out == "" || out == "none" {
		return ""
	}
	if !strings.Contains(out, "://") {
		out = "http://" + out
	}
	return out
}

// SchemaPath returns the Scoop manifest schema bundled with the local Scoop checkout.
func (s *Scoop) SchemaPath() string {
	if home := strings.TrimSpace(os.Getenv("SCOOP_HOME")); home != "" {
		p := filepath.Join(home, "schema.json")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	out, err := s.Runner.Run("scoop", "prefix", "scoop")
	if err != nil || out == "" {
		return ""
	}
	p := filepath.Join(strings.TrimSpace(strings.Split(out, "\n")[0]), "schema.json")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// FindApp locates an app across buckets. When preferPersonal is true the
// personal bucket is searched first.
func (s *Scoop) FindApp(app, personal string, preferPersonal bool) (bucket, path string, ok bool) {
	if preferPersonal && personal != "" {
		if p, found := s.ManifestPath(personal, app); found {
			return personal, p, true
		}
	}
	for _, b := range s.Buckets() {
		if b == personal {
			continue
		}
		if p, found := s.ManifestPath(b, app); found {
			return b, p, true
		}
	}
	return "", "", false
}

// Search returns manifests matching keyword.
// Name matches take priority; description matches are only returned when no
// name matches exist. bucket == "" searches all buckets.
func (s *Scoop) Search(keyword, bucket string) []manifest.Meta {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	buckets := s.Buckets()
	if bucket != "" {
		buckets = []string{bucket}
	}
	var nameMatches, descMatches []manifest.Meta
	for _, b := range buckets {
		dir := s.ManifestsDir(b)
		for _, name := range s.ManifestNames(b) {
			meta, err := manifest.ReadMeta(filepath.Join(dir, name+".json"))
			if err != nil {
				continue
			}
			meta.Name, meta.Bucket = name, b
			lowerName := strings.ToLower(name)
			switch {
			case kw == "" || strings.Contains(lowerName, kw):
				nameMatches = append(nameMatches, meta)
			case strings.Contains(strings.ToLower(meta.Description), kw):
				descMatches = append(descMatches, meta)
			}
		}
	}
	if len(nameMatches) > 0 {
		sort.SliceStable(nameMatches, func(i, j int) bool {
			return matchRank(nameMatches[i].Name, kw) < matchRank(nameMatches[j].Name, kw)
		})
		return nameMatches
	}
	if len(descMatches) > 50 {
		descMatches = descMatches[:50]
	}
	return descMatches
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
