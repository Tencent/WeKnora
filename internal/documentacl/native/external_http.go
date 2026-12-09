package native

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type externalUpdateBody struct {
	ExpectedVersion *int64        `json:"expected_version"`
	Status          policy.Status `json:"status"`
	SourceRevision  string        `json:"source_revision"`
	ExpiresAt       *time.Time    `json:"expires_at"`
	Subjects        []apiSubject  `json:"subjects"`
}

// UpdateExternal updates an already bound document on behalf of its trusted
// source. The source, external document ID and namespace come from the store.
func (h *ManagementHTTP) UpdateExternal(c *gin.Context) {
	ctx := c.Request.Context()
	caller, err := ResolveContext(ctx, nil)
	if err != nil || caller.Principal.Kind != policy.APIKey ||
		types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceAPITenantKey || h.ExternalSource == nil {
		respondError(c, aclservice.ErrManagementDenied)
		return
	}
	sourceID, err := h.ExternalSource(caller.Principal.TenantID, caller.APIKeyID)
	if err != nil {
		respondError(c, aclservice.ErrManagementDenied)
		return
	}

	tenant, kb, document, ok := h.locate(c)
	if !ok {
		return
	}
	if tenant != caller.Principal.TenantID {
		respondError(c, aclservice.ErrManagementDenied)
		return
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb); err != nil {
		respondError(c, err)
		return
	}
	if h.IdentityStore == nil || h.IdentityAudit == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return
	}

	target, err := h.IdentityStore.ExternalTarget(ctx, tenant, kb, document)
	if err != nil {
		respondError(c, err)
		return
	}
	if target.SourceID != sourceID {
		respondError(c, aclservice.ErrManagementDenied)
		return
	}

	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10))
	decoder.DisallowUnknownFields()
	var body externalUpdateBody
	var extra any
	if err := decoder.Decode(&body); err != nil || decoder.Decode(&extra) != io.EOF ||
		body.ExpectedVersion == nil || *body.ExpectedVersion <= 0 {
		respondError(c, store.ErrInvalid)
		return
	}
	if body.Status == "" {
		body.Status = policy.Active
	}
	if (body.Status != policy.Active && body.Status != policy.Status("error")) ||
		(body.Status == policy.Active && body.Subjects == nil) {
		respondError(c, store.ErrInvalid)
		return
	}
	grants := make([]policy.Subject, 0, len(body.Subjects))
	for _, subject := range body.Subjects {
		if subject.Namespace != "" {
			respondError(c, store.ErrInvalid)
			return
		}
		grants = append(grants, policy.Subject{Type: subject.Type, ID: subject.ID, Namespace: target.IdentityNamespace})
	}
	audit := NewExternalAuditWriter(ctx, kb, "connector", c.FullPath(), c.Request.Method, h.IdentityAudit)
	version, err := h.IdentityStore.UpdateExternal(ctx, store.ExternalUpdate{
		TenantID: tenant, KnowledgeBaseID: kb, KnowledgeID: document, SourceID: target.SourceID,
		ExternalDocumentID: target.ExternalDocumentID, IdentityNamespace: target.IdentityNamespace,
		Actor: "api-key:" + strconv.FormatUint(caller.APIKeyID, 10), ExpectedVersion: *body.ExpectedVersion,
		Status: body.Status, SourceRevision: body.SourceRevision, ExpiresAt: body.ExpiresAt, Grants: grants,
	}, audit)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"mode": policy.External, "status": body.Status, "version": version})
}
