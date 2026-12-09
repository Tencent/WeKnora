// Package externalsync coordinates ACL refreshes from trusted providers.
package externalsync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

// Request identifies the bound document and actor for an ACL refresh.
type Request struct {
	TenantID                            int64
	KnowledgeBaseID, KnowledgeID, Actor string
}

// Result holds the source revision, expiry and grants returned by the trusted provider.
type Result struct {
	Revision  string
	ExpiresAt time.Time
	Subjects  []policy.Subject
}

// ProviderFunc must route by the server-owned source binding.
type ProviderFunc func(context.Context, store.ExternalTarget) (Result, error)

// Syncer coordinates versioned ACL refreshes for documents bound to an external source.
type Syncer struct {
	repository *store.Store
	provider   ProviderFunc
	audit      store.ExternalAuditWriter
}

// New connects the refresh service to its trusted provider and transactional audit writer.
func New(repository *store.Store, provider ProviderFunc, audit store.ExternalAuditWriter) *Syncer {
	return &Syncer{repository: repository, provider: provider, audit: audit}
}

// Sync clears the previous ACL before contacting the source. The Pending
// version belongs to this attempt and guards both success and failure writes.
func (s *Syncer) Sync(ctx context.Context, request Request) error {
	if s == nil || s.repository == nil || s.provider == nil || s.audit == nil || ctx == nil {
		return store.ErrInvalid
	}
	target, err := s.repository.ExternalTarget(ctx, request.TenantID, request.KnowledgeBaseID, request.KnowledgeID)
	if err != nil {
		return err
	}
	update := store.ExternalUpdate{
		TenantID: target.TenantID, KnowledgeBaseID: target.KnowledgeBaseID, KnowledgeID: target.KnowledgeID,
		SourceID: target.SourceID, ExternalDocumentID: target.ExternalDocumentID,
		IdentityNamespace: target.IdentityNamespace,
		Actor:             request.Actor, ExpectedVersion: target.Version, Status: policy.Pending,
	}
	version, err := s.repository.UpdateExternal(ctx, update, s.audit)
	if err != nil {
		return err
	}
	update.ExpectedVersion = version
	target.Version = version

	result, refreshErr := s.provider(ctx, target)
	if refreshErr == nil {
		refreshErr = ctx.Err()
	}
	if refreshErr == nil {
		active := update
		active.Status = policy.Active
		active.SourceRevision = result.Revision
		active.ExpiresAt = &result.ExpiresAt
		active.Grants = result.Subjects
		_, refreshErr = s.repository.UpdateExternal(ctx, active, s.audit)
		if refreshErr == nil || errors.Is(refreshErr, store.ErrConflict) {
			return refreshErr
		}
	}

	// Record failure even when fetching exhausted the caller's time budget.
	// If persistence fails, the already committed Pending policy denies access.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	update.Status = policy.Status("error")
	if _, err := s.repository.UpdateExternal(recordCtx, update, s.audit); err != nil {
		return errors.Join(refreshErr, fmt.Errorf("record external ACL failure: %w", err))
	}
	return refreshErr
}
