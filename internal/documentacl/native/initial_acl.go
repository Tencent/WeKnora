package native

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/principal"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

type (
	initialACLKey         struct{}
	initialExternalACLKey struct{}
	initialExternalACL    struct {
		update store.ExternalUpdate
		audit  store.ExternalAuditWriter
	}
)

type initialACL struct {
	tenant uint64
	kb     string
	actor  string
	grants []policy.Subject
	audit  store.AuditWriter
}

// PrepareInitialLocalACL is a server-only creation plan. Callers must first
// enforce native KB write and ownership requirements. It does not register an
// upload API or authorize an operation by itself.
func PrepareInitialLocalACL(
	ctx context.Context,
	tenant uint64,
	kb string,
	grants []policy.Subject,
	audit store.AuditWriter,
) (context.Context, error) {
	if ctx == nil || tenant == 0 || tenant > math.MaxInt32 || kb == "" || strings.TrimSpace(kb) != kb || audit == nil ||
		len(grants) > 1000 ||
		!store.ValidLocalGrants(grants) {
		return nil, store.ErrInvalid
	}
	if ctx.Value(initialExternalACLKey{}) != nil {
		return nil, store.ErrInvalid
	}
	p, ok := types.PrincipalFromContext(ctx)
	caller := types.CallerFromContext(ctx)
	_, hasScope := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || p.Type != types.PrincipalWebUser || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb ||
		hasScope ||
		p.ID == "" ||
		p.ID != caller.UserID ||
		caller.TenantID == 0 {
		return nil, principal.ErrUnsupportedCaller
	}
	return context.WithValue(
		ctx,
		initialACLKey{},
		initialACL{tenant: tenant, kb: kb, actor: p.ID, grants: append([]policy.Subject(nil), grants...), audit: audit},
	), nil
}

// PrepareInitialExternalACL attaches a server-trusted connector creation plan.
// The caller must establish the source association from trusted connector
// configuration, not document metadata or an HTTP-supplied ACL. No route is
// registered by this function.
func PrepareInitialExternalACL(
	ctx context.Context,
	tenant uint64,
	kb, source, externalID, namespace, actor string,
	audit store.ExternalAuditWriter,
) (context.Context, error) {
	clean := func(value string) bool { return value != "" && strings.TrimSpace(value) == value }
	if ctx == nil || tenant == 0 || tenant > math.MaxInt32 || !clean(kb) || !clean(source) || !clean(externalID) ||
		!clean(namespace) ||
		!clean(actor) ||
		audit == nil {
		return nil, store.ErrInvalid
	}
	if ctx.Value(initialACLKey{}) != nil || ctx.Value(initialExternalACLKey{}) != nil {
		return nil, store.ErrInvalid
	}
	plan := initialExternalACL{
		update: store.ExternalUpdate{
			TenantID:           int64(tenant),
			KnowledgeBaseID:    kb,
			SourceID:           source,
			ExternalDocumentID: externalID,
			IdentityNamespace:  namespace,
			Actor:              actor,
			Status:             policy.Pending,
		},
		audit: audit,
	}
	return context.WithValue(ctx, initialExternalACLKey{}, plan), nil
}

// RecordCreatedKnowledge is called inside the native document insert
// transaction. Creator, optional initial ACL, protection marker and audit
// commit together or all roll back. No ACL plan preserves upstream creation.
func RecordCreatedKnowledge(ctx context.Context, tx *gorm.DB, document *types.Knowledge) error {
	if err := RecordNativeCreator(ctx, tx, document); err != nil {
		return err
	}
	if plan, ok := ctx.Value(initialExternalACLKey{}).(initialExternalACL); ok {
		if int64(document.TenantID) != plan.update.TenantID ||
			document.KnowledgeBaseID != plan.update.KnowledgeBaseID ||
			plan.audit == nil {
			return store.ErrInvalid
		}
		plan.update.KnowledgeID = document.ID
		_, err := store.New(tx).UpdateExternal(ctx, plan.update, plan.audit)
		return err
	}
	plan, ok := ctx.Value(initialACLKey{}).(initialACL)
	if !ok {
		return nil
	}
	if document.TenantID != plan.tenant || document.KnowledgeBaseID != plan.kb || plan.audit == nil {
		return store.ErrInvalid
	}
	p, ok := types.PrincipalFromContext(ctx)
	caller := types.CallerFromContext(ctx)
	if !ok || p.Type != types.PrincipalWebUser || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb ||
		p.ID != plan.actor ||
		caller.UserID != plan.actor {
		return principal.ErrUnsupportedCaller
	}
	_, err := store.New(tx).
		ReplaceLocalForKnowledgeBaseAudited(ctx, int64(
			document.TenantID,
		), document.ID, plan.kb, 0, policy.Restricted, plan.grants, plan.actor, plan.audit)
	if errors.Is(err, store.ErrKnowledgeBaseCopyInProgress) {
		return apperrors.NewConflictError(err.Error())
	}
	return err
}
