//go:build !windows

package apiauth

import "os"

// createPrivateFile creates path exclusively with mode 0600. POSIX
// filesystems apply the mode atomically at creation, so the file is never
// observable with broader permissions.
func createPrivateFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// publishPrivateFile atomically creates path only if it is absent.
// The caller removes the temporary link after publication.
func publishPrivateFile(temporary, path string) error {
	return os.Link(temporary, path)
}
