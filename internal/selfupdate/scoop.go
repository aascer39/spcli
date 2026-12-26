package selfupdate

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errZipEntryNotFound = errors.New("压缩包中未找到条目")

// ScoopInstall reports whether exePath is the standard Scoop layout
// `<root>/apps/scoop-sp/current/scoop-sp.exe` backed by a version junction or
// symlink. It returns the app directory and the recorded current version.
func ScoopInstall(exePath string) (appRoot, currentDir, oldVersion string, ok bool) {
	currentDir = filepath.Dir(exePath)
	if !strings.EqualFold(filepath.Base(currentDir), "current") ||
		!strings.EqualFold(filepath.Base(filepath.Dir(currentDir)), "scoop-sp") {
		return "", "", "", false
	}
	if _, err := os.Readlink(currentDir); err != nil {
		return "", "", "", false
	}
	data, err := os.ReadFile(filepath.Join(currentDir, "scoop-manifest.json"))
	if err != nil {
		return "", "", "", false
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", "", "", false
	}
	oldVersion = NormalizeVersion(meta.Version)
	if oldVersion == "" {
		return "", "", "", false
	}
	return filepath.Dir(currentDir), currentDir, oldVersion, true
}

// SyncScoopInstall installs version into the Scoop app layout and switches the
// `current` link to it, mirroring what `scoop update` records so no separate
// `scoop update scoop-sp` is needed afterwards.
func SyncScoopInstall(currentDir, version, zipPath string, checksums map[string]string, goarch string) error {
	version = NormalizeVersion(version)
	if version == "" {
		return fmt.Errorf("无效的目标版本: %q", version)
	}
	appRoot := filepath.Dir(currentDir)
	oldTarget, err := os.Readlink(currentDir)
	if err != nil {
		return fmt.Errorf("读取 Scoop 当前版本链接失败: %w", err)
	}
	oldManifest, err := os.ReadFile(filepath.Join(currentDir, "scoop-manifest.json"))
	if err != nil {
		return fmt.Errorf("读取 Scoop 已安装清单失败: %w", err)
	}
	manifestData, err := updateScoopManifest(oldManifest, version, checksums)
	if err != nil {
		return err
	}
	newDir := filepath.Join(appRoot, version)
	if _, err := os.Lstat(newDir); err == nil {
		return fmt.Errorf("Scoop 版本目录已存在: %s", newDir)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查 Scoop 版本目录失败: %w", err)
	}

	tmpDir, err := os.MkdirTemp(appRoot, ".scoop-sp-new-*")
	if err != nil {
		return fmt.Errorf("创建 Scoop 版本临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := extractZipEntry(zipPath, "scoop-sp.exe", filepath.Join(tmpDir, "scoop-sp.exe"), maxExecutableSize, true); err != nil {
		return err
	}
	if err := extractZipEntry(zipPath, "LICENSE", filepath.Join(tmpDir, "LICENSE"), 1<<20, false); err != nil {
		if !errors.Is(err, errZipEntryNotFound) {
			return err
		}
		if data, rerr := os.ReadFile(filepath.Join(currentDir, "LICENSE")); rerr == nil {
			if werr := os.WriteFile(filepath.Join(tmpDir, "LICENSE"), data, 0o644); werr != nil {
				return fmt.Errorf("写入 LICENSE 失败: %w", werr)
			}
		}
	}
	infoPath := filepath.Join(currentDir, "scoop-install.json")
	if data, err := os.ReadFile(infoPath); err == nil {
		if err := os.WriteFile(filepath.Join(tmpDir, "scoop-install.json"), data, 0o644); err != nil {
			return fmt.Errorf("写入 Scoop 安装信息失败: %w", err)
		}
	} else if os.IsNotExist(err) {
		info := fmt.Sprintf("{\n    \"architecture\": %q\n}\n", scoopArchLabel(goarch))
		if err := os.WriteFile(filepath.Join(tmpDir, "scoop-install.json"), []byte(info), 0o644); err != nil {
			return fmt.Errorf("写入 Scoop 安装信息失败: %w", err)
		}
	} else {
		return fmt.Errorf("读取 Scoop 安装信息失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "scoop-manifest.json"), manifestData, 0o644); err != nil {
		return fmt.Errorf("写入 Scoop 版本清单失败: %w", err)
	}
	if err := os.Rename(tmpDir, newDir); err != nil {
		return fmt.Errorf("创建 Scoop 版本目录失败: %w", err)
	}
	if err := switchCurrentLink(currentDir, oldTarget, newDir); err != nil {
		_ = os.RemoveAll(newDir)
		return err
	}
	return nil
}

func switchCurrentLink(currentDir, oldTarget, newDir string) error {
	if err := os.Remove(currentDir); err != nil {
		return fmt.Errorf("移除旧版本链接失败: %w", err)
	}
	if err := LinkCurrent(currentDir, newDir); err != nil {
		if oldTarget != "" {
			if rbErr := LinkCurrent(currentDir, oldTarget); rbErr != nil {
				return fmt.Errorf("%w（恢复原版本链接失败: %v）", err, rbErr)
			}
		}
		return err
	}
	return nil
}

// updateScoopManifest updates the version, architecture URLs and hashes in the
// manifest saved by Scoop while keeping all other fields untouched.
func updateScoopManifest(data []byte, version string, checksums map[string]string) ([]byte, error) {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("解析 Scoop 已安装清单失败: %w", err)
	}
	oldVersion := ""
	if s, ok := m["version"].(string); ok {
		oldVersion = NormalizeVersion(s)
	}
	m["version"] = version
	if archs, ok := m["architecture"].(map[string]any); ok {
		for key, raw := range archs {
			entry, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			goarch := scoopGOARCH(key)
			if oldVersion != "" && oldVersion != version {
				if u, ok := entry["url"].(string); ok {
					entry["url"] = strings.ReplaceAll(u, oldVersion, version)
				}
			}
			zipName := fmt.Sprintf("scoop-sp_%s_windows_%s.zip", version, goarch)
			if sum, ok := checksums[zipName]; ok {
				entry["hash"] = sum
			}
		}
	}
	out, err := json.MarshalIndent(m, "", "    ")
	if err != nil {
		return nil, fmt.Errorf("生成 Scoop 版本清单失败: %w", err)
	}
	return append(out, '\n'), nil
}

func scoopGOARCH(key string) string {
	switch key {
	case "64bit":
		return "amd64"
	case "32bit":
		return "386"
	default:
		return key
	}
}

func scoopArchLabel(goarch string) string {
	switch goarch {
	case "amd64":
		return "64bit"
	case "386":
		return "32bit"
	default:
		return goarch
	}
}

func extractZipEntry(zipPath, entryName, destPath string, limit int64, requireMZ bool) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("打开压缩包失败: %w", err)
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
		return fmt.Errorf("%w: %s", errZipEntryNotFound, entryName)
	}
	rc, err := entry.Open()
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", entryName, err)
	}
	defer rc.Close()

	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("创建 %s 失败: %w", destPath, err)
	}
	n, copyErr := io.Copy(f, io.LimitReader(rc, limit+1))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(destPath)
		return fmt.Errorf("解压 %s 失败: %w", entryName, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(destPath)
		return fmt.Errorf("写入 %s 失败: %w", entryName, closeErr)
	}
	if n > limit {
		_ = os.Remove(destPath)
		return fmt.Errorf("%s 超过大小上限", entryName)
	}
	if requireMZ {
		head := make([]byte, 2)
		f, err := os.Open(destPath)
		if err != nil {
			_ = os.Remove(destPath)
			return err
		}
		_, readErr := io.ReadFull(f, head)
		_ = f.Close()
		if readErr != nil || string(head) != "MZ" {
			_ = os.Remove(destPath)
			return fmt.Errorf("%s 不是有效的 Windows 可执行文件", entryName)
		}
	}
	return nil
}
