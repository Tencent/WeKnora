package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/service/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

// QualityHandler serves authenticated quality requests.
type QualityHandler struct{ service *quality.Service }

// NewQualityHandler binds the HTTP adapter to the quality service.
func NewQualityHandler(service *quality.Service) *QualityHandler { return &QualityHandler{service} }

// Strict decoding prevents an unsupported experimental option from silently
// becoming an experiment with identical settings.
func qualityBody(c *gin.Context, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return quality.ErrInvalid
	}
	return nil
}

func qualityResponse(c *gin.Context, status int, data any, err error) {
	c.Header("Cache-Control", "no-store")
	if err == nil {
		c.JSON(status, gin.H{"success": true, "data": data})
		return
	}
	// Do not leak a model, storage or SQL error to either clients or request logs.
	switch err {
	case quality.ErrInvalid:
		status = http.StatusBadRequest
	case quality.ErrDenied:
		status = http.StatusForbidden
	case quality.ErrMissing:
		status = http.StatusNotFound
	case quality.ErrStale:
		status = http.StatusPreconditionFailed
	case quality.ErrConflict:
		status = http.StatusConflict
	case quality.ErrBusy:
		status = http.StatusTooManyRequests
	default:
		status = http.StatusServiceUnavailable
		err = quality.ErrUnavailable
	}
	c.AbortWithStatusJSON(status, gin.H{"success": false, "error": err.Error(), "message": err.Error()})
}

func (h *QualityHandler) actor(c *gin.Context, role types.TenantRole) (quality.Actor, bool) {
	a, err := h.service.Web(c.Request.Context(), role)
	if err != nil {
		qualityResponse(c, 0, nil, err)
	}
	return a, err == nil
}

// QualityFeatures godoc
// @Summary 查看当前空间可用的问答质量能力
// @Tags 检索与质量
// @Produce json
// @Security Bearer
// @Success 200 {object} handler.DataResponse{data=quality.Features}
// @Router /quality/features [get]
func (h *QualityHandler) QualityFeatures(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleViewer)
	if !ok {
		return
	}
	f := quality.FeaturesFor(a.Tenant)
	if !f.Feedback {
		f.Withdrawal = h.service.HasVotes(c.Request.Context(), a)
	}
	if !a.Role.HasPermission(types.TenantRoleAdmin) {
		f.Drafts = false
		f.Apply = false
		f.Studio = false
		f.Evaluation = false
		f.Answers = false
		f.Index = false
	}
	qualityResponse(c, 200, f, nil)
}

// Probe godoc
// @Summary 执行一次只读检索诊断
// @Tags 检索与质量
// @Accept json
// @Produce json
// @Security Bearer
// @Param request body quality.Probe true "已授权的查询与实验参数"
// @Success 200 {object} handler.DataResponse{data=quality.ProbeResult}
// @Router /quality/probes [post]
func (h *QualityHandler) Probe(c *gin.Context) {
	a, ok := h.actor(c, types.TenantRoleAdmin)
	if !ok {
		return
	}
	var req quality.Probe
	if err := qualityBody(c, &req); err != nil {
		qualityResponse(c, 0, nil, err)
		return
	}
	result, err := h.service.RunProbe(c.Request.Context(), a, req)
	qualityResponse(c, 200, result, err)
}
