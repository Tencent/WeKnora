package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/service/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

func qualityWrite(c *gin.Context, match bool) (quality.Write, bool) {
	w := quality.Write{Token: c.GetHeader("Idempotency-Key")}
	if match {
		raw := c.GetHeader("If-Match")
		if len(raw) >= 3 && raw[0] == '"' && raw[len(raw)-1] == '"' {
			if n, err := strconv.ParseUint(raw[1:len(raw)-1], 10, 31); err == nil {
				w.Version = int(n)
				return w, true
			}
		}
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return w, false
	}
	return w, true
}

// Sampling godoc
// @Summary 查看诊断采样设置
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Success 200 {object} handler.DataResponse
// @Router /quality/sampling [get]
func (h *QualityHandler) Sampling(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	out, err := h.service.Sampling(ctx, a)
	qualityResponse(c, 200, out, err)
}

// SetSampling godoc
// @Summary 设置当前空间的诊断采样策略
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Accept json
// @Param request body quality.Sampling true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/sampling [put]
func (h *QualityHandler) SetSampling(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var p quality.Sampling
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.SetSampling(ctx, a, w, p)
	qualityResponse(c, 200, out, err)
}

// Feedback godoc
// @Summary 获取本人评价
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param message_id path string true "资源标识"
// @Success 200 {object} handler.DataResponse
// @Router /quality/sessions/{id}/messages/{message_id}/feedback [get]
func (h *QualityHandler) Feedback(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleViewer)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	mid := c.Param("message_id")
	out, err := h.service.Feedback(ctx, a, id, []string{mid})
	if err == nil {
		qualityResponse(c, 200, out[0], nil)
		return
	}
	qualityResponse(c, 200, out, err)
}

// SetFeedback godoc
// @Summary 提交本人评价和选填分享
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param message_id path string true "资源标识"
// @Accept json
// @Param request body quality.Vote true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/sessions/{id}/messages/{message_id}/feedback [put]
func (h *QualityHandler) SetFeedback(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleViewer)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	mid := c.Param("message_id")
	var p quality.Vote
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.SetFeedback(ctx, a, w, id, mid, &p)
	qualityResponse(c, 200, out, err)
}

// Withdraw godoc
// @Summary 撤回本人评价和分享
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param message_id path string true "资源标识"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/sessions/{id}/messages/{message_id}/feedback [delete]
func (h *QualityHandler) Withdraw(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleViewer)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	mid := c.Param("message_id")
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.SetFeedback(ctx, a, w, id, mid, nil)
	qualityResponse(c, 200, out, err)
}

// Preview godoc
// @Summary 预览可分享的诊断范围
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param message_id path string true "资源标识"
// @Success 200 {object} handler.DataResponse
// @Router /quality/sessions/{id}/messages/{message_id}/share-preview [get]
func (h *QualityHandler) Preview(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleViewer)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	mid := c.Param("message_id")
	out, err := h.service.PreviewShare(ctx, a, id, mid)
	qualityResponse(c, 200, out, err)
}

// FeedbackQuery godoc
// @Summary 批量获取本人评价
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.FeedbackQuery true "请求"
// @Success 200 {object} handler.DataResponse
// @Router /quality/sessions/{id}/feedback-query [post]
func (h *QualityHandler) FeedbackQuery(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleViewer)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.FeedbackQuery
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	out, err := h.service.Feedback(ctx, a, id, p.Messages)
	qualityResponse(c, 200, out, err)
}

// Cases godoc
// @Summary 按库查询分享案例
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param filter query quality.Filter false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases [get]
func (h *QualityHandler) Cases(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var p quality.Filter
	if c.ShouldBindQuery(&p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	out, err := h.service.Cases(ctx, a, p)
	qualityResponse(c, 200, out, err)
}

// Case godoc
// @Summary 查看分享案例和时间线
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id} [get]
func (h *QualityHandler) Case(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	out, err := h.service.Case(ctx, a, id, false)
	qualityResponse(c, 200, out, err)
}

// Evidence godoc
// @Summary 查看案例的授权证据投影
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id}/evidence [get]
func (h *QualityHandler) Evidence(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	out, err := h.service.Case(ctx, a, id, true)
	qualityResponse(c, 200, out, err)
}

// Triage godoc
// @Summary 分诊案例
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.Triage true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id} [patch]
func (h *QualityHandler) Triage(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Triage
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.Triage(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}

// Transition godoc
// @Summary 变更案例状态
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.Transition true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id}/transitions [post]
func (h *QualityHandler) Transition(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Transition
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.TransitionCase(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}
