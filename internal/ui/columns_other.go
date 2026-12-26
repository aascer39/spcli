//go:build !windows

package ui

import "os"

// Non-Windows builds use COLUMNS or the default width.
func terminalColumns(*os.File) int { return 0 }
