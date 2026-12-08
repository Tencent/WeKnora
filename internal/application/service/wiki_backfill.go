package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// BackfillWikiIndex feeds completed documents into the regular Wiki worker.
// Unlike reparse, the worker reads the current indexed text and does not
// change the document's parse status, chunks, or uploaded original.
func (s *knowledgeService) BackfillWikiIndex(ctx context.Context, kb *types.KnowledgeBase) (int, error) {
	if kb == nil || !kb.IsWikiAutoGenerateEnabled() {
		return 0, errors.NewBadRequestError("Enable Wiki automatic generation first")
	}
	modelID := kb.SummaryModelID
	if kb.WikiConfig != nil && kb.WikiConfig.SynthesisModelID != "" {
		modelID = kb.WikiConfig.SynthesisModelID
	}
	if modelID == "" {
		return 0, errors.NewBadRequestError("Configure a Wiki synthesis model first")
	}
	if _, err := s.modelService.GetChatModel(ctx, modelID); err != nil {
		return 0, errors.NewBadRequestError("The Wiki synthesis model is unavailable")
	}
	backfill, ok := s.taskPendingRepo.(interfaces.TaskPendingOpsWikiBackfiller)
	if !ok || s.task == nil {
		return 0, errors.NewInternalServerError("Wiki indexing service is unavailable")
	}
	documents, err := s.repo.ListKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kb.ID)
	if err != nil {
		return 0, err
	}
	ops := make([]*types.TaskPendingOp, 0, len(documents))
	for _, doc := range documents {
		if doc == nil || doc.ID == "" || doc.ParseStatus != types.ParseStatusCompleted || access.RejectMovingKnowledge(doc) != nil {
			continue
		}
		op, err := newWikiIngestPendingOp(ctx, kb.TenantID, kb.ID, doc.ID)
		if err != nil {
			return 0, err
		}
		ops = append(ops, op)
	}
	if len(ops) == 0 {
		return 0, nil
	}
	if _, err := backfill.EnqueueWikiBackfill(ctx, kb.TenantID, kb.ID, ops); err != nil {
		return 0, err
	}
	// Retrying a trigger failure re-arms committed work, even when all
	// documents are already present in the durable queue.
	if err := enqueueWikiIngestTrigger(ctx, s.task, kb.TenantID, kb.ID); err != nil {
		return 0, err
	}
	return len(ops), nil
}
