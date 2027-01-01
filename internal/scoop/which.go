package scoop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// ErrCommandNotFound is returned when which cannot locate a command or cannot
// resolve a shim to an existing target.
var ErrCommandNotFound = errors.New("未找到命令")

// WhichResult is the resolved target of a command.
type WhichResult struct {
	Command string
	Path    string
	Shim    string
	Kind    string // "shim", "alias", or "executable"
}

var (
	shimCmdCommentRe = regexp.MustCompile(`(?i)^\s*@rem(?:\s+(.*?))?\s*$`)
	shimPS1CommentRe = regexp.MustCompile(`^\s*#\s*(.*?)\s*$`)
	shimPathRe       = regexp.MustCompile(`(?i)^\s*path\s*=\s*(.*?)\s*$`)
	sysnativeRe      = regexp.MustCompile(`(?i)\\sysnative\\`)
)

// Which locates command using PATH and the local/global Scoop shims without
// executing the command or any shim script. It mirrors Scoop's
// Get-CommandPath/Get-ShimTarget behavior for the shim formats written by
// Scoop: .exe + .shim, .cmd, .ps1 and extensionless shell shims.
func (s *Scoop) Which(command string) (WhichResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return WhichResult{}, fmt.Errorf("%w: 命令为空", ErrCommandNotFound)
	}

	found, ok := findCommandOnPath(command)
	if !ok {
		return WhichResult{}, fmt.Errorf("%w: %s", ErrCommandNotFound, command)
	}
	absFound, err := filepath.Abs(found)
	if err == nil {
		found = absFound
	}
	return s.resolveCommandPath(command, found)
}

func (s *Scoop) resolveCommandPath(command, found string) (WhichResult, error) {
	root := s.effectiveRoot()
	cfg := readScoopConfigForRoot(root)
	userShims := filepath.Join(root, "shims")
	globalShims := ""
	if g := globalRootFrom(cfg); g != "" {
		globalShims = filepath.Join(g, "shims")
	}

	if pathUnderDir(found, userShims) && strings.HasPrefix(strings.ToLower(filepath.Base(found)), "scoop-") &&
		strings.HasSuffix(strings.ToLower(found), ".ps1") {
		return WhichResult{Command: command, Path: found, Shim: found, Kind: "alias"}, nil
	}
	if pathUnderDir(found, userShims) || (globalShims != "" && pathUnderDir(found, globalShims)) {
		shimFile := found
		switch strings.ToLower(filepath.Ext(found)) {
		case ".exe":
			shimFile = strings.TrimSuffix(found, filepath.Ext(found)) + ".shim"
		}
		target, err := parseShimTarget(shimFile)
		if err != nil {
			return WhichResult{}, err
		}
		return WhichResult{Command: command, Path: target, Shim: shimFile, Kind: "shim"}, nil
	}
	return WhichResult{Command: command, Path: found, Kind: "executable"}, nil
}

