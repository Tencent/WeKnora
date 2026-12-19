package native

import (
	"context"
	"net/http"

	"github.com/Tencent/WeKnora/internal/documentacl/principal"
	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// ContentAccess intersects an already-authorized native operation with the
// document ACL. The route must enforce its own native operation capability.
type ContentAccess struct {
	native  ResourceResolver
	acl     ACLAccess
	binding principal.NamespaceBinding
	denied  ContentDenialAudit
}

// NewContentAccess uses native resource access and the authenticated caller for document checks.
func NewContentAccess(native ResourceResolver, acl ACLAccess, binding principal.NamespaceBinding) *ContentAccess {
	return &ContentAccess{native: native, acl: acl, binding: binding}
}

// WithDenialAudit attaches the audit hook for denied document reads.
func (a *ContentAccess) WithDenialAudit(audit ContentDenialAudit) *ContentAccess {
	a.denied = audit
	return a
}

// Check requires both native resource access and the document ACL.
func (a *ContentAccess) Check(ctx context.Context, kb, id string) (bool, error) {
	if a == nil || a.native == nil || a.acl == nil || kb == "" || id == "" {
		return false, ErrRetrievalUnavailable
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb); err != nil {
		return false, err
	}
	owner, allowed, err := a.native.Document(ctx, kb, id)
	if err != nil {
		return false, err
	}
	if !allowed {
		return false, nil
	}
	if owner <= 0 {
		return false, ErrRetrievalUnavailable
	}
	caller, err := ResolveContext(ctx, a.binding)
	if err != nil {
		return false, err
	}
	allowed, err = a.acl.CheckAccess(
		ctx,
		aclservice.Request{
			TenantID:        owner,
			KnowledgeBaseID: kb,
			KnowledgeID:     id,
			NativeAllowed:   true,
			Principal:       caller.Principal,
		},
	)
	if err == nil && !allowed && a.denied != nil {
		a.denied(ctx, uint64(owner), kb, id, caller.Principal)
	}
	return allowed, err
}

// ChunkReader looks up a chunk so the route can authorize its owning document.
type ChunkReader interface {
	GetChunkByIDOnly(context.Context, string) (*types.Chunk, error)
}

// ContentChecker checks one document against the current caller and knowledge base.
type ContentChecker interface {
	Check(context.Context, string, string) (bool, error)
}

// DocumentGuard applies document authorization to routes that receive a document or chunk ID.
type DocumentGuard struct {
	documents KnowledgeReader
	chunks    ChunkReader
	check     ContentChecker
}

// NewDocumentGuard binds document and chunk resolution to the configured content checker.
func NewDocumentGuard(documents KnowledgeReader, chunks ChunkReader, check ContentChecker) *DocumentGuard {
	return &DocumentGuard{documents: documents, chunks: chunks, check: check}
}

// Knowledge resolves the route's document ID and checks access before the handler runs.
func (g *DocumentGuard) Knowledge(param string) gin.HandlerFunc {
	return func(c *gin.Context) { g.checkDocument(c, c.Param(param), "", 0) }
}

// Chunk checks the document that owns the chunk named in the route.
func (g *DocumentGuard) Chunk(param string) gin.HandlerFunc {
	return g.chunk(param, "")
}

// ChunkUnderKnowledge also binds the chunk to the knowledge ID in the route.
func (g *DocumentGuard) ChunkUnderKnowledge(chunkParam, knowledgeParam string) gin.HandlerFunc {
	return g.chunk(chunkParam, knowledgeParam)
}

func (g *DocumentGuard) chunk(param, knowledgeParam string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if g == nil || g.chunks == nil || c.Param(param) == "" {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		id := c.Param(param)
		chunk, err := g.chunks.GetChunkByIDOnly(c.Request.Context(), id)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		if chunk == nil || chunk.ID != id || chunk.KnowledgeID == "" || chunk.KnowledgeBaseID == "" ||
			chunk.TenantID == 0 ||
			chunk.DeletedAt.Valid ||
			(knowledgeParam != "" && c.Param(knowledgeParam) != chunk.KnowledgeID) {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return
		}
		g.checkDocument(c, chunk.KnowledgeID, chunk.KnowledgeBaseID, chunk.TenantID)
	}
}

func (g *DocumentGuard) checkDocument(c *gin.Context, id, expectedKB string, expectedTenant uint64) {
	if g == nil || g.documents == nil || g.check == nil || id == "" {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return
	}
	doc, err := g.documents.GetKnowledgeByIDOnly(c.Request.Context(), id)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
		return
	}
	if doc == nil || doc.ID != id || doc.DeletedAt.Valid || doc.KnowledgeBaseID == "" || doc.TenantID == 0 ||
		(expectedKB != "" && (doc.KnowledgeBaseID != expectedKB || doc.TenantID != expectedTenant)) {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	allowed, err := g.check.Check(c.Request.Context(), doc.KnowledgeBaseID, id)
	if err != nil {
		respondError(c, err)
		c.Abort()
		return
	}
	if !allowed {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "document ACL access denied"})
		return
	}
	c.Next()
}

