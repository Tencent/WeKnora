package interfaces

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

var (
	ErrDocumentShareLinkNotFound      = errors.New("document share link or source not found")
	ErrDocumentShareLinkLoginRequired = errors.New("sign in as the document share recipient")
	ErrDocumentShareLinkRecipient     = errors.New("recipient must match one active registered user")
)

type DocumentShareLinkRepository interface {
	Issue(ctx context.Context, link *types.DocumentShareLink) error
	List(ctx context.Context, issuerID, knowledgeID string) ([]types.DocumentShareLink, error)
	Revoke(ctx context.Context, id, issuerID string, now time.Time) error
	Resolve(ctx context.Context, hash, readerID string, now time.Time) (*types.Knowledge, error)
}
