package ui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

// View formats human-readable output. Width zero keeps pipe output unwrapped.
type View struct {
	out         io.Writer
	color       bool
	columns     int
	fieldIndent int
}

func New(out *os.File, enabled bool) View {
	v := View{out: out, color: enabled}
	if IsTerminal(out) {
		v.columns = terminalColumns(out)
		if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
			v.columns = min(n, 1000)
		}
		if v.columns <= 0 {
			v.columns = 100
		}
	}
	return v
}

func (v View) Section(title string) {
	if v.columns > 0 {
		for _, line := range wrap(title, v.columns) {
			fmt.Fprintln(v.out, color(v.color, "1;36", line))
		}
	}
}

// WithLabels aligns a series of fields to its longest localized key.
func (v View) WithLabels(keys []string) View {
	for _, k := range keys {
		v.fieldIndent = max(v.fieldIndent, cells(v.label(k))+3)
	}
	return v
}

func (v View) Field(label string, value any) {
	if b, ok := value.(bool); ok && v.columns > 0 {
		if b {
			value = "是"
		} else {
			value = "否"
		}
	}
	v.field(label, fmt.Sprint(value), "")
}

func (v View) WarningField(label, value string) {
	v.field(label, value, "33")
}

func (v View) field(label, value, tone string) {
	paint := func(line string) string { return color(v.color && tone != "", tone, line) }
	label = v.label(label) + ":"
	indent := max(18, v.fieldIndent, cells(label)+2)
	if v.columns == 0 {
		fmt.Fprintf(v.out, "%s%s%v\n", Cyan(v.color, label), strings.Repeat(" ", indent-cells(label)), paint(value))
		return
	}
	if indent+8 > v.columns {
		for _, line := range wrap(label, v.columns) {
			fmt.Fprintln(v.out, Cyan(v.color, line))
		}
		indent = 2
	} else {
		fmt.Fprint(v.out, Cyan(v.color, label), strings.Repeat(" ", indent-cells(label)))
	}
	for i, line := range wrap(plain(value), max(2, v.columns-indent)) {
		if i > 0 || indent == 2 {
			fmt.Fprint(v.out, strings.Repeat(" ", indent))
		}
		fmt.Fprintln(v.out, paint(line))
	}
}

// Check aligns wrapped diagnostic lines under the first line of detail.
func (v View) Check(mark, label, detail string) {
	indent := max(12, cells(label)+4)
	lines := wrap(plain(detail), v.columns-indent)
	fmt.Fprintf(v.out, "%s %s%s%s\n", mark, label, strings.Repeat(" ", indent-cells(label)-2), lines[0])
	for _, line := range lines[1:] {
		fmt.Fprintln(v.out, strings.Repeat(" ", indent)+line)
	}
}

func (v View) Next(message string) {
	if v.columns > 0 {
		v.Hint(message)
	}
}

func (v View) Hint(message string) {
	indent := "    "
	for i, line := range wrap(message, v.columns-len(indent)) {
		if i == 0 {
			fmt.Fprintf(v.out, "  %s %s\n", Cyan(v.color, "→"), line)
		} else {
			fmt.Fprintln(v.out, indent+line)
		}
	}
}

func (v View) Step(format string, args ...any) {
	fmt.Fprintf(v.out, "%s %s\n", Cyan(v.color, "›"), fmt.Sprintf(format, args...))
}

func (v View) Success(format string, args ...any) {
	fmt.Fprintf(v.out, "%s %s\n", Green(v.color, "✓"), fmt.Sprintf(format, args...))
}

func (v View) Empty(message string) {
	fmt.Fprintln(v.out, color(v.color, "2", message))
}

// cells measures plain text before adding ANSI styling.
func cells(s string) int {
	n := 0
	for _, r := range s {
		n += runeCells(r)
	}
	return n
}

