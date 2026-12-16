package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// RequireKBContentWrite is the state-aware KB content-write guard of design
// §2.2 (review P0-2). It is the replacement for OwnedXxxKBOrAdmin on routes that
// mutate KB *content* — documents, chunks, FAQ, tags, wiki pages, images and
// index rebuilds — and it must NOT be used for KB settings, KB deletion,
// sharing, activity or initialization configuration, which keep
// OwnedKBOrAdmin.
//
// The decision is two-sided:
//   - tenant-visibility KB: the legacy OwnedKBOrAdmin matrix (creator with
//     CreatorRoleFloor, or workspace Admin+; API-key and EnableRBAC=false
//     shortcuts included). It never widens to "any Contributor in the tenant".
//   - members-only KB: creator/workspace Admin+ *plus* a KB editor+ member whose
//     effective KB role (capped by the workspace role) is editor+, and only for
//     a Contributor+ workspace role. This branch ignores the EnableRBAC rollout
//     switch, exactly like the members-only read resolver: a kill-switch or a
//     dormant rollout must not reopen a restricted KB.
//
// The stacked g.KBAccessWrite guard stays on every such route: it produces the
// Editor grant consumed by service RequireKBWrite/HasKBGrant and enforces the
// API key's KB allow-list plus cross-tenant resolution. The two guards are
// complementary; this one adds the same-tenant role matrix.
//
// Response contract (kept identical to RequireOwnershipOrRole where it
// overlaps):
//
//	allowed                     -> next handler
//	unknown/missing resource    -> pass through so the handler's 404 wins
//	members-only non-member     -> 404 (D9: membership cannot be probed)
//	insufficient role/ownership -> 403 (+ audit row)
//	ACL/lookup failure          -> 503, never fail open
func RequireKBContentWrite(
	resolveKBID KBIDResolver,
	kbService KBLookup,
	members access.KBMemberLookup,
	creatorLookup CreatorLookup,
	cfg *config.Config,
) gin.HandlerFunc {
	warnOnNilConfig(cfg)
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		// 1) Machine principals: the APIKeyGate already authorized the request
		// on capability. The stacked KBAccessWrite guard enforces the key's KB
		// allow-list, so this guard keeps the OwnedKBOrAdmin short-circuit and
		// skips the ACL lookup entirely.
		if _, ok := types.TenantAPIKeyScopeFromContext(ctx); ok {
			c.Next()
			return
		}

		// 2) Resolve the KB exactly the way KBAccessWrite does (same resolvers).
		kbID, err := resolveKBID(c)
		if err != nil {
			_ = c.Error(err)
			c.Abort()
			return
		}
		kb, err := kbService.GetKnowledgeBaseByID(ctx, kbID)
		if err != nil {
			if isResourceNotFound(err) {
				// A missing row stays the handler's responsibility (same contract
				// as RequireOwnershipOrRole): masking it as 403 would hide real
				// "wrong URL" failures from clients and operators.
				c.Next()
				return
			}
			logger.Errorf(ctx,
				"[rbac] content-write KB lookup failed: kb=%s path=%s err=%v",
				kbID, c.Request.URL.Path, err)
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "Service Unavailable: cannot verify knowledge base access",
			})
			c.Abort()
			return
		}
		acl, aclErr := access.AuthoritativeKBACL(ctx, members, kb)
		if aclErr != nil {
			logger.Errorf(ctx,
				"[rbac] content-write ACL lookup failed: kb=%s path=%s err=%v",
				kbID, c.Request.URL.Path, aclErr)
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "Service Unavailable: cannot verify knowledge base access",
			})
			c.Abort()
			return
		}

		request := ownershipRequestFromContext(ctx, cfg)
		var resolveCreator func() (string, error)
		if creatorLookup != nil {
			resolveCreator = func() (string, error) { return creatorLookup(c) }
		}
		decision, evalErr := access.CheckKBContentWrite(ctx, request, acl, members, resolveCreator)
		logOwnershipDecision(ctx, request, types.TenantRoleAdmin, decision, evalErr, c.Request.URL.Path)

		switch {
		case evalErr == nil:
			// Allowed.
		case errors.Is(evalErr, ErrResourceNotFound):
			// Tenant-visibility creator lookup could not see the resource; let
			// the handler produce its own 404.
			c.Next()
			return
		case errors.Is(evalErr, access.ErrNotFound):
			// Members-only KB and the caller has no claim on it at all.
			c.JSON(http.StatusNotFound, gin.H{"error": "knowledge base not found"})
			c.Abort()
			return
		case errors.Is(evalErr, ErrOwnershipForbidden) && !decision.LookupFailed:
			if svc := AuditServiceFromContext(c); svc != nil {
				tenantID := types.CallerFromContext(ctx).TenantID
				_ = svc.LogDenied(ctx, c, tenantID, request.UserID, string(request.Role), types.TenantRoleAdmin)
			}
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Forbidden: must own the resource or have the required role",
			})
			c.Abort()
			return
		default:
			logger.Errorf(ctx,
				"[rbac] content-write decision failed: user=%s path=%s err=%v",
				request.UserID, c.Request.URL.Path, evalErr)
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "Service Unavailable: cannot verify knowledge base access",
			})
			c.Abort()
			return
		}
		c.Next()
	}
}

// EvaluateKBContentWrite is the handler adapter for the same state-aware
// decision as RequireKBContentWrite. Body-scoped batch writes (batch reparse,
// tag updates, move, folder rename, ...) cannot be gated on a URL parameter, so
// they resolve the KB in the handler and then apply the exact same policy here.
//
// Not-found, forbidden and lookup failures remain distinct; each handler maps
// them to its existing response format and status.
func EvaluateKBContentWrite(
	ctx context.Context,
	cfg *config.Config,
	kb *types.KnowledgeBase,
	members access.KBMemberLookup,
	lookup func() (string, error),
) error {
	request := ownershipRequestFromContext(ctx, cfg)
	acl, err := access.AuthoritativeKBACL(ctx, members, kb)
	if err != nil {
		kbID := ""
		if kb != nil {
			kbID = kb.ID
		}
		logger.Errorf(ctx, "[rbac] content-write ACL lookup failed: kb=%s err=%v", kbID, err)
		return err
	}
	decision, evalErr := access.CheckKBContentWrite(ctx, request, acl, members, lookup)
	logOwnershipDecision(ctx, request, types.TenantRoleAdmin, decision, evalErr, "")
	return evalErr
}
