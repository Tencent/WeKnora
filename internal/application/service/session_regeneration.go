package service

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/application/access"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// RegenerationSource resolves a completed answer and its original question
// within an ordinary conversation the current principal owns.
func (s *sessionService) RegenerationSource(ctx context.Context, sessionID, answerID string) (*types.Message, *types.Message, error) {
	owner := types.SessionOwnerIDFromContext(ctx)
	session, err := s.GetOwnedSession(ctx, sessionID)
	if err != nil || owner == "" || session == nil || session.UserID != owner {
		return nil, nil, apperrors.NewNotFoundError("会话不存在")
	}
	if session.Kind != "" {
		return nil, nil, apperrors.NewBadRequestError("此类会话不支持重新生成")
	}
	answer, err := s.messageRepo.GetMessage(ctx, sessionID, answerID)
	if err != nil || answer == nil || answer.Role != "assistant" {
		return nil, nil, apperrors.NewNotFoundError("原回答不存在")
	}
	if !answer.IsCompleted {
		return nil, nil, apperrors.NewConflictError("原任务尚未结束")
	}
	if answer.RequestID == "" || answer.AgentID == "" || answer.ExecutionContext.AgentConfigHash == "" {
		return nil, nil, apperrors.NewConflictError("该回答缺少可重跑的原请求记录")
	}
	rows, err := s.messageRepo.GetMessagesByRequestIDs(ctx, sessionID, []string{answer.RequestID})
	if err != nil {
		return nil, nil, apperrors.NewInternalServerError("无法读取原提问")
	}
	question := regenerationQuestion(answer, rows)
	if question == nil {
		return nil, nil, apperrors.NewConflictError("无法确认该回答对应的原提问")
	}
	return question, answer, nil
}

func regenerationQuestion(answer *types.Message, rows []*types.MessageWithSession) *types.Message {
	var question *types.Message
	for _, row := range rows {
		if row == nil || row.Role != "user" || row.SessionID != answer.SessionID ||
			row.RequestID != answer.RequestID || row.CreatedAt.After(answer.CreatedAt) {
			continue
		}
		if question != nil {
			return nil
		}
		question = &row.Message
	}
	return question
}

// ValidateRegenerationScope fails closed if the normal Agent resolver would
// narrow the recorded selection, or if any target is no longer readable.
func (s *sessionService) ValidateRegenerationScope(ctx context.Context, req *types.QARequest) error {
	if req.SharedAgentReadOnly {
		ctx = access.WithSharedAgent(ctx, req.CustomAgent)
	}
	originalTags := req.TagScopes
	resolved, docs, err := s.resolveKnowledgeBases(ctx, req)
	if err != nil {
		return err
	}
	sameTags := slices.EqualFunc(originalTags, req.TagScopes, func(a, b types.TagScope) bool {
		return a.KnowledgeBaseID == b.KnowledgeBaseID && slices.Equal(a.TagIDs, b.TagIDs)
	})
	if !slices.Equal(resolved, req.KnowledgeBaseIDs) || !slices.Equal(docs, req.KnowledgeIDs) || !sameTags {
		return apperrors.NewForbiddenError("原资料范围已超出当前智能体的访问权限")
	}
	kbIDs := slices.Clone(resolved)
	for _, scope := range originalTags {
		kbIDs = append(kbIDs, scope.KnowledgeBaseID)
	}
	kbIDs = uniqueNonEmptyStrings(kbIDs)
	if len(kbIDs) > 0 {
		bases, err := s.knowledgeBaseService.GetKnowledgeBasesByIDsOnly(ctx, kbIDs)
		if err != nil {
			return apperrors.NewServiceUnavailableError("暂时无法确认原知识库权限")
		}
		if len(bases) != len(kbIDs) || access.AuthorizeKBAccess(ctx, s.kbShareService, bases) != nil {
			return apperrors.NewForbiddenError("原知识库已失效或无权访问")
		}
	}
	if len(docs) > 0 {
		documents, err := s.knowledgeService.GetKnowledgeBatchWithSharedAccess(ctx, req.Session.TenantID, docs)
		if err != nil {
			return apperrors.NewServiceUnavailableError("暂时无法确认原资料权限")
		}
		if len(documents) != len(docs) {
			return apperrors.NewForbiddenError("原资料已失效或无权访问")
		}
	}
	return nil
}