func runeCells(r rune) int {
	if r < 128 {
		return 1
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func wrap(s string, limit int) []string {
	if limit <= 0 || s == "" {
		return []string{s}
	}
	var lines []string
	for s != "" {
		occupied, space := 0, 0
		end, next := len(s), len(s)
		for i, r := range s {
			if r == ' ' && i > 0 && s[i-1] != ' ' {
				space = i
			}
			n := runeCells(r)
			if occupied+n > limit && i > 0 {
				end, next = i, i
				if space > 0 {
					end = space
					next = len(s) - len(strings.TrimLeft(s[space:], " "))
				}
				break
			}
			occupied += n
		}
		lines = append(lines, s[:end])
		s = s[next:]
	}
	return lines
}

// Human-facing labels are localized only on the terminal. Existing text
// pipelines retain the original field names.
var labels = map[string]string{
	"Name": "名称", "App": "软件", "Version": "版本", "Source": "来源",
	"Updated": "更新时间", "Info": "状态", "Description": "说明",
	"Installed Version": "已安装", "Latest Version": "最新版本",
	"Missing Dependencies": "缺少依赖", "Hold": "锁定", "Arch": "架构",
	"From": "当前来源", "To": "目标来源", "Size": "大小", "Modified": "修改时间",
	"File": "文件", "Path": "路径", "Status": "状态", "Manifest": "清单",
	"Manifests": "清单数", "Detail": "详情", "SyncedAt": "同步时间",
	"Mode": "模式", "Upstream": "上游", "checkver": "检查版本", "autoupdate": "自动更新",
	"Installed": "安装状态", "Architecture": "架构", "Failed": "安装失败",
	"Manifest Path": "清单路径", "Website": "主页", "Dependencies": "依赖",
	"Candidates": "候选来源", "Metadata": "安装元数据",
}

func (v View) label(key string) string {
	if v.columns > 0 && labels[key] != "" {
		return labels[key]
	}
	return key
}

var statusText = strings.NewReplacer(
	"Global install", "全局安装", "Held package", "已锁定", "Deprecated", "已弃用",
	"Manifest removed", "清单已移除", "Install failed", "安装失败", "Unknown", "未知",
	"Architecture: ", "架构: ", "Error: ", "错误: ", "Outdated", "可更新",
)

// Table allocates space to short columns first. On very narrow screens
// switch to labeled records to keep identifiers and paths readable.
func (v View) Table(title string, headers []string, rows [][]string) {
	if len(headers) == 0 {
		return
	}
	if title != "" {
		v.Section(fmt.Sprintf("%s  ·  %d", title, len(rows)))
	}
	if len(rows) == 0 {
		v.Empty("暂无记录")
		return
	}
	// One table may contain hundreds of rows or wrapped lines. Write in
	// chunks so redirected output does not issue a system call per line.
	buffer := bufio.NewWriter(v.out)
	defer buffer.Flush()
	v.out = buffer
	if v.columns == 0 && !v.color {
		writePlainTable(buffer, headers, rows)
		return
	}
	titles := make([]string, len(headers))
	for i, h := range headers {
		titles[i] = v.label(h)
	}
	widths := make([]int, len(headers))
	minimum := 2 * (len(headers) - 1)
	for i, h := range titles {
		widths[i] = cells(h)
		minimum += widths[i]
	}
	if v.columns > 0 && (minimum > v.columns || v.columns < 48) {
		v = v.WithLabels(headers)
		for i, row := range rows {
			if i > 0 {
				fmt.Fprintln(v.out)
			}
			for j, h := range headers {
				if j < len(row) && row[j] != "" {
					v.Field(h, v.cell(h, row[j]))
				}
			}
		}
		return
	}
	natural := make([]int, len(headers))
	for _, row := range rows {
		for i, cell := range row {
			if i < len(headers) {
				natural[i] = max(natural[i], cells(v.cell(headers[i], cell)))
			}
		}
	}
	if v.columns == 0 {
		for i := range widths {
			widths[i] = max(widths[i], natural[i])
		}
	} else {
		remaining := v.columns - minimum
		for remaining > 0 {
			prev := remaining
			for i := range headers {
				if remaining == 0 {
					break
				}
				if widths[i] < natural[i] {
					widths[i]++
					remaining--
				}
			}
			if prev == remaining {
				break
			}
		}
	}
	v.row(headers, titles, widths, true)
	if v.columns > 0 {
		rule := make([]string, len(headers))
		for i, n := range widths {
			rule[i] = strings.Repeat("─", n)
		}
		fmt.Fprintln(v.out, color(v.color, "2", strings.Join(rule, "  ")))
	}
	for _, row := range rows {
		v.row(headers, row, widths, false)
	}
}

func writePlainTable(out *bufio.Writer, headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = cells(h)
	}
	for _, row := range rows {
		for i, value := range row[:min(len(row), len(widths))] {
			// Replacing a control character with a space preserves its width.
			widths[i] = max(widths[i], cells(value))
		}
	}
	write := func(row []string) {
		var line strings.Builder
		for i, value := range row[:min(len(row), len(widths))] {
			if i > 0 {
				line.WriteString("  ")
			}
			text := plain(value)
			line.WriteString(text)
			if i+1 < len(row) {
				line.WriteString(strings.Repeat(" ", widths[i]-cells(text)))
			}
		}
		out.WriteString(strings.TrimRight(line.String(), " "))
		out.WriteByte('\n')
	}
	write(headers)
	for _, row := range rows {
		write(row)
	}
}

// Translate status tags without modifying rows or translating software names.
func (v View) cell(header, value string) string {
	if header == "Info" && v.columns > 0 {
		value = statusText.Replace(value)
	}
	return plain(value)
}

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func (v View) row(headers, row []string, widths []int, header bool) {
	parts := make([][]string, len(widths))
	height := 1
	for i, s := range row {
		if i >= len(widths) {
			break
		}
		if !header {
			s = v.cell(headers[i], s)
		} else {
			s = plain(s)
		}
		parts[i] = wrap(s, widths[i])
		height = max(height, len(parts[i]))
	}
	for line := 0; line < height; line++ {
		var b strings.Builder
		for i, lines := range parts {
			value := ""
			if line < len(lines) {
				value = lines[line]
			}
			n := cells(value)
			if value != "" && v.color {
				switch {
				case header:
					value = color(v.color, "1;36", value)
				case (headers[i] == "Info" || headers[i] == "Status") && (strings.Contains(value, "可更新") || strings.Contains(value, "错误") || strings.Contains(value, "失败") || value == "conflict"):
					value = Yellow(v.color, value)
				case i == 0:
					value = color(v.color, "1", value)
				case value == "-" || value == "unknown" || value == "no":
					value = color(v.color, "2", value)
				case value == "yes" || headers[i] == "Latest Version" || strings.Contains(value, " -> "):
					value = Green(v.color, value)
				}
			}
			b.WriteString(value)
			if i < len(parts)-1 {
				b.WriteString(strings.Repeat(" ", max(0, widths[i]-n)+2))
			}
		}
		fmt.Fprintln(v.out, strings.TrimRight(b.String(), " "))
	}
}
