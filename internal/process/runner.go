package process

import (
	"context"
	"io"
)

type Command struct {
	Name   string
	Args   []string
	Dir    string
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

type Runner interface {
	Run(context.Context, Command) (int, error)
}

// OrExec returns r, or ExecRunner (real os/exec) when r is nil. Packages that
// accept an optional Runner test seam resolve it with this instead of each
// repeating the nil check.
func OrExec(r Runner) Runner {
	if r != nil {
		return r
	}
	return ExecRunner{}
}