// CheckTransfer requires ordinary content access and an unrestricted policy.
func (a *ContentAccess) CheckTransfer(ctx context.Context, kb, id string) (bool, error) {
	allowed, err := a.Check(ctx, kb, id)
	if err != nil || !allowed {
		return false, err
	}
	owner, allowed, err := a.native.Document(ctx, kb, id)
	if err != nil || !allowed {
		return false, err
	}
	if owner <= 0 {
		return false, ErrRetrievalUnavailable
	}
	return a.checkInherited(ctx, owner, kb, id)
}

func (a *ContentAccess) checkInherited(ctx context.Context, owner int64, kb, id string) (bool, error) {
	if a == nil {
		return false, ErrRetrievalUnavailable
	}
	restriction, ok := a.acl.(interface {
		UnrestrictedForTransfer(context.Context, int64, string, string) (bool, error)
	})
	if !ok {
		return false, ErrRetrievalUnavailable
	}
	return restriction.UnrestrictedForTransfer(ctx, owner, kb, id)
}

// CheckKnowledgeBaseTransfer denies a whole-KB copy if any document in the
// source is restricted. Native permission and caller identity remain required.
func (a *ContentAccess) CheckKnowledgeBaseTransfer(ctx context.Context, kb string) (bool, error) {
	if a == nil || a.native == nil || a.acl == nil || kb == "" {
		return false, ErrRetrievalUnavailable
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb); err != nil {
		return false, err
	}
	owner, allowed, err := a.native.KnowledgeBase(ctx, kb)
	if err != nil || !allowed {
		return false, err
	}
	if owner <= 0 {
		return false, ErrRetrievalUnavailable
	}
	if _, err := ResolveContext(ctx, a.binding); err != nil {
		return false, err
	}
	restriction, ok := a.acl.(interface {
		KnowledgeBaseUnrestrictedForTransfer(context.Context, int64, string) (bool, error)
	})
	if !ok {
		return false, ErrRetrievalUnavailable
	}
	return restriction.KnowledgeBaseUnrestrictedForTransfer(ctx, owner, kb)
}

// CheckFolderTransfer checks native access and document policy for the folder.
func (a *ContentAccess) CheckFolderTransfer(ctx context.Context, kb, folder string) (bool, error) {
	if a == nil || a.native == nil || a.acl == nil || kb == "" || folder == "" {
		return false, ErrRetrievalUnavailable
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb); err != nil {
		return false, err
	}
	owner, allowed, err := a.native.KnowledgeBase(ctx, kb)
	if err != nil || !allowed {
		return false, err
	}
	if owner <= 0 {
		return false, ErrRetrievalUnavailable
	}
	if _, err := ResolveContext(ctx, a.binding); err != nil {
		return false, err
	}
	restriction, ok := a.acl.(interface {
		FolderUnrestrictedForTransfer(context.Context, int64, string, string) (bool, error)
	})
	if !ok {
		return false, ErrRetrievalUnavailable
	}
	return restriction.FolderUnrestrictedForTransfer(ctx, owner, kb, folder)
}
