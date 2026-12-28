package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// waitDelay bounds how long Run keeps waiting for output copying after the
// command's process has exited or its context is done. A background child that
// inherited stdout/stderr would otherwise hold Run open until it exits.
const waitDelay = 5 * time.Second

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, command Command) (int, error) {
	cmd := exec.CommandContext(ctx, command.Name, command.Args...)
	cmd.Dir = command.Dir
	cmd.WaitDelay = waitDelay
	var environment []string
	if command.Env != nil {
		environment = append(make([]string, 0, len(command.Env)), command.Env...)
	} else {
		environment = os.Environ()
	}
	if command.Dir != "" {
		filtered := environment[:0]
		for _, variable := range environment {
			if !strings.HasPrefix(variable, "PWD=") {
				filtered = append(filtered, variable)
			}
		}
		cmd.Env = append(filtered, "PWD="+command.Dir)
	} else {
		cmd.Env = environment
	}
	cmd.Stdin = command.Stdin
	cmd.Stdout = command.Stdout
	cmd.Stderr = command.Stderr
	if command.WaitDelay > 0 {
		cmd.WaitDelay = command.WaitDelay
	}
	if command.KillGroup {
		configureKillGroup(cmd)
	}
	configureShellCommandLine(cmd, command)
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	// The command exited successfully but a background child still held its
	// output pipe when waitDelay expired. The command itself succeeded, so
	// report success; only the orphan's remaining output is dropped.
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return 0, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return exitError.ExitCode(), nil
	}
	return -1, err
}
