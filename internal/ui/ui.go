package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
)

// Table prints a simple aligned table.
func Table(w io.Writer, headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, row := range rows {
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	_ = tw.Flush()
}

// JSON writes indented JSON to w.
func JSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// IsTerminal reports whether f is attached to an interactive terminal.
func IsTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// Confirm asks a yes/no question on stdin. Default is no.
func Confirm(question string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

// ColorEnabled decides whether ANSI colors should be used.
func ColorEnabled(mode string) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "never", "false", "off":
		return false
	case "always", "true", "on":
		return true
	}
	return IsTerminal(os.Stdout)
}

func color(enabled bool, code, s string) string {
	if !enabled {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Green(enabled bool, s string) string  { return color(enabled, "32", s) }
func Red(enabled bool, s string) string    { return color(enabled, "31", s) }
func Yellow(enabled bool, s string) string { return color(enabled, "33", s) }
func Cyan(enabled bool, s string) string   { return color(enabled, "36", s) }

func Bold(enabled bool, s string) string { return color(enabled, "1", s) }
func Dim(enabled bool, s string) string  { return color(enabled, "2", s) }
