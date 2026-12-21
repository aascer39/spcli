package scoop

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// ErrAppNotFound is returned when an app is not installed locally or globally.
var ErrAppNotFound = errors.New("未找到已安装的软件")

// PrefixResult is the resolved installation path of an app.
type PrefixResult struct {
	Path   string
	Global bool
}

// Prefix resolves the installation path of app, mirroring the official
// scoop-prefix script: try the user installation first, then the global one.
// With NO_JUNCTION enabled, non-scoop apps resolve to the current version
// directory selected from install metadata instead of the "current" path.
func (s *Scoop) Prefix(app string) (PrefixResult, error) {
	root := s.effectiveRoot()
	cfg := readScoopConfigForRoot(root)
	opts := statusOptionsFromConfig(cfg)
	for _, d := range appDirs(root, cfg) {
		path, skip, err := prefixPath(d.path, app, opts.noJunction)
		if err != nil {
			return PrefixResult{}, fmt.Errorf("无法读取软件 %s 的路径: %w", app, err)
		}
		if skip {
			continue
		}
		exists, err := prefixPathExists(path)
		if err != nil {
			return PrefixResult{}, fmt.Errorf("无法读取软件 %s 的路径 %s: %w", app, path, err)
		}
		if exists {
			return PrefixResult{Path: path, Global: d.global}, nil
		}
	}
	return PrefixResult{}, fmt.Errorf("%w: %s", ErrAppNotFound, app)
}

// prefixPath resolves the candidate path in one apps directory. skip is true
// when the app is simply absent from that directory; errors are returned for
// unreadable paths or entries that exist but are not directories.
func prefixPath(appsDir, app string, noJunction bool) (path string, skip bool, err error) {
	appDir := filepath.Join(appsDir, app)
	st, statErr := localStat(appDir)
	if statErr != nil {
		if errors.Is(statErr, fs.ErrNotExist) {
			return "", true, nil
		}
		return "", false, fmt.Errorf("读取软件目录 %s 失败: %w", appDir, statErr)
	}
	if !st.IsDir() {
		return "", false, fmt.Errorf("软件目录 %s 不是目录", appDir)
	}
	// Official currentdir only substitutes the selected version directory when
	// NO_JUNCTION is enabled, and always keeps "current" for scoop itself.
	if noJunction && !strings.EqualFold(app, "scoop") {
		version, verErr := installedVersionFallbackChecked(appDir)
		if verErr != nil {
			return "", false, verErr
		}
		if version == "" {
			return "", true, nil
		}
		return filepath.Join(appDir, version), false, nil
	}
	return filepath.Join(appDir, "current"), false, nil
}

func prefixPathExists(path string) (bool, error) {
	st, err := localStat(path)
	if err == nil {
		if !st.IsDir() {
			return false, fmt.Errorf("路径 %s 不是目录", path)
		}
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}
