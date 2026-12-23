package native

import (
	"context"
	"errors"
	"math"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
)

// CreatorReader looks up the recorded creator of a document.
type CreatorReader interface {
	Creator(context.Context, int64, string) (string, error)
}

// ManagementGate requires native management permission and a permitted document manager.
type ManagementGate struct {
	bases     KnowledgeBaseReader
	documents KnowledgeReader
	shares    access.KBShareLookup
	creators  CreatorReader
}

// NewManagementGate wires native role, sharing, document and creator lookups for policy management.
func NewManagementGate(
	bases KnowledgeBaseReader,
	documents KnowledgeReader,
	shares access.KBShareLookup,
	creators CreatorReader,
) *ManagementGate {
	return &ManagementGate{bases: bases, documents: documents, shares: shares, creators: creators}
}

// Authorize intersects native KB write access and ownership/RBAC checks with
// the extension's document-creator or owner-tenant Admin/Owner rule.
func (g *ManagementGate) Authorize(ctx context.Context, tenant int64, kbID, documentID string) (string, error) {
	if g == nil || g.bases == nil || g.documents == nil || g.creators == nil || tenant <= 0 || kbID == "" ||
		documentID == "" {
		return "", aclservice.ErrManagementDenied
	}
	caller := types.CallerFromContext(ctx)
	resolved, err := ResolveContext(ctx, nil)
	if err != nil || resolved.Principal.Kind != policy.User || caller.UserID == "" ||
		caller.UserID != resolved.Principal.ID {
		return "", aclservice.ErrManagementDenied
	}
	kb, err := g.bases.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return "", err
	}
	if kb == nil || kb.ID != kbID || kb.DeletedAt.Valid || kb.TenantID == 0 || kb.TenantID > math.MaxInt32 ||
		int64(kb.TenantID) != tenant {
		return "", aclservice.ErrManagementDenied
	}
	doc, err := g.documents.GetKnowledgeByIDOnly(ctx, documentID)
	if err != nil {
		return "", err
	}
	if doc == nil || doc.ID != documentID || doc.DeletedAt.Valid || doc.KnowledgeBaseID != kbID ||
		doc.TenantID != kb.TenantID {
		return "", aclservice.ErrManagementDenied
	}
	if _, err := access.ResolveKB(ctx, access.KBRequest{
		Caller: caller,
	}, kb, types.OrgRoleEditor, g.shares, nil); err != nil {
		if errors.Is(err, access.ErrForbidden) || errors.Is(err, access.ErrUnauthorized) ||
			errors.Is(err, access.ErrNotFound) {
			return "", aclservice.ErrManagementDenied
		}
		return "", err
	}
	_, err = access.CheckOwnershipOrRole(
		access.OwnershipRequest{UserID: caller.UserID, Role: caller.Role, Enforce: true},
		types.TenantRoleAdmin,
		func() (string, error) { return kb.CreatorID, nil },
	)
	if errors.Is(err, access.ErrOwnershipForbidden) {
		return "", aclservice.ErrManagementDenied
	}
	if err != nil {
		return "", err
	}
	if caller.TenantID == kb.TenantID && caller.Role.HasPermission(types.TenantRoleAdmin) {
		return caller.UserID, nil
	}
	creator, err := g.creators.Creator(ctx, tenant, documentID)
	if errors.Is(err, store.ErrNotFound) {
		return "", aclservice.ErrManagementDenied
	}
	if err != nil {
		return "", err
	}
	if creator != caller.UserID || !caller.Role.HasPermission(access.CreatorRoleFloor) {
		return "", aclservice.ErrManagementDenied
	}
	return caller.UserID, nil
}
