package session

import (
	"context"
	stderrors "errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

type regenerationService interface {
	RegenerationSource(context.Context, string, string) (*types.Message, *types.Message, error)
	ValidateRegenerationScope(context.Context, *types.QARequest) error
}

// RegenerateAgentQA forks just before the original question and starts a new
// Agent turn. Only the answer ID is accepted from the client.
func (h *Handler) RegenerateAgentQA(c *gin.Context) {
	receivedAt := time.Now()
	sourceID := strings.TrimSpace(c.Param("session_id"))
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var input struct {
		MessageID string `json:"message_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.MessageID) == "" || sourceID == "" {
		_ = c.Error(errors.NewBadRequestError("请选择要重新生成的回答"))
		return
	}
	replay, ok := h.sessionService.(regenerationService)
	if !ok || h.forkService == nil {
		_ = c.Error(errors.NewServiceUnavailableError("暂时无法重新生成"))
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	question, answer, err := replay.RegenerationSource(ctx, sourceID, strings.TrimSpace(input.MessageID))
	if err != nil {
		_ = c.Error(err)
		return
	}
	request, err := regenerationRequest(question, answer)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if answer.AgentTenantID != c.GetUint64(types.TenantIDContextKey.String()) {
		request.AgentSourceTenantID = answer.AgentTenantID
	}
	ctx = context.WithValue(ctx, types.LanguageContextKey, answer.ExecutionContext.Locale)
	requestID := secutils.SanitizeForLog(c.GetString(types.RequestIDContextKey.String()))
	req, _, err := h.prepareQARequest(c, ctx, sourceID, requestID, receivedAt, "RegenerateAgentQA", request)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if req.customAgent == nil || !req.customAgent.IsAgentMode() ||
		req.assistantMessage.AgentTenantID != answer.AgentTenantID ||
		req.assistantMessage.ModelID != answer.ModelID {
		_ = c.Error(errors.NewConflictError("原智能体或模型已不可用"))
		return
	}
	snapshot := answer.ExecutionContext
	if !slices.Equal(req.knowledgeBaseIDs, snapshot.KnowledgeBaseIDs) || !slices.Equal(req.knowledgeIDs, snapshot.KnowledgeIDs) {
		_ = c.Error(errors.NewConflictError("无法确认原资料范围"))
		return
	}
	req.tagScopes = cloneTagScopes(snapshot.TagScopes)
	req.assistantMessage.ExecutionContext.TagScopes = cloneTagScopes(snapshot.TagScopes)
	if err := replay.ValidateRegenerationScope(ctx, req.buildQARequest()); err != nil {
		_ = c.Error(err)
		return
	}
	req.regeneration, err = h.regenerationAttachments(ctx, req, question.Images)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if err := h.rejectIfOtherAgentRunLive(ctx, req); err != nil {
		_ = c.Error(err)
		return
	}
	result, err := h.forkService.Fork(ctx, req.session.TenantID, req.session.UserID, sourceID, question.ID, "")
	if err != nil {
		switch {
		case stderrors.Is(err, service.ErrForkSourceBusy):
			_ = c.Error(errors.NewConflictError("原对话正在运行，请稍后重试"))
		case stderrors.Is(err, service.ErrForkSessionNotFound), stderrors.Is(err, service.ErrForkMessageNotFound):
			_ = c.Error(errors.NewNotFoundError("原提问已不可用"))
		default:
			logger.ErrorWithFields(ctx, err, nil)
			_ = c.Error(errors.NewInternalServerError("无法创建重新生成的对话"))
		}
		return
	}
	// Match normal Agent execution's detached lifetime after the branch is
	// created. Reconnecting uses its ordinary session / assistant IDs.
	req.ctx = context.WithoutCancel(ctx)
	req.session, err = h.sessionService.GetOwnedSession(req.ctx, result.SessionID)
	if err != nil {
		_ = c.Error(errors.NewServiceUnavailableError("新对话已创建，请从历史会话打开"))
		return
	}
	req.sessionID = result.SessionID
	req.assistantMessage.SessionID = result.SessionID
	if err := replay.ValidateRegenerationScope(req.ctx, req.buildQARequest()); err != nil {
		_ = c.Error(err)
		return
	}
	h.executeQA(req, qaModeAgent, false)
}

func regenerationRequest(question, answer *types.Message) (CreateKnowledgeQARequest, error) {
	snapshot := answer.ExecutionContext
	// A legacy empty selector can mean dynamic Agent defaults. There is no
	// record of which libraries those defaults included on the original run.
	if len(snapshot.KnowledgeBaseIDs) == 0 && len(snapshot.KnowledgeIDs) == 0 && len(snapshot.TagScopes) == 0 {
		return CreateKnowledgeQARequest{}, errors.NewConflictError("该回答未保存明确的原资料范围")
	}
	if snapshot.LocalBrowserEnabled {
		return CreateKnowledgeQARequest{}, errors.NewConflictError("原回答使用了本地浏览器，无法恢复其连接")
	}
	confirmed := CreateKnowledgeQARequest{
		Query: question.Content, AgentEnabled: true, AgentID: answer.AgentID, SummaryModelID: answer.ModelID,
		KnowledgeBaseIDs: snapshot.KnowledgeBaseIDs, KnowledgeIDs: snapshot.KnowledgeIDs,
		TagIDs: snapshot.TagIDs, MCPServiceIDs: snapshot.MCPServiceIDs, SkillNames: snapshot.SkillNames,
		WebSearchEnabled: snapshot.WebSearchEnabled, Channel: question.Channel, DisableTitle: true,
		AssistantAccess: types.AssistantAccessReadOnly,
	}
	for _, mention := range question.MentionedItems {
		confirmed.MentionedItems = append(confirmed.MentionedItems, MentionedItemRequest(mention))
	}
	for _, attachment := range question.Attachments {
		if strings.TrimSpace(attachment.ID) == "" {
			return CreateKnowledgeQARequest{}, errors.NewConflictError("原回答包含无法恢复的旧版附件")
		}
		confirmed.AttachmentIDs = append(confirmed.AttachmentIDs, attachment.ID)
	}
	return confirmed, nil
}

func (h *Handler) regenerationAttachments(ctx context.Context, req *qaRequestContext, images types.MessageImages) (*types.TemporaryDocumentPromptResult, error) {
	result := &types.TemporaryDocumentPromptResult{}
	if len(req.attachmentIDs) > 0 {
		var err error
		result, err = h.temporaryDocuments.DescribeForAgent(ctx, req.session.TenantID, req.sessionID, req.attachmentIDs)
		if err != nil {
			logger.ErrorWithFields(ctx, err, nil)
			return nil, errors.NewServiceUnavailableError("暂时无法读取原附件")
		}
		if result == nil || len(result.Attachments) != len(req.attachmentIDs) {
			return nil, errors.NewConflictError("原附件已失效或无权访问")
		}
		for _, attachment := range result.Attachments {
			if attachment.Status != types.TemporaryDocumentStatusReady {
				return nil, errors.NewConflictError("原附件尚不可用")
			}
		}
	}
	for _, image := range images {
		if !req.customAgent.Config.ImageUploadEnabled || !slices.Contains(result.ImageURLs, image.URL) {
			return nil, errors.NewConflictError("原回答包含无法恢复的图片")
		}
	}
	return result, nil
}
