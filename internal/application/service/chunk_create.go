package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// CreateDocumentChunk appends user-authored text without changing the source file.
// Reparse replaces it just like existing manual chunk edits. Index failures keep
// the saved row visible with index_status=failed for the existing edit/retry path.
func (s *chunkService) CreateDocumentChunk(
	ctx context.Context, knowledgeID, content string, requestedEnabled *bool,
) (*types.Chunk, error) {
	content = strings.TrimSpace(content)
	if content == "" || len(content) > maxEditableChunkLength {
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("content must contain 1-%d bytes", maxEditableChunkLength))
	}
	if err := validateEditedChunkImages("", content); err != nil {
		return nil, apperrors.NewBadRequestError("manual chunks support text only; image references cannot be added")
	}
	knowledge, kb, err := loadKnowledgeWrite(ctx, s.knowledgeRepo, s.kbRepository, knowledgeID)
	if err != nil {
		return nil, err
	}
	if kb.Type == types.KnowledgeBaseTypeFAQ || knowledge.ParseStatus != types.ParseStatusCompleted {
		return nil, apperrors.NewConflictError("manual chunks require a completed document knowledge base entry")
	}
	enabled := knowledge.EnableStatus != "disabled"
	if requestedEnabled != nil {
		enabled = *requestedEnabled
	}
	if enabled && knowledge.EnableStatus == "disabled" {
		return nil, apperrors.NewConflictError("an enabled chunk cannot be added to a disabled document")
	}
	appender, ok := s.chunkRepository.(interfaces.DocumentChunkAppender)
	if !ok {
		return nil, apperrors.NewInternalServerError("manual chunk creation is unavailable")
	}
	actor, _ := types.UserIDFromContext(ctx)
	now := time.Now()
	// Persist a retryable state before making external index requests. If the
	// request is cancelled after commit, the saved row must not stay processing.
	initialIndexStatus := "ready"
	if enabled {
		initialIndexStatus = "failed"
	}
	chunk := &types.Chunk{
		ID: uuid.NewString(), TenantID: knowledge.TenantID, KnowledgeBaseID: knowledge.KnowledgeBaseID,
		KnowledgeID: knowledge.ID, Content: content, ChunkType: types.ChunkTypeText,
		Status: int(types.ChunkStatusIndexed), IsEnabled: enabled, LastEditorID: actor,
		IndexStatus: initialIndexStatus, CreatedAt: now, UpdatedAt: now,
	}
	if err := chunk.SetDocumentMetadata(&types.DocumentChunkMetadata{CreatedManually: true}); err != nil {
		return nil, err
	}
	if err := appender.AppendDocumentChunk(ctx, chunk); err != nil {
		if errors.Is(err, repository.ErrChunkAppendConflict) {
			return nil, apperrors.NewConflictError(err.Error())
		}
		return nil, err
	}
	chunk.IndexStatus = "ready"
	if enabled {
		if err := s.syncEditedChunkIndex(ctx, chunk); err != nil {
			chunk.IndexStatus = "failed"
			logger.Warnf(ctx, "manual chunk %s saved but indexing failed: %v", chunk.ID, err)
		}
	}
	if err := s.chunkRepository.UpdateChunkFieldsByIDs(ctx, chunk.TenantID, []string{chunk.ID},
		map[string]interface{}{"index_status": chunk.IndexStatus}); err != nil {
		return nil, err
	}
	if err := enqueueSummaryRefresh(
		ctx, s.knowledgeRepo, s.task, s.kbRepository, s.spanTracker, knowledge,
	); err != nil {
		logger.Warnf(ctx, "manual chunk saved but summary refresh could not be scheduled: %v", err)
	}
	return chunk, nil
}
