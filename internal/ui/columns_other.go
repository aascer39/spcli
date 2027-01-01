//go:build !windows

package ui

import "os"

// Non-Windows builds use COLUMNS or the default width.
func terminalColumns(*os.File) int { return 0 }

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func terminalSupportsANSI(f *os.File) bool { return isTerminal(f) }