func findCommandOnPath(command string) (string, bool) {
	if strings.ContainsAny(command, `/\`) || filepath.IsAbs(command) {
		if p, ok := existingFile(command); ok {
			return p, true
		}
		return "", false
	}
	ranks := commandCandidateRanks(command)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if p, ok := findCommandInDir(dir, ranks); ok {
			return p, true
		}
	}
	return "", false
}

func findCommandInDir(dir string, ranks map[string]int) (string, bool) {
	entries, err := localReadDir(dir)
	if err != nil {
		return "", false
	}
	bestRank := len(ranks)
	var best string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if rank, ok := ranks[strings.ToLower(e.Name())]; ok && rank <= bestRank {
			bestRank, best = rank, e.Name()
		}
	}
	if best != "" {
		return filepath.Join(dir, best), true
	}
	return "", false
}

func commandCandidateRanks(command string) map[string]int {
	lower := strings.ToLower(command)
	exts := commandExtensions()
	explicitExt := false
	var candidates []string
	if strings.HasSuffix(lower, ".ps1") {
		explicitExt = true
		candidates = append(candidates, lower)
	}
	for _, ext := range exts {
		if strings.HasSuffix(lower, strings.ToLower(ext)) {
			if !explicitExt {
				candidates = append(candidates, lower)
				explicitExt = true
			}
		}
	}
	if !explicitExt {
		// PowerShell resolves .ps1 scripts before PATHEXT applications when
		// the command has no explicit extension.
		candidates = append(candidates, lower+".ps1")
	}
	for _, ext := range exts {
		lext := strings.ToLower(ext)
		if strings.HasSuffix(lower, lext) {
			continue
		}
		candidates = append(candidates, lower+lext)
	}
	if runtime.GOOS != "windows" || filepath.Ext(lower) != "" {
		candidates = append(candidates, lower)
	}
	ranks := make(map[string]int, len(candidates))
	for _, c := range candidates {
		if _, exists := ranks[c]; !exists {
			ranks[c] = len(ranks)
		}
	}
	return ranks
}

func commandExtensions() []string {
	raw := strings.TrimSpace(os.Getenv("PATHEXT"))
	if raw == "" {
		return []string{".COM", ".EXE", ".BAT", ".CMD"}
	}
	var exts []string
	for _, e := range strings.Split(raw, ";") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		exts = append(exts, e)
	}
	if len(exts) == 0 {
		return []string{".COM", ".EXE", ".BAT", ".CMD"}
	}
	return exts
}

func parseShimTarget(shimFile string) (string, error) {
	data, err := localReadFile(shimFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%w: shim 文件不存在: %s", ErrCommandNotFound, shimFile)
		}
		return "", fmt.Errorf("%w: 无法读取 shim %s: %v", ErrCommandNotFound, shimFile, err)
	}
	text := string(stripBOM(data))
	first := firstNonEmptyLine(text)

	var target string
	switch strings.ToLower(filepath.Ext(shimFile)) {
	case ".shim":
		if m := shimPathRe.FindStringSubmatch(first); m != nil {
			target = strings.TrimSpace(strings.Trim(strings.TrimSpace(m[1]), `"'`))
		}
	case ".cmd":
		if m := shimCmdCommentRe.FindStringSubmatch(first); m != nil {
			target = strings.TrimSpace(strings.Trim(strings.TrimSpace(m[1]), `"'`))
		}
	case ".ps1":
		if m := shimPS1CommentRe.FindStringSubmatch(first); m != nil {
			target = strings.TrimSpace(strings.Trim(strings.TrimSpace(m[1]), `"'`))
		}
	default:
		header, rest, _ := strings.Cut(text, "\n")
		if strings.TrimRight(header, "\r") != "#!/bin/sh" {
			return "", fmt.Errorf("%w: 不支持的 shim 格式: %s", ErrCommandNotFound, shimFile)
		}
		comment, _, _ := strings.Cut(rest, "\n")
		// Scoop puts the target in the first comment after the shebang.
		// Do not infer it from quoted arguments or the shell script body.
		if m := shimPS1CommentRe.FindStringSubmatch(strings.TrimRight(comment, "\r")); m != nil {
			target = strings.TrimSpace(strings.Trim(strings.TrimSpace(m[1]), `"'`))
		}
	}
	if target == "" {
		return "", fmt.Errorf("%w: 无法解析 shim %s 的目标路径", ErrCommandNotFound, shimFile)
	}
	resolved, ok := resolveShimTarget(target, filepath.Dir(shimFile))
	if !ok {
		return "", fmt.Errorf("%w: shim %s 指向的目标不存在: %s", ErrCommandNotFound, shimFile, target)
	}
	return resolved, nil
}

func firstNonEmptyLine(text string) string {
	for line := range strings.Lines(text) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func resolveShimTarget(target, shimDir string) (string, bool) {
	target = strings.TrimSpace(target)
	target = strings.Trim(target, `"'`)
	if target == "" {
		return "", false
	}
	candidates := []string{target}
	if strings.Contains(strings.ToLower(target), `\sysnative\`) {
		candidates = append(candidates, sysnativeRe.ReplaceAllString(target, `\System32\`))
	}
	for _, cand := range candidates {
		paths := []string{cand}
		if !filepath.IsAbs(cand) {
			paths = append(paths, filepath.Join(shimDir, cand))
		}
		for _, p := range paths {
			if existing, ok := existingFile(p); ok {
				return existing, true
			}
		}
	}
	return "", false
}

func existingFile(path string) (string, bool) {
	fi, err := localStat(path)
	if err != nil || fi.IsDir() {
		return "", false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path), true
	}
	return abs, true
}

func pathUnderDir(path, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	p := filepath.Clean(path)
	d := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
		d = strings.ToLower(d)
	}
	rel, err := filepath.Rel(d, p)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
