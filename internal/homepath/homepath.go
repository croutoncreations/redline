// Package homepath shows file paths without naming the person's home folder.
// It imports nothing from Redline, so any package can use it.
package homepath

import (
	"os"
	"path/filepath"
	"strings"
)

// Abbreviate shows a path under the home folder as "~/…", so the user name on
// the Mac is not repeated in messages. Any other path, the home folder itself
// included, is returned unchanged. The path is not cleaned or expanded first.
func Abbreviate(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(path, filepath.Clean(home)+string(filepath.Separator)); ok {
			return "~/" + rest
		}
	}
	return path
}
