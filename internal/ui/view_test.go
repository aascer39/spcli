package ui

import (
	"bytes"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestDisplayCells(t *testing.T) {
	for s, want := range map[string]int{"nu": 2, "软件": 4, "清单：v2": 8, "e\u0301": 1, "Ａ1": 3} {
		if got := cells(s); got != want {
			t.Errorf("%q: width %d want %d", s, got, want)
		}
	}
}

func TestWrapPreservesWordsWhenTheyFit(t *testing.T) {
	if got := wrap("The portable tool supports 中文", 14); !slices.Equal(got, []string{"The portable", "tool supports", "中文"}) {
		t.Fatalf("wrapped prose = %q", got)
	}
	if got := wrap("D:/Scoop/apps/example", 8); strings.Join(got, "") != "D:/Scoop/apps/example" || len(got) != 3 {
		t.Fatalf("wrapped path = %q", got)
	}
}

type tableOutput struct {
	bytes.Buffer
	writes int
}

func (w *tableOutput) Write(p []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(p)
}

func TestRedirectedTableBatchesPlainRows(t *testing.T) {
	out := &tableOutput{}
	rows := make([][]string, 200)
	for i := range rows {
		rows[i] = []string{"工具", "1.0", "one\ttwo"}
	}
	View{out: out}.Table("软件", []string{"Name", "Version", "Description"}, rows)
	if out.writes > 2 || strings.Count(out.String(), "工具  1.0      one two\n") != len(rows) {
		t.Fatalf("writes = %d, output begins %q", out.writes, out.String()[:min(out.Len(), 80)])
	}
}

func TestWindowsNullIsNotAConsole(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("uses the Windows NUL device")
	}
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f) || terminalSupportsANSI(f) || New(f, false).columns != 0 {
		t.Fatal("NUL should use redirected output")
	}
}

func TestTableLayouts(t *testing.T) {
	ansi := regexp.MustCompile("\x1b\\[[0-9;]*m")
	headers := []string{"Name", "Version", "Description"}
	desc := strings.Repeat("可移植工具", 10)
	rows := [][]string{{"中文", "1.0", desc}, {"demo", "3.0", "a\tb\nc"}}
	for _, n := range []int{0, 28, 48, 80, 120} {
		var buf bytes.Buffer
		view := View{out: &buf, columns: n, color: n > 0}
		view.Table("结果", headers, rows)
		raw := buf.String()
		s := ansi.ReplaceAllString(raw, "")
		if n == 0 {
			if raw != s || strings.Contains(raw, "结果") || !strings.HasPrefix(raw, "Name  Version") || !strings.Contains(raw, desc) {
				t.Fatalf("pipe: %q", raw)
			}
		} else {
			if raw == s || !strings.Contains(s, "结果") || !strings.Contains(s, "名称") {
				t.Fatalf("missing terminal formatting: %q", raw)
			}
			for _, line := range strings.Split(s, "\n") {
				if cells(line) > n {
					t.Fatalf("width %d: %q", n, line)
				}
			}
		}
		if strings.Count(s, "可") != 10 {
			t.Fatalf("lost text in %d columns: %s", n, s)
		}
		if n == 0 || n >= 48 {
			if !strings.Contains(s, "中文  1.0") || !strings.Contains(s, "demo  3.0") {
				t.Fatalf("columns are not aligned: %s", s)
			}
		}
	}
}

func TestColorModes(t *testing.T) {
	t.Setenv("TERM", "xterm")
	t.Setenv("NO_COLOR", "")
	if ColorEnabled("never") || !ColorEnabled("always") {
		t.Fatal("explicit color mode")
	}
	t.Setenv("NO_COLOR", "1")
	if ColorEnabled("always") {
		t.Fatal("NO_COLOR ignored")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if ColorEnabled("always") {
		t.Fatal("dumb terminal should have plain output")
	}
}

func TestFieldsAndEmptyTable(t *testing.T) {
	var b bytes.Buffer
	v := View{out: &b, columns: 54}
	v.Field("工作区", "test")
	v.Field("Name", "test")
	v.Table("软件清单", []string{"Name"}, nil)
	lines := strings.Split(b.String(), "\n")
	if cells(strings.Split(lines[0], "test")[0]) != cells(strings.Split(lines[1], "test")[0]) {
		t.Fatalf("field alignment: %q", b.String())
	}
	if strings.Contains(b.String(), "\x1b") || !strings.Contains(b.String(), "软件清单") {
		t.Fatal(b.String())
	}
}

func TestLongFieldAlignmentAndWrapping(t *testing.T) {
	const key = "bucket.prefer_personal"
	const path = "D:/Apps/我的软件/portable-app/current/manifest.json"
	var b bytes.Buffer
	v := View{out: &b, columns: 42}
	v = v.WithLabels([]string{"Name", key})
	v.Field("Name", "demo")
	v.Field(key, path)
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected multi-line path: %s", b.String())
	}
	indent := cells(strings.Split(lines[0], "demo")[0])
	var joined strings.Builder
	for _, line := range lines[1:] {
		if cells(line) > 42 {
			t.Fatalf("line too long: %s", line)
		}
		if strings.HasPrefix(line, key) {
			if !strings.HasSuffix(strings.Split(line, "D:/")[0], "  ") {
				t.Fatalf("alignment: %s", line)
			}
			joined.WriteString(strings.TrimSpace(strings.TrimPrefix(line, key+":")))
		} else {
			if !strings.HasPrefix(line, strings.Repeat(" ", indent)) {
				t.Fatalf("continuation: %s", line)
			}
			joined.WriteString(strings.TrimSpace(line))
		}
	}
	if joined.String() != path {
		t.Fatal(joined.String())
	}
}

func TestStatusPreview(t *testing.T) {
	var b bytes.Buffer
	v := View{out: &b, columns: 72}
	v.Table("可更新的软件", []string{"Name", "Version", "Source", "Info"}, [][]string{
		{"nu", "0.99 -> 1.0", "main", "Outdated"},
		{"示例工具", "1.0 -> 3.0", "extras", "Outdated"},
	})
	v.Next("运行 scoop-sp update nu 升级 nu。")
	t.Log("\n" + b.String())
	if !strings.Contains(b.String(), "  可更新") || !strings.Contains(b.String(), "1.0 -> 3.0") || !strings.Contains(b.String(), "scoop-sp update nu") {
		t.Fatal("missing version or next step")
	}
}
