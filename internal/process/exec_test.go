package process_test

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	redprocess "github.com/croutoncreations/redline/internal/process"
)

func TestExecRunnerAlignsPWDWithCommandDirectory(t *testing.T) {
	directory := t.TempDir()
	var output bytes.Buffer
	exitCode, err := (redprocess.ExecRunner{}).Run(context.Background(), redprocess.Command{
		Name: "/usr/bin/env", Dir: directory, Env: []string{"PATH=/usr/bin:/bin", "PWD=/wrong/directory"},
		Stdout: &output,
	})
	if err != nil || exitCode != 0 {
		t.Fatalf("exit_code=%d err=%v", exitCode, err)
	}
	for _, line := range strings.Split(output.String(), "\n") {
		if line == "PWD="+directory {
			return
		}
	}
	t.Fatalf("environment did not contain corrected PWD: %q", output.String())
}

func TestExecRunnerHonorsExplicitEmptyEnvironment(t *testing.T) {
	var output bytes.Buffer
	exitCode, err := (redprocess.ExecRunner{}).Run(context.Background(), redprocess.Command{
		Name: "/usr/bin/env", Env: []string{},
		Stdout: &output,
	})
	if err != nil || exitCode != 0 {
		t.Fatalf("exit_code=%d err=%v", exitCode, err)
	}
	if output.Len() != 0 {
		t.Fatalf("expected empty environment, got: %q", output.String())
	}
}

// A command that leaves a background child holding its output pipe must not
// keep Run blocked once the context is done: without cmd.WaitDelay, Wait
// blocks until the orphan closes the pipe, ignoring the caller's timeout.
func TestExecRunnerReturnsAfterContextDoneWhenChildHoldsOutputPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var output bytes.Buffer
	done := make(chan error, 1)
	started := time.Now()
	go func() {
		_, err := (redprocess.ExecRunner{}).Run(ctx, redprocess.Command{
			Name: "/bin/sh", Args: []string{"-c", "sleep 20 & wait"},
			Env: []string{"PATH=/usr/bin:/bin"}, Stdout: &output,
		})
		done <- err
	}()
	select {
	case <-done:
		if elapsed := time.Since(started); elapsed > 10*time.Second {
			t.Fatalf("Run took %s after a 300ms context timeout", elapsed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run still blocked 10s after the context deadline; an orphaned child holds the output pipe")
	}
}
