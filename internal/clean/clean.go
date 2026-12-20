package clean

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileEntry is a file scheduled for removal.
type FileEntry struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// CachePlan lists cache files that would be removed keeping the newest `keep` files.
func CachePlan(root string, keep int) (remove []FileEntry, removeBytes, totalBytes int64, err error) {
	dir := filepath.Join(root, "cache")
	if _, statErr := os.Stat(dir); statErr != nil {
		if os.IsNotExist(statErr) {
			return nil, 0, 0, nil
		}
		return nil, 0, 0, statErr
	}
	var all []FileEntry
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		all = append(all, FileEntry{Path: path, Size: info.Size(), ModTime: info.ModTime()})
		totalBytes += info.Size()
		return nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].ModTime.Equal(all[j].ModTime) {
			return all[i].Path > all[j].Path
		}
		return all[i].ModTime.After(all[j].ModTime)
	})
	if keep < 0 {
		keep = 0
	}
	if keep < len(all) {
		remove = all[keep:]
	}
	for _, f := range remove {
		removeBytes += f.Size
	}
	return remove, removeBytes, totalBytes, nil
}

// OldVersion is an outdated version directory left under apps/<app>/.
type OldVersion struct {
	App     string
	Version string
	Path    string
	Size    int64
}

// OldVersionPlan lists version directories that are not the current one.
func OldVersionPlan(root string) ([]OldVersion, int64, error) {
	appsDir := filepath.Join(root, "apps")
	apps, err := os.ReadDir(appsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	var result []OldVersion
	var total int64
	for _, app := range apps {
		if !app.IsDir() {
			continue
		}
		appDir := filepath.Join(appsDir, app.Name())
		currentVersion := currentVersionOf(appDir)
		if currentVersion == "" {
			continue
		}
		versions, readErr := os.ReadDir(appDir)
		if readErr != nil {
			continue
		}
		for _, v := range versions {
			if !v.IsDir() || v.Name() == "current" || v.Name() == currentVersion {
				continue
			}
			p := filepath.Join(appDir, v.Name())
			size := dirSize(p)
			result = append(result, OldVersion{App: app.Name(), Version: v.Name(), Path: p, Size: size})
			total += size
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].App == result[j].App {
			return result[i].Version < result[j].Version
		}
		return result[i].App < result[j].App
	})
	return result, total, nil
}

// currentVersionOf resolves the target of apps/<app>/current.
// On Windows a Scoop "current" link is usually a junction, which os.Readlink
// handles while filepath.EvalSymlinks may not; try both.
func currentVersionOf(appDir string) string {
	cur := filepath.Join(appDir, "current")
	if target, err := os.Readlink(cur); err == nil && target != "" {
		target = strings.TrimPrefix(target, `\\?\`)
		return filepath.Base(filepath.Clean(target))
	}
	if target, err := filepath.EvalSymlinks(cur); err == nil {
		return filepath.Base(filepath.Clean(target))
	}
	return ""
}

func dirSize(path string) int64 {
	var size int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			size += info.Size()
		}
		return nil
	})
	return size
}

// HumanBytes formats a byte count for display.
func HumanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return itoa(n) + " B"
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return formatFloat(float64(n)/float64(div)) + " " + string("KMGTPE"[exp]) + "iB"
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func formatFloat(f float64) string {
	// one decimal place
	scaled := int64(f*10 + 0.5)
	return itoa(scaled/10) + "." + itoa(scaled%10)
}
