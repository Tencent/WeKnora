package native

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/gin-gonic/gin"
)

// HTTPManager reads and updates a document policy for an authorized manager.
type HTTPManager interface {
	Read(ctx context.Context, tenant int64, kb, document string) (store.State, error)
	Update(ctx context.Context, update aclservice.ManageUpdate) (int64, error)
}

// HTTPEffective checks the current caller's effective access to a document.
type HTTPEffective interface {
	Check(context.Context, string, string) (bool, error)
}

// ManagementHTTP serves document policy, grant candidate and external identity management routes.
type ManagementHTTP struct {
	ExternalSource      func(int64, uint64) (string, error)
	IdentityStore       *store.Store
	IdentityMembers     IdentityMembers
	IdentityAudit       AuditFactory
	UploadBases         KnowledgeBaseReader
	UploadAudit         AuditFactory
	Summaries           SummaryReader
	SubjectMembers      SubjectMembers
	SubjectUsers        SubjectUsers
	SubjectAPIKeys      SubjectAPIKeys
	SubjectMCPEndpoints SubjectMCPEndpoints
	documents           KnowledgeReader
	manager             HTTPManager
	effective           HTTPEffective
}

// NewManagementHTTP wires policy management and effective access checks into the HTTP adapter.
func NewManagementHTTP(documents KnowledgeReader, manager HTTPManager, effective HTTPEffective) *ManagementHTTP {
	return &ManagementHTTP{documents: documents, manager: manager, effective: effective}
}

// Register mounts management on the authenticated web route group.
func (h *ManagementHTTP) Register(group *gin.RouterGroup) {
	group.GET("/documents/:id", h.get)
	group.PUT("/documents/:id", h.update)
	group.GET("/documents/:id/effective", h.getEffective)
	group.GET("/subjects", h.listSubjects)
	group.GET("/external-identities", h.listIdentityMappings)
	group.POST("/external-identities", h.registerIdentityMapping)
	group.DELETE("/external-identities/:id", h.revokeIdentityMapping)
}

type apiSubject struct {
	Type      policy.SubjectType `json:"type"`
	ID        string             `json:"id"`
	Namespace string             `json:"identity_namespace,omitempty"`
}
type updateBody struct {
	Mode            policy.Mode  `json:"mode"`
	ExpectedVersion *int64       `json:"expected_version"`
	Subjects        []apiSubject `json:"subjects"`
}

func (h *ManagementHTTP) locate(c *gin.Context) (int64, string, string, bool) {
	return h.locateDocument(c, c.Param("id"))
}

func (h *ManagementHTTP) locateDocument(c *gin.Context, id string) (int64, string, string, bool) {
	if h == nil || h.documents == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return 0, "", "", false
	}
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid document"})
		return 0, "", "", false
	}
	doc, err := h.documents.GetKnowledgeByIDOnly(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return 0, "", "", false
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return 0, "", "", false
	}
	if doc == nil || doc.ID != id || doc.DeletedAt.Valid || doc.TenantID == 0 || doc.TenantID > math.MaxInt32 ||
		doc.KnowledgeBaseID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return 0, "", "", false
	}
	return int64(doc.TenantID), doc.KnowledgeBaseID, id, true
}

func (h *ManagementHTTP) get(c *gin.Context) {
	tenant, kb, id, ok := h.locate(c)
	if !ok {
		return
	}
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return
	}
	state, err := h.manager.Read(c.Request.Context(), tenant, kb, id)
	if err != nil {
		respondError(c, err)
		return
	}
	if state.Policy == nil {
		if state.Protected {
			respondError(c, store.ErrPolicyMissing)
			return
		}
		c.JSON(
			http.StatusOK,
			gin.H{"mode": policy.Inherit, "status": policy.Active, "version": 0, "subjects": []apiSubject{}},
		)
		return
	}
	p := state.Policy
	if (p.Mode == policy.Inherit && state.Protected) ||
		((p.Mode == policy.Restricted || p.Mode == policy.External) && !state.Protected) ||
		(p.Mode != policy.Inherit && p.Mode != policy.Restricted && p.Mode != policy.External) {
		respondError(c, store.ErrPolicyInconsistent)
		return
	}
	subjects := make([]apiSubject, 0, len(p.Grants))
	for _, grant := range p.Grants {
		subjects = append(subjects, apiSubject{Type: grant.Type, ID: grant.ID, Namespace: grant.Namespace})
	}
	c.JSON(
		http.StatusOK,
		gin.H{
			"mode":            p.Mode,
			"status":          p.Status,
			"version":         state.Version,
			"subjects":        subjects,
			"source_id":       p.SourceID,
			"source_revision": p.SourceRevision,
			"expires_at":      p.ExpiresAt,
		},
	)
}

func (h *ManagementHTTP) update(c *gin.Context) {
	tenant, kb, id, ok := h.locate(c)
	if !ok {
		return
	}
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var body updateBody
	if err := decoder.Decode(&body); err != nil || body.ExpectedVersion == nil || *body.ExpectedVersion < 0 ||
		(body.Mode != policy.Inherit && body.Mode != policy.Restricted) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid document ACL update"})
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid document ACL update"})
		return
	}
	grants := make([]policy.Subject, 0, len(body.Subjects))
	for _, subject := range body.Subjects {
		grants = append(grants, policy.Subject{Type: subject.Type, ID: subject.ID, Namespace: subject.Namespace})
	}
	version, err := h.manager.Update(
		c.Request.Context(),
		aclservice.ManageUpdate{
			TenantID:        tenant,
			KnowledgeBaseID: kb,
			KnowledgeID:     id,
			ExpectedVersion: *body.ExpectedVersion,
			Mode:            body.Mode,
			Grants:          grants,
		},
	)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"mode": body.Mode, "version": version})
}

func (h *ManagementHTTP) getEffective(c *gin.Context) {
	_, kb, id, ok := h.locate(c)
	if !ok {
		return
	}
	if h.effective == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return
	}
	allowed, err := h.effective.Check(c.Request.Context(), kb, id)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"allowed": allowed})
}

func respondError(c *gin.Context, err error) {
	var nativeErr *apperrors.AppError
	if errors.As(err, &nativeErr) &&
		(nativeErr.HTTPCode == http.StatusForbidden || nativeErr.HTTPCode == http.StatusNotFound) {
		c.JSON(nativeErr.HTTPCode, gin.H{"error": "document ACL access denied"})
		return
	}
	switch {
	case errors.Is(err, store.ErrKnowledgeBaseCopyInProgress):
		c.JSON(http.StatusConflict, gin.H{"error": "knowledge base copy in progress"})
	case errors.Is(err, store.ErrMoveInProgress):
		c.JSON(http.StatusConflict, gin.H{"error": "document move in progress"})
	case errors.Is(err, store.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "document ACL version conflict"})
	case errors.Is(err, store.ErrInvalid),
		errors.Is(err, aclservice.ErrInvalidRequest),
		errors.Is(err, store.ErrTransitionUnsupported):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid document ACL request"})
	case errors.Is(err, aclservice.ErrManagementDenied), errors.Is(err, store.ErrExternalManaged):
		c.JSON(http.StatusForbidden, gin.H{"error": "document ACL access denied"})
	case errors.Is(err, store.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
	}
}
