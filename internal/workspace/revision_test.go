package workspace_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	redprocess "github.com/croutoncreations/redline/internal/process"
	"github.com/croutoncreations/redline/internal/workspace"
)

func TestGitRevisionResolverReadsConfiguredBaseBranch(t *testing.T) {
	runner := &revisionRunner{}
	resolver := workspace.GitRevisionResolver{Runner: runner}
	revision, err := resolver.Resolve(context.Background(), domain.ExecutionProfile{
		Repository: "/repo", BaseBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if revision != "abc123" || runner.command.Name != "git" ||
		strings.Join(runner.command.Args, " ") != "-C /repo rev-parse --verify --end-of-options main^{commit}" {
		t.Fatalf("revision=%q command=%#v", revision, runner.command)
	}
}

type revisionRunner struct{ command redprocess.Command }

func (r *revisionRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	r.command = command
	_, _ = io.WriteString(command.Stdout, "abc123\n")
	return 0, nil
}

func TestGitRevisionResolverTreatsBaseBranchAsARevisionNotAnOption(t *testing.T) {
	repo := t.TempDir()
	// An inherited GIT_DIR (or work tree/index) would send both the fixture's
	// writes and the resolver's lookup to another repository, ignoring -C.
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "first")
	commit := git("rev-parse", "HEAD")
	git("tag", "-a", "-m", "release", "v1")

	resolve := func(base string) (string, error) {
		return workspace.GitRevisionResolver{}.Resolve(context.Background(),
			domain.ExecutionProfile{Repository: repo, BaseBranch: base})
	}
	// An annotated tag must resolve to the commit it points at, not the tag object.
	if got, err := resolve("v1"); err != nil || got != commit {
		t.Fatalf("tag revision = %q, %v; want commit %q", got, err, commit)
	}
	// A value shaped like a git option is not a revision.
	if got, err := resolve("--show-toplevel"); err == nil {
		t.Fatalf("option-shaped base branch resolved to %q; want an error", got)
	}
}
