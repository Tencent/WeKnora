package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// SessionSecretRepository persists session secrets. Reads return only rows
// of the given workspace that are unexpired at now and whose session still
// exists.
type SessionSecretRepository interface {
	Upsert(ctx context.Context, secret *types.SessionSecret) error
	Delete(ctx context.Context, sessionID, name string) (bool, error)
	// Find returns the session's live secrets; an empty names returns all.
	Find(ctx context.Context, tenantID uint64, sessionID string, names []string, now time.Time,
	) ([]*types.SessionSecret, error)
	// Purge deletes secrets that expired by now or whose session is gone.
	Purge(ctx context.Context, now time.Time) (int64, error)
}
