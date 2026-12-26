//go:build !windows

package selfupdate

import "os"

// LinkCurrent mirrors Scoop's `current` junction with a symlink on non-Windows
// builds so the layout logic can be exercised by cross-platform tests.
func LinkCurrent(link, target string) error {
	return os.Symlink(target, link)
}
