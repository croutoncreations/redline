//go:build !windows

package followups

import (
	"os"
	"syscall"
)

// openNoFollow opens path read-only, refusing a final symlink. O_NONBLOCK
// keeps a FIFO from blocking the open; the caller refuses non-regular files.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
