package scoop

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Large or unusual objects are delegated to Git, as are linked worktrees
// whose refs and config can live under a separate common directory.
const maxCommitBytes = 1 << 20

func resolveGitDir(repoDir string) (string, bool) {
	p := filepath.Join(repoDir, ".git")
	st, err := localStat(p)
	return p, err == nil && st.IsDir()
}

// readGitCommitAuthorTime returns the author time of HEAD by reading the
// commit object directly (loose or packed), avoiding a git subprocess. It
// returns false for unsupported layouts so callers can fall back to git.
func readGitCommitAuthorTime(repoDir string) (time.Time, bool) {
	gitDir, ok := resolveGitDir(repoDir)
	if !ok {
		return time.Time{}, false
	}
	sha, ok := gitHEADCommit(gitDir)
	if !ok {
		return time.Time{}, false
	}
	body, ok := readCommit(gitDir, sha)
	if !ok {
		return time.Time{}, false
	}
	return parseCommitAuthorTime(body)
}

func gitHEADCommit(gitDir string) (string, bool) {
	data, err := localReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(string(stripBOM(data)))
	if ref, ok := strings.CutPrefix(line, "ref: "); ok {
		return gitResolveRef(gitDir, strings.TrimSpace(ref), 0)
	}
	if isHexSHA(line) {
		return line, true
	}
	return "", false
}

// GitRefSHA reads a local ref without spawning Git. Return an empty string
// if a caller needs to fall back to a git command.
func GitRefSHA(gitDir, ref string) string {
	sha, _ := gitResolveRef(gitDir, ref, 0)
	return sha
}

func gitResolveRef(gitDir, ref string, depth int) (string, bool) {
	if depth > 5 || ref == "" || strings.Contains(ref, "..") || filepath.IsAbs(ref) {
		return "", false
	}
	data, err := localReadFile(filepath.Join(gitDir, filepath.FromSlash(ref)))
	if err == nil {
		line := strings.TrimSpace(string(stripBOM(data)))
		if next, ok := strings.CutPrefix(line, "ref: "); ok {
			return gitResolveRef(gitDir, strings.TrimSpace(next), depth+1)
		}
		if isHexSHA(line) {
			return line, true
		}
		return "", false
	}
	if !os.IsNotExist(err) {
		return "", false
	}
	packed, err := localReadFile(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return "", false
	}
	for line := range strings.SplitSeq(string(packed), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == ref && isHexSHA(fields[0]) {
			return fields[0], true
		}
	}
	return "", false
}

func isHexSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func readCommit(gitDir, sha string) ([]byte, bool) {
	path := filepath.Join(gitDir, "objects", sha[:2], sha[2:])
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		data, ok := inflateCommit(f)
		if !ok {
			return nil, false
		}
		hdr, body, found := bytes.Cut(data, []byte{0})
		return body, found && string(hdr) == "commit "+strconv.Itoa(len(body))
	}
	if !os.IsNotExist(err) {
		return nil, false
	}
	packDir := filepath.Join(gitDir, "objects", "pack")
	entries, err := localReadDir(packDir)
	if err != nil {
		return nil, false
	}
	target, err := hex.DecodeString(sha)
	if err != nil {
		return nil, false
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".idx") {
			continue
		}
		idxPath := filepath.Join(packDir, name)
		if offset, ok := findPackOffset(idxPath, target, len(target)); ok {
			return readPackedCommit(strings.TrimSuffix(idxPath, ".idx")+".pack", offset)
		}
	}
	return nil, false
}

func inflateCommit(r io.Reader) ([]byte, bool) {
	zr, err := zlib.NewReader(io.LimitReader(r, 2*maxCommitBytes))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, maxCommitBytes+1))
	return raw, err == nil && len(raw) <= maxCommitBytes
}

// Use the v2 fanout table to search only IDs with the same first byte.
// Read individual IDs and offsets so heap use is independent of pack size.
func findPackOffset(path string, target []byte, hashLen int) (int64, bool) {
	if len(target) != hashLen || (hashLen != 20 && hashLen != 32) {
		return 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var header [8 + 256*4]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:8]) != "\xfftOc\x00\x00\x00\x02" {
		return 0, false
	}
	count := func(i int) int64 { return int64(binary.BigEndian.Uint32(header[8+i*4:])) }
	lo, hi := int64(0), count(int(target[0]))
	if target[0] != 0 {
		lo = count(int(target[0]) - 1)
	}
	n := count(255)
	if lo >= hi || hi > n {
		return 0, false
	}
	const names = int64(len(header))
	offsets := names + n*(int64(hashLen)+4) // IDs and CRCs
	large := offsets + n*4
	st, err := f.Stat()
	if err != nil || st.Size() < large+2*int64(hashLen) {
		return 0, false
	}
	var buf [32]byte
	for lo < hi {
		mid := (lo + hi) / 2
		if _, err := f.ReadAt(buf[:hashLen], names+mid*int64(hashLen)); err != nil {
			return 0, false
		}
		switch bytes.Compare(buf[:hashLen], target) {
		case -1:
			lo = mid + 1
		case 1:
			hi = mid
		default:
			if _, err := f.ReadAt(buf[:4], offsets+mid*4); err != nil {
				return 0, false
			}
			off := binary.BigEndian.Uint32(buf[:4])
			if off&0x80000000 == 0 {
				return int64(off), true
			}
			pos := large + int64(off&0x7fffffff)*8
			if pos+8 > st.Size()-2*int64(hashLen) {
				return 0, false
			}
			if _, err := f.ReadAt(buf[:8], pos); err != nil {
				return 0, false
			}
			return int64(binary.BigEndian.Uint64(buf[:8])), true
		}
	}
	return 0, false
}

// Only ordinary commits have a directly readable author header. Leave
// delta resolution and other object types to the existing git log fallback.
func readPackedCommit(path string, offset int64) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var header [12]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:4]) != "PACK" || offset < 12 {
		return nil, false
	}
	if v := binary.BigEndian.Uint32(header[4:8]); v != 2 && v != 3 {
		return nil, false
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, false
	}
	r := bufio.NewReader(f)
	b, err := r.ReadByte()
	if err != nil || (b>>4)&7 != 1 {
		return nil, false
	}
	size := int(b & 15)
	for shift := 4; b&128 != 0; shift += 7 {
		b, err = r.ReadByte()
		if err != nil || shift > 20 {
			return nil, false
		}
		size |= int(b&127) << shift
	}
	if size > maxCommitBytes {
		return nil, false
	}
	data, ok := inflateCommit(r)
	return data, ok && len(data) == size
}

func parseCommitAuthorTime(body []byte) (time.Time, bool) {
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		if len(line) == 0 {
			break
		}
		if author, ok := bytes.CutPrefix(line, []byte("author ")); ok {
			return parseGitAuthorLine(string(author))
		}
	}
	return time.Time{}, false
}

func parseGitAuthorLine(s string) (time.Time, bool) {
	fields := strings.Fields(s)
	if len(fields) < 3 {
		return time.Time{}, false
	}
	tsStr, tz := fields[len(fields)-2], fields[len(fields)-1]
	if len(tz) != 5 || (tz[0] != '+' && tz[0] != '-') {
		return time.Time{}, false
	}
	hours, err1 := strconv.Atoi(tz[1:3])
	mins, err2 := strconv.Atoi(tz[3:5])
	if err1 != nil || err2 != nil || hours > 23 || mins > 59 {
		return time.Time{}, false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	offset := (hours*60 + mins) * 60
	if tz[0] == '-' {
		offset = -offset
	}
	return time.Unix(ts, 0).In(time.FixedZone("", offset)), true
}
