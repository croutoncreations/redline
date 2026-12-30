//go:build windows

package process

import (
	"os/exec"
	"syscall"
)

// configureShellCommandLine hands a ShellCommand script to cmd.exe as written.
// Go quotes arguments by escaping inner quotes with backslashes, which cmd.exe
// does not understand. /S makes cmd remove exactly the outer pair added here.
func configureShellCommandLine(cmd *exec.Cmd, command Command) {
	if command.Name != "cmd" || len(command.Args) != 2 || command.Args[0] != "/C" {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `cmd /S /C "` + command.Args[1] + `"`,
	}
}
