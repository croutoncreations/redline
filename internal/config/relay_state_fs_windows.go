package config

import (
	"context"

	"github.com/croutoncreations/redline/internal/winstate"
)

var (
	relayStateBeforeRename = func() error { return nil }
	relayStateAfterRename  = func() error { return nil }
)

type relayStateOperation struct {
	*winstate.Operation
	committed bool
}

func beginRelayStateOperation(path string) (*relayStateOperation, error) {
	op, err := winstate.Begin(context.Background(), path)
	if err != nil {
		return nil, err
	}
	return &relayStateOperation{Operation: op}, nil
}

func (op *relayStateOperation) close() error {
	err := op.Close()
	if err != nil && op.committed {
		return &RelayStateCommitError{Err: err}
	}
	return err
}

func (op *relayStateOperation) read() ([]byte, bool, error) { return op.Read(1 << 20) }

func (op *relayStateOperation) write(raw []byte) error {
	if err := op.Write(raw, relayStateBeforeRename); err != nil {
		return err
	}
	op.committed = true
	if err := relayStateAfterRename(); err != nil {
		return &RelayStateCommitError{Err: err}
	}
	return nil
}
