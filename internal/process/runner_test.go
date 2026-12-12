package process

import (
	"context"
	"testing"
)

type stubRunner struct{}

func (stubRunner) Run(context.Context, Command) (int, error) { return 0, nil }

func TestOrExec(t *testing.T) {
	if _, ok := OrExec(nil).(ExecRunner); !ok {
		t.Fatal("nil runner should default to ExecRunner")
	}
	if _, ok := OrExec(stubRunner{}).(stubRunner); !ok {
		t.Fatal("non-nil runner should be returned unchanged")
	}
}
