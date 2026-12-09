package native

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// IdentityMembers supplies tenant membership for registering verified identity mappings.
type IdentityMembers interface {
	GetMembership(context.Context, string, uint64) (*types.TenantMember, error)
}

type identityInput struct {
	UserID              string     `json:"user_id"`
	IdentityNamespace   string     `json:"identity_namespace"`
	ExternalSubjectType string     `json:"external_subject_type"`
	ExternalSubjectID   string     `json:"external_subject_id"`
	ExpiresAt           *time.Time `json:"expires_at"`
}

func (h *ManagementHTTP) authorizeIdentityManagement(c *gin.Context) (types.Caller, bool) {
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	principal, err := ResolveContext(ctx, nil)
	if err != nil || principal.Principal.Kind != policy.User || caller.UserID == "" ||
		principal.Principal.ID != caller.UserID || !caller.Role.HasPermission(types.TenantRoleAdmin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "external identity management denied"})
		return caller, false
	}
	if h.IdentityStore == nil || h.IdentityMembers == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "external identity directory unavailable"})
		return caller, false
	}
	member, err := h.IdentityMembers.GetMembership(ctx, caller.UserID, caller.TenantID)
	if err != nil {
		respondError(c, err)
		return caller, false
	}
	if member == nil || member.UserID != caller.UserID || member.TenantID != caller.TenantID ||
		member.Status != types.TenantMemberStatusActive || !member.Role.HasPermission(types.TenantRoleAdmin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "external identity management denied"})
		return caller, false
	}
	caller.Role = member.Role
	return caller, true
}

func (h *ManagementHTTP) listIdentityMappings(c *gin.Context) {
	caller, ok := h.authorizeIdentityManagement(c)
	if !ok {
		return
	}
	userID := strings.TrimSpace(c.Query("user_id"))
	page, pageErr := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, sizeErr := strconv.Atoi(c.DefaultQuery("page_size", "30"))
	if pageErr != nil || sizeErr != nil {
		respondError(c, store.ErrInvalid)
		return
	}
	rows, more, err := h.IdentityStore.ListIdentityMappings(
		c.Request.Context(),
		int64(caller.TenantID),
		userID,
		page,
		size,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"identities": rows, "has_more": more})
}

func (h *ManagementHTTP) registerIdentityMapping(c *gin.Context) {
	caller, ok := h.authorizeIdentityManagement(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var input identityInput
	if err := decoder.Decode(&input); err != nil {
		respondError(c, store.ErrInvalid)
		return
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		respondError(c, store.ErrInvalid)
		return
	}
	mapping, err := h.IdentityStore.RegisterIdentityMapping(c.Request.Context(), store.IdentityMapping{
		TenantID: int64(caller.TenantID), UserID: input.UserID, IdentityNamespace: input.IdentityNamespace,
		ExternalSubjectType: input.ExternalSubjectType, ExternalSubjectID: input.ExternalSubjectID,
		ExpiresAt: input.ExpiresAt,
	}, h.identityAudit(c, caller))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, mapping)
}

func (h *ManagementHTTP) revokeIdentityMapping(c *gin.Context) {
	caller, ok := h.authorizeIdentityManagement(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id.String() != c.Param("id") {
		respondError(c, store.ErrInvalid)
		return
	}
	if err := h.IdentityStore.RevokeIdentityMapping(c.Request.Context(), int64(
		caller.TenantID,
	), id.String(), h.identityAudit(c, caller)); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *ManagementHTTP) identityAudit(c *gin.Context, caller types.Caller) store.IdentityAuditWriter {
	path, method := c.FullPath(), c.Request.Method
	return func(tx *gorm.DB, mapping store.IdentityMapping) error {
		if h.IdentityAudit == nil {
			return store.ErrPolicyInconsistent
		}
		audit := h.IdentityAudit(tx)
		if audit == nil {
			return store.ErrPolicyInconsistent
		}
		details, err := json.Marshal(map[string]string{
			"user_id": mapping.UserID, "identity_namespace": mapping.IdentityNamespace,
			"external_subject_type": mapping.ExternalSubjectType, "status": mapping.Status,
		})
		if err != nil {
			return err
		}
		return audit.Log(tx.Statement.Context, &types.AuditLog{
			TenantID: caller.TenantID, ActorUserID: caller.UserID, ActorRole: string(caller.Role),
			Action: "document_acl.identity_changed", ScopeType: "tenant", ScopeID: strconv.FormatUint(
				caller.TenantID,
				10,
			),
			TargetType: "external_identity", TargetID: mapping.ID, RequestPath: path, RequestMethod: method,
			Outcome: types.AuditOutcomeSuccess, Details: types.JSON(details),
		})
	}
}
