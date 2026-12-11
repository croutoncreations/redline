//go:build windows

package followups

import "os"

// openNoFollow opens path read-only. Windows has no O_NOFOLLOW; the caller
// has already refused a symlink with Lstat and re-checks the opened file.
func openNoFollow(path string) (*os.File, error) {
	return os.Open(path)
}
