package im

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// DirectMessagePolicyStore is the read side of the per-tenant direct-message
// policy. The interface lives in the IM package so the message layer does not
// depend on the repository package; the container wires the implementation in.
type DirectMessagePolicyStore interface {
	GetByTenant(ctx context.Context, tenantID uint64) (*types.IMDirectMessagePolicy, error)
}

// AllowDirectMessage decides whether a message may continue through the IM
// pipeline. Group messages are untouched. For direct messages the policy is
// fail-closed: a missing store, a missing tenant, a missing row, a read error,
// a disabled switch, an unreadable allowlist or a non-member identifier all deny.
//
// An allowlist entry matches either the message's app-scoped UserID (Feishu
// open_id) or its platform-wide UnionIDExtraKey (Feishu union_id). Keeping both
// lets operators use the easier-to-obtain union_id without breaking existing
// open_id entries, and lets platforms without union_id keep working unchanged.
func AllowDirectMessage(
	ctx context.Context, store DirectMessagePolicyStore, msg *IncomingMessage, tenantID uint64,
) bool {
	if msg == nil || msg.ChatType != ChatTypeDirect {
		return true
	}
	if store == nil || tenantID == 0 {
		return false
	}

	policy, err := store.GetByTenant(ctx, tenantID)
	if err != nil || policy == nil {
		return false
	}
	if !policy.Enabled {
		return false
	}

	ids, err := types.ParseAllowedOpenIDs(policy.AllowedOpenIDs)
	if err != nil {
		return false
	}
	unionID := strings.TrimSpace(msg.Extra[UnionIDExtraKey])
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if id == msg.UserID || (unionID != "" && id == unionID) {
			return true
		}
	}
	return false
}
