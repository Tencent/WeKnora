package handler

import (
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/gin-gonic/gin"
)

func (h *AuthHandler) ConfigureWechatNotices(notices *service.WechatNoticeDelivery) {
	h.wechatNotices = notices
}

func (h *AuthHandler) WechatNoticesStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h.wechatMini == nil || !h.wechatNotices.Enabled() {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": service.WechatNoticeStatus{}})
		return
	}
	status, err := h.wechatNotices.Status(c.Request.Context())
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法读取微信订阅状态")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": status})
}

func (h *AuthHandler) AuthorizeWechatNotices(c *gin.Context) {
	if h.wechatMini == nil || !h.wechatNotices.Enabled() {
		miniError(c, http.StatusServiceUnavailable, "微信订阅通知尚未配置")
		return
	}
	var body struct {
		Code       string `json:"code"`
		TemplateID string `json:"template_id"`
	}
	if c.ShouldBindJSON(&body) != nil || !wechatMiniCredential.MatchString(body.Code) || body.TemplateID == "" {
		miniError(c, http.StatusBadRequest, "微信订阅凭证无效")
		return
	}
	ctx := c.Request.Context()
	current, err := h.wechatNotices.Status(ctx)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法读取微信订阅状态")
		return
	}
	if current.TemplateID != body.TemplateID {
		miniError(c, http.StatusBadRequest, "订阅模板已更新，请重试")
		return
	}
	openID, status := h.wechatMini.verifiedOpenID(ctx, body.Code)
	if status != http.StatusOK {
		miniError(c, status, "暂时无法验证小程序登录凭证")
		return
	}
	err = h.wechatNotices.Authorize(ctx, openID)
	if errors.Is(err, service.ErrWechatNoticeIdentity) {
		miniError(c, http.StatusForbidden, "请先为当前账户绑定此微信")
		return
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法保存订阅设置")
		return
	}
	h.WechatNoticesStatus(c)
}

func (h *AuthHandler) RevokeWechatNotices(c *gin.Context) {
	if err := h.wechatNotices.Revoke(c.Request.Context()); err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法取消微信订阅")
		return
	}
	h.WechatNoticesStatus(c)
}
