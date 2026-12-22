// Package selfupdate implements version comparison and executable replacement
// for `scoop-sp self-update`.
package selfupdate

import (
	"archive/zip"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const maxExecutableSize = 256 << 20

var versionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)

// NormalizeVersion trims whitespace and a leading v/V prefix.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 0 && (v[0] == 'v' || v[0] == 'V') {
		v = v[1:]
	}
	return v
}

func parseVersion(v string) ([3]int, bool) {
	m := versionRe.FindStringSubmatch(NormalizeVersion(v))
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// IsNewer reports whether latest is newer than current. A current version that
// is not a valid X.Y.Z (for example a local development build) is treated as
// older so it can still be updated.
func IsNewer(latest, current string) bool {
	lv, ok := parseVersion(latest)
	if !ok {
		return false
	}
	cv, ok := parseVersion(current)
	if !ok {
		return true
	}
	for i := 0; i < 3; i++ {
		if lv[i] != cv[i] {
			return lv[i] > cv[i]
		}
	}
	return false
}

// AssetNames returns the release zip and checksums asset names for version and
// GOARCH.
func AssetNames(version, arch string) (zipName, checksumsName string) {
	v := NormalizeVersion(version)
	return fmt.Sprintf("scoop-sp_%s_windows_%s.zip", v, arch),
		fmt.Sprintf("scoop-sp_%s_checksums.txt", v)
}

func isSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// ParseChecksums parses `<sha256>  <filename>` lines into a lowercase hash map.
func ParseChecksums(data string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !isSHA256(sum) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		out[name] = sum
	}
	return out
}

// ExtractExecutable extracts entryName from zipPath into a temporary file in
// destDir, verifies it looks like a Windows executable, and returns its path.
func ExtractExecutable(zipPath, entryName, destDir string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("打开压缩包失败: %w", err)
	}
	defer zr.Close()

	var entry *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		if strings.EqualFold(name, entryName) {
			entry = f
			break
		}
	}
	if entry == nil {
		return "", fmt.Errorf("压缩包中未找到 %s", entryName)
	}

	rc, err := entry.Open()
	if err != nil {
		return "", fmt.Errorf("读取 %s 失败: %w", entryName, err)
	}
	defer rc.Close()

	tmp, err := os.CreateTemp(destDir, ".scoop-sp-new-*.exe")
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	n, err := io.Copy(tmp, io.LimitReader(rc, maxExecutableSize+1))
	if err != nil {
		cleanup()
		return "", fmt.Errorf("解压 %s 失败: %w", entryName, err)
	}
	if n > maxExecutableSize {
		cleanup()
		return "", fmt.Errorf("%s 超过大小上限", entryName)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("写入临时文件失败: %w", err)
	}

	head := make([]byte, 2)
	f, err := os.Open(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	_, readErr := io.ReadFull(f, head)
	_ = f.Close()
	if readErr != nil || string(head) != "MZ" {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("%s 不是有效的 Windows 可执行文件", entryName)
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil && !os.IsPermission(err) {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

// ReplaceExecutable swaps target with newExe. The current executable is first
// renamed to target+".old" (required on Windows while it is running) and
// restored if moving newExe into place fails. When the old file cannot be
// removed because it is still running, its path is returned as leftoverOld.
func ReplaceExecutable(target, newExe string) (leftoverOld string, err error) {
	old := target + ".old"
	if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("清理旧版本文件 %s 失败: %w", old, err)
	}
	if err := os.Rename(target, old); err != nil {
		return "", fmt.Errorf("重命名当前可执行文件失败: %w", err)
	}
	if err := os.Rename(newExe, target); err != nil {
		if rbErr := os.Rename(old, target); rbErr != nil {
			return old, fmt.Errorf("替换可执行文件失败: %w（回滚失败: %v）", err, rbErr)
		}
		return "", fmt.Errorf("替换可执行文件失败: %w", err)
	}
	if err := os.Remove(old); err != nil {
		return old, nil
	}
	return "", nil
}
