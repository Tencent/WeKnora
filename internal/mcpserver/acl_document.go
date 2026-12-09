package mcpserver

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	documentaclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	documentaclstore "github.com/Tencent/WeKnora/internal/documentacl/store"
)

// checkDocumentACL intersects the endpoint's native scope with the current
// document policy using the original authenticated MCP context.
func (s *Server) checkDocumentACL(ctx context.Context, kbID, documentID string) error {
	if s == nil {
		return documentaclnative.ErrRetrievalUnavailable
	}
	checker := s.documentACL
	if checker == nil {
		if s.db == nil || s.kbService == nil || s.knowledgeService == nil {
			return documentaclnative.ErrRetrievalUnavailable
		}
		resources := documentaclnative.NewResourceAccess(s.kbService, s.knowledgeService, s.kbShareService)
		auditRepo := repository.NewAuditLogRepository(s.db)
		checker = documentaclnative.NewContentAccess(resources, documentaclservice.New(documentaclstore.New(
			s.db,
		), time.Now), nil).
			WithDenialAudit(documentaclnative.NewContentDenialAudit(service.NewAuditLogService(auditRepo), auditRepo))
	}
	allowed, err := checker.Check(ctx, kbID, documentID)
	if err != nil || !allowed {
		return documentaclnative.ErrRetrievalUnavailable
	}
	return nil
}

func (s *Server) documentListACL() documentaclnative.RetrievalAuthorization {
	if s.listACL != nil {
		return s.listACL
	}
	if s.db == nil || s.kbService == nil || s.knowledgeService == nil {
		return nil
	}
	resources := documentaclnative.NewResourceAccess(s.kbService, s.knowledgeService, s.kbShareService)
	return documentaclnative.NewRetrievalAuthorization(
		resources,
		documentaclservice.New(documentaclstore.New(s.db), time.Now),
		nil,
	)
}
