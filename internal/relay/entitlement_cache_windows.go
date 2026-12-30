package relay

import (
	"context"

	"github.com/croutoncreations/redline/internal/winstate"
)

type entitlementCacheOperation struct{ *winstate.Operation }

func beginEntitlementCacheOperation(path string) (*entitlementCacheOperation, error) {
	return beginEntitlementCacheOperationContext(context.Background(), path)
}

func beginEntitlementCacheOperationContext(ctx context.Context, path string) (*entitlementCacheOperation, error) {
	op, err := winstate.Begin(ctx, path)
	if err != nil {
		return nil, err
	}
	return &entitlementCacheOperation{op}, nil
}

func (op *entitlementCacheOperation) close() { _ = op.Close() }

func (op *entitlementCacheOperation) read() ([]byte, bool, error) { return op.Read(maxIssuerBody) }

func (op *entitlementCacheOperation) write(raw []byte) error { return op.Write(raw, nil) }

// Write uses MOVEFILE_WRITE_THROUGH, including on the first publication.
func (op *entitlementCacheOperation) syncDirectory() error { return nil }
