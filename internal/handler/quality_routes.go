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

// Tests godoc
// @Summary 查询题目列表
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param filter query quality.Filter false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/tests [get]
func (h *QualityHandler) Tests(c *gin.Context) {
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
	out, err := h.service.Tests(ctx, a, p)
	qualityResponse(c, 200, out, err)
}

// SaveTest godoc
// @Summary 创建题目
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Accept json
// @Param request body quality.TestInput true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Success 200 {object} handler.DataResponse
// @Router /quality/tests [post]
func (h *QualityHandler) SaveTest(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var p quality.TestInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, false)
	if !ok {
		return
	}
	out, err := h.service.SaveTest(ctx, a, w, "", p)
	qualityResponse(c, 200, out, err)
}

// Test godoc
// @Summary 查询题目版本
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param filter query quality.Revision false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/tests/{id} [get]
func (h *QualityHandler) Test(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Revision
	if c.ShouldBindQuery(&p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	out, err := h.service.Test(ctx, a, id, p.Rev)
	qualityResponse(c, 200, out, err)
}

// TestVersion godoc
// @Summary 追加题目版本
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.TestInput true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/tests/{id}/versions [post]
func (h *QualityHandler) TestVersion(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.TestInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.SaveTest(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}

// Suites godoc
// @Summary 查询题集列表
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param filter query quality.Filter false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/suites [get]
func (h *QualityHandler) Suites(c *gin.Context) {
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
	out, err := h.service.Suites(ctx, a, p)
	qualityResponse(c, 200, out, err)
}

// SaveSuite godoc
// @Summary 创建题集
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Accept json
// @Param request body quality.SuiteInput true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Success 200 {object} handler.DataResponse
// @Router /quality/suites [post]
func (h *QualityHandler) SaveSuite(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var p quality.SuiteInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, false)
	if !ok {
		return
	}
	out, err := h.service.SaveSuite(ctx, a, w, "", p)
	qualityResponse(c, 200, out, err)
}

// Suite godoc
// @Summary 查询题集版本
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param filter query quality.Revision false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/suites/{id} [get]
func (h *QualityHandler) Suite(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Revision
	if c.ShouldBindQuery(&p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	out, err := h.service.Suite(ctx, a, id, p.Rev)
	qualityResponse(c, 200, out, err)
}

// SuiteVersion godoc
// @Summary 追加题集版本
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.SuiteInput true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/suites/{id}/versions [post]
func (h *QualityHandler) SuiteVersion(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.SuiteInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.SaveSuite(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}

// Runs godoc
// @Summary 查询运行列表
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param filter query quality.Filter false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/runs [get]
func (h *QualityHandler) Runs(c *gin.Context) {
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
	out, err := h.service.Runs(ctx, a, p)
	qualityResponse(c, 200, out, err)
}

// StartRun godoc
// @Summary 冻结版本并提交评测
// @Param preview query bool false "只检查生效配置与执行数量，不创建任务"
// @Success 200 {object} handler.DataResponse "预检结果"
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Accept json
// @Param request body quality.RunInput true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Success 202 {object} handler.DataResponse
// @Router /quality/runs [post]
func (h *QualityHandler) StartRun(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var p quality.RunInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, false)
	if !ok {
		return
	}
	if c.Query("preview") == "true" {
		out, err := h.service.PreviewRun(ctx, a, p)
		qualityResponse(c, 200, out, err)
		return
	}
	out, err := h.service.StartRun(ctx, a, w, p)
	qualityResponse(c, 202, out, err)
}

// Run godoc
// @Summary 读取运行报告和进度
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Success 200 {object} handler.DataResponse
// @Router /quality/runs/{id} [get]
func (h *QualityHandler) Run(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	out, err := h.service.Run(ctx, a, id)
	qualityResponse(c, 200, out, err)
}

// Items godoc
// @Summary 查询逐题结果
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param filter query quality.Filter false "筛选参数"
// @Success 200 {object} handler.DataResponse
// @Router /quality/runs/{id}/items [get]
func (h *QualityHandler) Items(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Filter
	if c.ShouldBindQuery(&p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	out, err := h.service.Items(ctx, a, id, p)
	qualityResponse(c, 200, out, err)
}

// Cancel godoc
// @Summary 停止评测
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/runs/{id}/cancel [post]
func (h *QualityHandler) Cancel(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.Cancel(ctx, a, w, id)
	qualityResponse(c, 200, out, err)
}

// Retry godoc
// @Summary 按原快照新建重试运行
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 202 {object} handler.DataResponse
// @Router /quality/runs/{id}/retry [post]
func (h *QualityHandler) Retry(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.Retry(ctx, a, w, id)
	qualityResponse(c, 202, out, err)
}

// Review godoc
// @Summary 复核评测结果
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Param item_id path string true "资源标识"
// @Accept json
// @Param request body quality.ReviewInput true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/runs/{id}/items/{item_id}/reviews [post]
func (h *QualityHandler) Review(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	item := c.Param("item_id")
	var p quality.ReviewInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.Review(ctx, a, w, id, item, p)
	qualityResponse(c, 200, out, err)
}

// Repairs godoc
// @Summary 查看关联修复和目标版本
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id}/repairs [get]
func (h *QualityHandler) Repairs(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	out, err := h.service.Repairs(ctx, a, id)
	qualityResponse(c, 200, out, err)
}

// Propose godoc
// @Summary 提交修复建议
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.Proposal true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id}/repairs [post]
func (h *QualityHandler) Propose(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Proposal
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.Propose(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}

// TransitionRepair godoc
// @Summary 审批或核验修复版本
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.Approval true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/repairs/{id}/transitions [post]
func (h *QualityHandler) TransitionRepair(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.Approval
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.TransitionRepair(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}

// Draft godoc
// @Summary 生成基于已选证据的内容差异
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.DraftInput true "请求"
// @Success 200 {object} handler.DataResponse
// @Router /quality/cases/{id}/drafts [post]
func (h *QualityHandler) Draft(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.DraftInput
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	out, err := h.service.Draft(ctx, a, id, p)
	qualityResponse(c, 200, out, err)
}

// Apply godoc
// @Summary 按批准版本调用分块或 Wiki 编辑器
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Param id path string true "资源标识"
// @Accept json
// @Param request body quality.ApplyRequest true "请求"
// @Param Idempotency-Key header string true "请求幂等键"
// @Param If-Match header string true "带双引号的资源版本"
// @Success 200 {object} handler.DataResponse
// @Router /quality/repairs/{id}/apply [post]
func (h *QualityHandler) Apply(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p quality.ApplyRequest
	if qualityBody(c, &p) != nil {
		qualityResponse(c, 0, nil, quality.ErrInvalid)
		return
	}
	w, ok := qualityWrite(c, true)
	if !ok {
		return
	}
	out, err := h.service.Apply(ctx, a, w, id, p)
	qualityResponse(c, 200, out, err)
}
