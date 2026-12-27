package harness

import (
	"context"
	"io"
	"testing"

	"github.com/croutoncreations/redline/internal/process"
)

type duetExit int

func (d duetExit) Run(context.Context, process.Command) (int, error) { return int(d), nil }
func TestDuetRunnerOutcome(t *testing.T) {
	for _, code := range []int{0, 1} {
		a := Adapter{Runner: duetExit(code)}
		result, err := a.runDuet(t.Context(), process.Command{}, io.Discard, io.Discard, Result{})
		if err != nil || result.ExitCode != code || (result.Failure != "") != (code != 0) {
			t.Fatalf("%+v %v", result, err)
		}
	}
}
