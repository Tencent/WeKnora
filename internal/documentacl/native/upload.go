package native

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type uploadKey struct{}

type uploadAccess struct {
	audit AuditFactory
	route string
}

// RegisterUploads reuses the original upload handlers and native KB write guards.
// A separate path prevents an older server from ignoring a restricted upload.
func (h *ManagementHTTP) RegisterUploads(group *gin.RouterGroup, fileHandler, urlHandler gin.HandlerFunc) {
	group.GET("/restricted", h.restrictedReferences)
	group.GET("/upload-options", func(c *gin.Context) {
		ctx := c.Request.Context()
		if h.UploadBases == nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		kb, err := h.UploadBases.GetKnowledgeBaseByIDOnly(ctx, c.Param("id"))
		if err != nil || kb == nil || kb.ID != c.Param("id") || kb.DeletedAt.Valid {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.JSON(http.StatusOK, gin.H{"can_restrict": canRestrictUpload(ctx, kb), "tenant_id": kb.TenantID})
	})
	authorizeInitialACL := func(c *gin.Context) {
		if h.UploadAudit == nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		c.Request = c.Request.WithContext(
			context.WithValue(
				c.Request.Context(),
				uploadKey{},
				uploadAccess{audit: h.UploadAudit, route: c.FullPath()},
			),
		)
		c.Next()
	}
	group.POST("/file", authorizeInitialACL, fileHandler)
	group.POST("/url", authorizeInitialACL, urlHandler)
}

func canRestrictUpload(ctx context.Context, kb *types.KnowledgeBase) bool {
	caller := types.CallerFromContext(ctx)
	actor, err := ResolveContext(ctx, nil)
	return err == nil && actor.Principal.Kind == policy.User && kb != nil && !kb.DeletedAt.Valid &&
		caller.TenantID == kb.TenantID &&
		caller.UserID != "" &&
		actor.Principal.ID == caller.UserID &&
		(caller.Role.HasPermission(types.TenantRoleAdmin) ||
			(caller.Role.HasPermission(access.CreatorRoleFloor) && kb.CreatorID == caller.UserID))
}

// PrepareUpload runs after the native request parsing and write checks.
func PrepareUpload(ctx context.Context, kb *types.KnowledgeBase, fields []string) (context.Context, error) {
	access, restricted := ctx.Value(uploadKey{}).(uploadAccess)
	if !restricted && len(fields) == 0 {
		return ctx, nil
	}
	if !restricted || access.audit == nil || len(fields) != 1 || len(fields[0]) > 64<<10 {
		return nil, store.ErrInvalid
	}
	if !canRestrictUpload(ctx, kb) {
		return nil, ErrRetrievalUnavailable
	}
	var body struct {
		Mode     policy.Mode  `json:"mode"`
		Subjects []apiSubject `json:"subjects"`
	}
	dec := json.NewDecoder(strings.NewReader(fields[0]))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Mode != policy.Restricted ||
		body.Subjects == nil {
		return nil, store.ErrInvalid
	}
	grants := make([]policy.Subject, 0, len(body.Subjects))
	for _, subject := range body.Subjects {
		grants = append(grants, policy.Subject{Type: subject.Type, ID: subject.ID, Namespace: subject.Namespace})
	}
	writer := NewAuditWriter(ctx, kb.ID, string(types.CallerFromContext(ctx).Role), access.route, "POST", access.audit)
	return PrepareInitialLocalACL(ctx, kb.TenantID, kb.ID, grants, writer)
}

// HasInitialACL reports whether the request carries an initial document ACL plan.
func HasInitialACL(ctx context.Context) bool {
	_, ok := ctx.Value(initialACLKey{}).(initialACL)
	return ok
}

// CanReuseUpload checks the existing document before a duplicate response
// or timestamp update. Internal ingestion keeps its native deduplication.
func CanReuseUpload(ctx context.Context, kb, id string) bool {
	if HasInitialACL(ctx) {
		return false
	}
	if ctx.Value(batchCheckerKey{}) == nil {
		return true
	}
	ok, err := CheckBatchIDs(ctx, kb, []string{id})
	return err == nil && ok
}

func (h *ManagementHTTP) restrictedReferences(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 1000000 {
		respondError(c, store.ErrInvalid)
		return
	}
	if h.UploadBases == nil || h.Summaries == nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	ctx := c.Request.Context()
	kb, err := h.UploadBases.GetKnowledgeBaseByIDOnly(ctx, c.Param("id"))
	if err != nil || kb == nil || kb.ID != c.Param("id") || !canRestrictUpload(ctx, kb) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	caller := types.CallerFromContext(ctx)
	items, more, err := h.Summaries.RestrictedReferences(ctx, int64(kb.TenantID), kb.ID, caller.UserID,
		caller.Role.HasPermission(types.TenantRoleAdmin), page)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "has_more": more})
}
