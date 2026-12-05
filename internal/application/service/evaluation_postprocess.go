package service

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// Keep the evaluator's opaque scope in-process. Ordinary queued workers must
// never reconstruct it from untrusted task IDs or a synthetic administrator.
func (s *knowledgeService) completeEvaluationPostprocess(
	ctx context.Context, knowledge *types.Knowledge, task *asynq.Task,
) error {
	if knowledge == nil || !types.CanReadEvaluationCorpus(ctx, knowledge.TenantID, knowledge.KnowledgeBaseID) {
		return types.ErrPrivateKnowledgeBase
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, knowledge.KnowledgeBaseID)
	if err != nil {
		return err
	}
	if kb == nil || kb.TenantID != knowledge.TenantID || kb.Type != types.KnowledgeBaseTypeEvaluation {
		return types.ErrPrivateKnowledgeBase
	}
	stored, err := s.repo.GetKnowledgeByID(ctx, knowledge.TenantID, knowledge.ID)
	if err != nil {
		return err
	}
	if stored == nil || stored.ID != knowledge.ID || stored.TenantID != knowledge.TenantID ||
		stored.KnowledgeBaseID != knowledge.KnowledgeBaseID || stored.PendingSubtasksCount != 0 {
		return errors.New("evaluation completion cannot take over another pending task")
	}
	overrides, err := stored.ProcessOverrides()
	if err != nil || overrides == nil {
		return errors.New("evaluation completion requires explicit process overrides")
	}
	effective := ResolveProcessConfig(kb, overrides)
	if effective.SummaryEnabled || effective.GraphEnabled || effective.QuestionGenerationConfig.Enabled ||
		effective.EnableMultimodel || effective.ImageAttrsEnabled || kb.IndexingStrategy.WikiEnabled {
		return errors.New("evaluation completion refuses derived work outside its run budget")
	}
	handler := &KnowledgePostProcessService{
		knowledgeRepo: s.repo, kbService: s.kbService, chunkService: s.chunkService, chunkRepo: s.chunkRepo,
		taskEnqueuer: s.task, pendingRepo: s.taskPendingRepo, redisClient: s.redisClient, spanTracker: s.spanTracker,
	}
	if err := handler.Handle(ctx, task); err != nil {
		return err
	}
	current, err := s.repo.GetKnowledgeByID(ctx, knowledge.TenantID, knowledge.ID)
	if err != nil {
		return err
	}
	if current == nil || current.ID != knowledge.ID || current.TenantID != knowledge.TenantID ||
		current.KnowledgeBaseID != knowledge.KnowledgeBaseID || current.ParseStatus != types.ParseStatusCompleted ||
		current.EnableStatus != "enabled" || current.PendingSubtasksCount != 0 {
		return errors.New("evaluation corpus completion is unconfirmed; reindex refused")
	}
	// Reflect only the already persisted terminal state. The existing handler's
	// processing-state CAS, not this copy, decides cancellation and completion.
	*knowledge = *current
	return nil
}
