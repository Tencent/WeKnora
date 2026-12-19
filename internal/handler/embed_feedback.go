package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/service/quality"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// SetAnswerFeedback installs the session-bound feedback service.
func (h *EmbedChannelHandler) SetAnswerFeedback(s *quality.Service) { h.quality = s }

// EmbedFeedbackQuery godoc
// @Summary 批量读取已验证嵌入会话的本人评价
// @Tags Embed
// @Param channel_id path string true "嵌入渠道"
// @Param session_id path string true "会话标识"
// @Param request body quality.FeedbackQuery true "助手消息列表"
// @Success 200 {object} handler.DataResponse
// @Router /embed/{channel_id}/sessions/{session_id}/feedback-query [post]
func (h *EmbedChannelHandler) EmbedFeedbackQuery(c *gin.Context) {
	h.EmbedFeedback(c)
}

// EmbedFeedback godoc
// @Summary 提交或撤回已验证嵌入会话的本人评价
// @Tags Embed
// @Param channel_id path string true "嵌入渠道"
// @Param session_id path string true "会话标识"
// @Param message_id path string true "助手消息标识"
// @Success 200 {object} handler.DataResponse
// @Router /embed/{channel_id}/sessions/{session_id}/messages/{message_id}/feedback [put]
// @Router /embed/{channel_id}/sessions/{session_id}/messages/{message_id}/feedback [delete]
func (h *EmbedChannelHandler) EmbedFeedback(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	ctx := c.Request.Context()
	ch, ok := middleware.EmbedChannelFromContext(ctx)
	p, auth := types.PrincipalFromContext(ctx)
	if !ok || !auth || h.quality == nil || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceEmbed ||
		p.Type != types.PrincipalEmbedUser && p.Type != types.PrincipalEmbedSession {
		qualityResponse(c, 0, nil, quality.ErrMissing)
		return
	}
	a := quality.Actor{Tenant: ch.TenantID, Channel: "embed:" + ch.ID, User: p.StorageID()}
	id := c.Param("session_id")
	if c.Request.Method == http.MethodPost {
		var q quality.FeedbackQuery
		if err := qualityBody(c, &q); err != nil {
			qualityResponse(c, 0, nil, err)
			return
		}
		out, err := h.quality.Feedback(ctx, a, id, q.Messages)
		qualityResponse(c, 200, out, err)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	var vote *quality.Vote
	if c.Request.Method == http.MethodPut {
		vote = &quality.Vote{}
		if err := qualityBody(c, vote); err != nil {
			qualityResponse(c, 0, nil, err)
			return
		}
	}
	out, err := h.quality.SetFeedback(ctx, a, w, id, c.Param("message_id"), vote)
	qualityResponse(c, 200, out, err)
}
