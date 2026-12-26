package github

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"
)

func assetExtension(name string) string {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".tar.gz") {
		return ".tar.gz"
	}
	switch ext := path.Ext(lower); ext {
	case ".exe", ".zip", ".7z", ".tgz":
		return ext
	}
	return ""
}

type archiveList []string

func (files *archiveList) add(name string) error {
	name = strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(name, "/") || strings.ContainsAny(name, ":\r\n\x00") {
		return fmt.Errorf("无效的压缩包路径 %q", name)
	}
	name = path.Clean(name)
	if name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("压缩包路径越界 %q", name)
	}
	if name == "." || strings.HasPrefix(name, "__MACOSX/") || strings.Contains(name, "/__MACOSX/") || strings.HasSuffix(name, ".DS_Store") {
		return nil
	}
	if len(*files) >= 100000 {
		return fmt.Errorf("压缩包文件数超过 100000")
	}
	*files = append(*files, name)
	return nil
}

func archiveFiles(filename, ext string) (archiveList, error) {
	switch ext {
	case ".7z":
		return sevenZipFiles(filename)
	case ".tar.gz", ".tgz":
		return tarGzipFiles(filename)
	case ".zip":
		zr, err := zip.OpenReader(filename)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		var files archiveList
		for _, f := range zr.File {
			if !f.Mode().IsRegular() || strings.HasSuffix(f.Name, "\\") {
				continue
			}
			if err := files.add(f.Name); err != nil {
				return nil, err
			}
		}
		return files, nil
	default:
		return nil, fmt.Errorf("不支持的压缩格式 %s", ext)
	}
}

func tarGzipFiles(filename string) (archiveList, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	// TAR headers are interleaved with file contents. Bound the entire scan,
	// including padding and the final gzip checksum, without writing entries.
	stream := &io.LimitedReader{R: gz, N: 4 << 30}
	tr := tar.NewReader(stream)
	var files archiveList
	for {
		h, err := tr.Next()
		if err == io.EOF {
			if _, err := io.Copy(io.Discard, stream); err != nil {
				return nil, err
			}
			if stream.N == 0 {
				return nil, fmt.Errorf("TAR 解压数据达到 4 GiB 上限")
			}
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			if h.Size > stream.N {
				return nil, fmt.Errorf("TAR 文件过大: %s", h.Name)
			}
			if err := files.add(h.Name); err != nil {
				return nil, err
			}
		}
	}
}

func sevenZipFiles(filename string) (archiveList, error) {
	tool, err := exec.LookPath("7z")
	if err != nil {
		tool, err = exec.LookPath("7zz")
		if err != nil {
			return nil, fmt.Errorf("读取 .7z 需要 7z 或 7zz，请执行 scoop install 7zip")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "l", "-t7z", "-ba", "-slt", "-sccUTF-8", "--", filename)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	files, scanErr := parseSevenZipList(out)
	if scanErr != nil {
		cancel()
	}
	err = cmd.Wait()
	if scanErr != nil {
		return nil, scanErr
	}
	if err != nil {
		return nil, fmt.Errorf("7-Zip 列出文件失败: %w", err)
	}
	return files, nil
}

func parseSevenZipList(r io.Reader) (archiveList, error) {
	var files archiveList
	var name string
	var directory bool
	flush := func() error {
		if name == "" || directory {
			return nil
		}
		return files.add(name)
	}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		switch {
		case strings.HasPrefix(line, "Path = "):
			name = strings.TrimPrefix(line, "Path = ")
		case strings.HasPrefix(line, "Attributes = "):
			directory = strings.HasPrefix(strings.TrimPrefix(line, "Attributes = "), "D")
		case line == "Folder = +":
			directory = true
		case line == "Encrypted = +":
			return nil, fmt.Errorf("不支持加密的 7z 压缩包")
		case line == "":
			if err := flush(); err != nil {
				return nil, err
			}
			name, directory = "", false
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return files, nil
}
