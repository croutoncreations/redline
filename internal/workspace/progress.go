package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	redprocess "github.com/croutoncreations/redline/internal/process"
)

// prepareProgressDirectory keeps service progress out of ordinary git add/commit
// operations. It does not overwrite repository files or follow existing links.
func (m Manager) prepareProgressDirectory(ctx context.Context, directory string) error {
	var tracked bytes.Buffer
	code, err := m.runner().Run(ctx, redprocess.Command{Name: "git", Args: []string{"-C", directory, "ls-files", "--", ".redline"}, Env: redprocess.ServiceEnvironment(), Stdout: &tracked})
	if err != nil || code != 0 {
		return fmt.Errorf("cannot inspect tracked progress files")
	}
	if tracked.Len() != 0 {
		return fmt.Errorf("cannot store private progress: .redline contains tracked repository files")
	}
	for _, dir := range []string{filepath.Join(directory, ".redline"), filepath.Join(directory, ".redline", "progress")} {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create progress directory: %w", err)
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("progress directory must not be a symlink or file")
		}
	}
	ignore := filepath.Join(directory, ".redline", ".gitignore")
	file, err := os.OpenFile(ignore, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		_, writeErr := file.WriteString("*\n")
		closeErr := file.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(ignore)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("progress ignore rules must be a regular file")
	}
	code, err = m.runner().Run(ctx, redprocess.Command{Name: "git", Args: []string{"-C", directory, "check-ignore", "--no-index", "-q", "--", ".redline/progress/continuation.md"}, Env: redprocess.ServiceEnvironment()})
	if err != nil || code != 0 {
		return fmt.Errorf("progress files are not ignored; add .redline/ to this workspace's ignore rules")
	}
	return nil
}
