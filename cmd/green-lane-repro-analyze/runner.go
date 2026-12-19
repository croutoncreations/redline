package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Result files written by runRepro and read by analyze. Index i matches
// plan.Packages[i].
func resultFile(dir, side string, i int) string {
	return filepath.Join(dir, fmt.Sprintf("%s-%d.json", side, i))
}

// runRepro runs each planned package's tests twice, in fresh worktrees:
// once on the merge-base with the PR's test-side files overlaid, and once on
// the head commit. It never decides pass/fail; analyze does.
func runRepro(repo string, plan Plan, outDir string, log io.Writer) (resultErr error) {
	if plan.Error != "" || len(plan.Packages) == 0 {
		return nil
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create repro result directory %q: %w", outDir, err)
	}
	work, err := os.MkdirTemp("", "green-lane-repro-")
	if err != nil {
		return fmt.Errorf("create temporary repro workspace under %q: %w", os.TempDir(), err)
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove temporary repro workspace %q: %w; remove it manually", work, err))
		}
	}()

	baseTree := filepath.Join(work, "base")
	headTree := filepath.Join(work, "head")
	if err := addWorktree(repo, baseTree, plan.MergeBase); err != nil {
		return err
	}
	defer func() {
		if err := removeWorktree(repo, baseTree); err != nil {
			resultErr = errors.Join(resultErr, err)
		}
	}()
	if err := addWorktree(repo, headTree, plan.Head); err != nil {
		return err
	}
	defer func() {
		if err := removeWorktree(repo, headTree); err != nil {
			resultErr = errors.Join(resultErr, err)
		}
	}()

	if err := applyOverlay(repo, baseTree, plan.Overlay); err != nil {
		return fmt.Errorf("overlay PR test files onto base: %w", err)
	}

	for i, pkg := range plan.Packages {
		for _, side := range []struct{ name, tree string }{{"base", baseTree}, {"head", headTree}} {
			if err := goTest(side.tree, pkg, resultFile(outDir, side.name, i), log); err != nil {
				return err
			}
		}
	}
	return nil
}

func addWorktree(repo, dir, commit string) error {
	_, err := git(repo, "worktree", "add", "--quiet", "--detach", dir, commit)
	if err != nil {
		return fmt.Errorf("add detached repro worktree %q for commit %q from repository %q: %w; verify the commit exists and run git worktree prune if the path is stale", dir, commit, repo, err)
	}
	return nil
}

func removeWorktree(repo, dir string) error {
	if _, err := git(repo, "worktree", "remove", "--force", dir); err != nil {
		return fmt.Errorf("remove repro worktree %q from repository %q: %w; remove it manually with git worktree remove --force", dir, repo, err)
	}
	return nil
}

// applyOverlay writes the PR's version of every test-side file (Go test
// files and testdata fixtures) into tree, and removes the ones it deletes.
func applyOverlay(repo, tree string, files []OverlayFile) error {
	for _, f := range files {
		dst := filepath.Join(tree, filepath.FromSlash(f.Path))
		if !strings.HasPrefix(dst, filepath.Clean(tree)+string(os.PathSeparator)) {
			return fmt.Errorf("overlay path %q escapes the worktree", f.Path)
		}
		if f.Delete {
			if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove overlay path %q at %q: %w", f.Path, dst, err)
			}
			continue
		}
		content, err := git(repo, "cat-file", "blob", f.Blob)
		if err != nil {
			return fmt.Errorf("read overlay blob %q for path %q from repository %q: %w; regenerate the repro plan from commits available in that repository", f.Blob, f.Path, repo, err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("create parent directory %q for overlay path %q: %w", filepath.Dir(dst), f.Path, err)
		}
		if err := writeOverlayFile(dst, f.Mode, content); err != nil {
			return fmt.Errorf("write overlay path %q to %q with git mode %q: %w", f.Path, dst, f.Mode, err)
		}
	}
	return nil
}

// writeOverlayFile recreates a blob with its git mode, as git worktree add
// does on the head side: executable files keep their executable bit and
// symlinks stay symlinks. Without this, a fixture script would fail on base
// with "permission denied" and pass on head, which looks like a fails-before.
func writeOverlayFile(dst, mode, content string) error {
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove existing target: %w", err)
	}
	switch mode {
	case "120000":
		if err := os.Symlink(content, dst); err != nil {
			return fmt.Errorf("create symlink: %w", err)
		}
	case "100755":
		if err := os.WriteFile(dst, []byte(content), 0o755); err != nil {
			return fmt.Errorf("write executable file: %w", err)
		}
	case "100644", "":
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			return fmt.Errorf("write regular file: %w", err)
		}
	default:
		return fmt.Errorf("unsupported git mode %q; expected 100644, 100755, or 120000", mode)
	}
	return nil
}

// goTestArgs is the exact go test invocation for one package.
func goTestArgs(pkg PackagePlan) []string {
	return []string{"test", "-count=1", "-json", "-timeout=5m",
		"-run", "^(" + strings.Join(pkg.run(), "|") + ")$",
		goPackageArg(pkg.Dir)}
}

func goTest(tree string, pkg PackagePlan, out string, log io.Writer) error {
	f, err := os.Create(out)
	if err != nil {
		return fmt.Errorf("create go test result file %q for package %q in worktree %q: %w", out, pkg.Dir, tree, err)
	}
	// stderr (module downloads, toolchain notices) is kept apart so the
	// JSON stream stays parseable.
	errf, err := os.Create(out + ".stderr")
	if err != nil {
		closeErr := f.Close()
		return errors.Join(
			fmt.Errorf("create go test stderr file %q for package %q in worktree %q: %w", out+".stderr", pkg.Dir, tree, err),
			wrapCloseError(closeErr, out, pkg.Dir),
		)
	}
	args := goTestArgs(pkg)
	fmt.Fprintf(log, "[%s] go %s\n", filepath.Base(tree), strings.Join(args, " "))
	cmd := exec.Command("go", args...)
	cmd.Dir = tree
	cmd.Stdout = f
	cmd.Stderr = errf
	// A non-zero exit is the expected outcome on base; analyze reads the events.
	var resultErr error
	if err := cmd.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			resultErr = fmt.Errorf("start go test for package %q in worktree %q with results in %q: %w; verify the Go toolchain is installed and available on PATH", pkg.Dir, tree, out, err)
		}
	}
	resultErr = errors.Join(resultErr, wrapCloseError(f.Close(), out, pkg.Dir))
	resultErr = errors.Join(resultErr, wrapCloseError(errf.Close(), out+".stderr", pkg.Dir))
	return resultErr
}

func wrapCloseError(err error, path, pkg string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("close go test output file %q for package %q: %w; check the filesystem for write or device errors", path, pkg, err)
}
