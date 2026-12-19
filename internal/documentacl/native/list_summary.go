package native

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
)

// SummaryReader loads document policy status for a page of authorized documents.
type SummaryReader interface {
	Summaries(context.Context, int64, string, []string) (map[string]store.Summary, error)
}

type documentStatus struct {
	Mode      policy.Mode   `json:"mode"`
	Status    policy.Status `json:"status"`
	ExpiresAt *time.Time    `json:"expires_at,omitempty"`
	CanManage bool          `json:"can_manage"`
	TenantID  uint64        `json:"tenant_id"`
}

type listedDocument struct {
	*types.Knowledge
	ACL documentStatus `json:"document_acl"`
}

// PresentList attaches only status and an action hint. The management
// endpoint independently verifies native write access, role and ownership.
func PresentList(ctx context.Context, tenant uint64, kb string, docs []*types.Knowledge) (any, error) {
	scope, err := getListScope(ctx, tenant, kb)
	if err != nil {
		return nil, err
	}
	if scope.summaries == nil {
		return docs, nil
	}
	resolved, err := ResolveContext(ctx, nil)
	if err != nil || resolved.Principal.Kind != policy.User {
		return docs, nil
	}
	caller := types.CallerFromContext(ctx)
	ids := make([]string, len(docs))
	for i, d := range docs {
		if d == nil || d.ID == "" || d.TenantID != tenant || d.KnowledgeBaseID != kb {
			return nil, ErrRetrievalUnavailable
		}
		ids[i] = d.ID
	}
	states, err := scope.summaries.Summaries(ctx, int64(tenant), kb, ids)
	if err != nil {
		return nil, err
	}
	result := make([]listedDocument, 0, len(docs))
	for _, d := range docs {
		state, ok := states[d.ID]
		if !ok {
			return nil, ErrRetrievalUnavailable
		}
		manage := caller.UserID != "" && caller.UserID == resolved.Principal.ID && caller.TenantID == tenant &&
			(caller.Role.HasPermission(types.TenantRoleAdmin) || (caller.Role.HasPermission(access.CreatorRoleFloor) &&
				caller.UserID == state.CreatorID && caller.UserID == state.BaseCreatorID))
		result = append(
			result,
			listedDocument{
				Knowledge: d,
				ACL: documentStatus{
					Mode:      state.Mode,
					Status:    state.Status,
					ExpiresAt: state.ExpiresAt,
					CanManage: manage,
					TenantID:  tenant,
				},
			},
		)
	}
	return result, nil
}

// ManagementSummaries also provides a management-only policy directory.
type ManagementSummaries interface {
	SummaryReader
	RestrictedReferences(context.Context, int64, string, string, bool, int) ([]store.RestrictedReference, bool, error)
}
