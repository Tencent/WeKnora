package native

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const documentAccessDenied types.AuditAction = "document_acl.access_denied"

// ContentDenialAudit records denied document access through the native audit service.
type ContentDenialAudit func(context.Context, uint64, string, string, policy.Principal)

// NewContentDenialAudit uses the native audit service and its repository's
// deduplication query. Repeated denials by the same actor in one workspace
// are sampled once per minute, independently of the document being requested.
func NewContentDenialAudit(audit interfaces.AuditLogService, repo interfaces.AuditLogRepository) ContentDenialAudit {
	return func(ctx context.Context, tenant uint64, kb, id string, principal policy.Principal) {
		if audit == nil || repo == nil {
			return
		}
		actorID := principal.ID
		role := string(principal.Kind)
		if principal.Kind == policy.User {
			role = string(types.CallerFromContext(ctx).Role)
		} else {
			// Keep machine IDs distinct from user IDs and omit external user
			// identifiers from logs. The native key can identify that caller.
			actorID = string(principal.Kind) + ":" + principal.ID
			if principal.Kind == policy.ExternalUser {
				scope, _ := types.TenantAPIKeyScopeFromContext(ctx)
				actorID = "external_user:" + strconv.FormatUint(scope.KeyID, 10)
			}
		}

		since := time.Now().Add(-time.Minute)
		if n, err := repo.CountSinceForDedup(ctx, tenant, actorID, documentAccessDenied, "", since); err == nil &&
			n > 0 {
			return
		}
		details, _ := json.Marshal(map[string]string{"principal_type": string(principal.Kind)})
		if err := audit.Log(ctx, &types.AuditLog{
			TenantID: tenant, ActorUserID: actorID, ActorRole: role,
			Action: documentAccessDenied, ScopeType: "knowledge_base", ScopeID: kb,
			TargetType: "knowledge", TargetID: id, Outcome: types.AuditOutcomeDenied, Details: types.JSON(details),
		}); err != nil {
			logger.Warnf(ctx, "Could not record document ACL denial")
		}
	}
}
