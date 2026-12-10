package service

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *knowledgeService) saveManualRevision(ctx context.Context, k *types.Knowledge, expected int) error {
	if err := s.repo.SaveManualKnowledgeRevision(ctx, k, expected); err != nil {
		if errors.Is(err, repository.ErrManualKnowledgeConflict) {
			return apperrors.NewConflictError("Document changed; reload before saving")
		}
		return err
	}
	return nil
}

func (s *knowledgeService) readableManualSource(ctx context.Context, id string) (*types.Knowledge, error) {
	k, err := s.repo.GetKnowledgeByIDOnly(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeNotFound) {
			return nil, apperrors.NewNotFoundError("document not found")
		}
		return nil, err
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, k.KnowledgeBaseID)
	if err != nil {
		return nil, err
	}
	if kb == nil || kb.TenantID != k.TenantID {
		return nil, apperrors.NewNotFoundError("document not found")
	}
	if err := access.AuthorizeKBAccess(ctx, s.kbShareService, []*types.KnowledgeBase{kb}); err != nil {
		return nil, err
	}
	if !k.IsManual() {
		return nil, apperrors.NewBadRequestError("source revisions are available for manual Markdown documents")
	}
	return k, nil
}

// ListManualKnowledgeRevisions reapplies current parent permissions on every request.
func (s *knowledgeService) ListManualKnowledgeRevisions(
	ctx context.Context, id string, before, limit int,
) (*types.ManualKnowledgeRevisionPage, error) {
	k, err := s.readableManualSource(ctx, id)
	if err != nil {
		return nil, err
	}
	if before < 0 || limit < 1 || limit > 100 {
		return nil, apperrors.NewBadRequestError("invalid revision pagination")
	}
	rows, err := s.repo.ListManualKnowledgeRevisions(ctx, k.TenantID, id, before, limit+1)
	if err != nil {
		return nil, err
	}
	page := &types.ManualKnowledgeRevisionPage{Items: rows}
	if len(rows) > limit {
		page.Items = rows[:limit]
		page.NextCursor = page.Items[limit-1].Version
	}
	return page, nil
}

// GetManualKnowledgeRevision reads an immutable source snapshot after authorization.
func (s *knowledgeService) GetManualKnowledgeRevision(
	ctx context.Context, id string, version int,
) (*types.ManualKnowledgeRevision, error) {
	k, err := s.readableManualSource(ctx, id)
	if err != nil {
		return nil, err
	}
	if version < 1 {
		return nil, apperrors.NewBadRequestError("invalid source version")
	}
	row, err := s.repo.GetManualKnowledgeRevision(ctx, k.TenantID, id, version)
	if errors.Is(err, repository.ErrKnowledgeNotFound) {
		return nil, apperrors.NewNotFoundError("revision not found")
	}
	return row, err
}
