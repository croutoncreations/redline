//go:build !windows

package process

import "os/exec"

// configureShellCommandLine does nothing: /bin/sh receives its script as one
// argument, with no command line to quote.
func configureShellCommandLine(*exec.Cmd, Command) {}
