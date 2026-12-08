package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const wechatCodeEndpoint = "https://api.weixin.qq.com/sns/jscode2session"

var wechatMiniCredential = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

type wechatMiniBinding struct {
	AppID        string  `gorm:"column:app_id;primaryKey"`
	Subject      string  `gorm:"column:subject;primaryKey"`
	UserID       *string `gorm:"column:user_id"`
	PendingEmail string
	Lease        string
	LeaseUntil   int64
}

func (wechatMiniBinding) TableName() string { return "wechat_mini_bindings" }

type wechatMiniAuth struct {
	db     *gorm.DB
	appID  string
	secret string
	client *http.Client
}

// ConfigureWechatMini enables native login only when the deployment supplies
// credentials for one Mini Program. Existing auth providers are independent.
func (h *AuthHandler) ConfigureWechatMini(db *gorm.DB) {
	appID := os.Getenv("WECHAT_MINI_AUTH_APP_ID")
	secret := os.Getenv("WECHAT_MINI_AUTH_APP_SECRET")
	if db == nil || !wechatMiniCredential.MatchString(appID) || !wechatMiniCredential.MatchString(secret) {
		return
	}
	h.wechatMini = &wechatMiniAuth{db: db, appID: appID, secret: secret, client: &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func miniError(c *gin.Context, status int, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"success": false, "message": message})
}

func (provider *wechatMiniAuth) verifiedOpenID(ctx context.Context, code string) (string, int) {
	if !wechatMiniCredential.MatchString(code) {
		return "", http.StatusBadRequest
	}
	query := url.Values{"appid": {provider.appID}, "secret": {provider.secret}, "js_code": {code}, "grant_type": {"authorization_code"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wechatCodeEndpoint+"?"+query.Encode(), nil)
	if err != nil {
		return "", http.StatusBadGateway
	}
	res, err := provider.client.Do(req)
	if err != nil {
		return "", http.StatusBadGateway
	}
	defer res.Body.Close()
	var output struct {
		OpenID string `json:"openid"`
		Err    int    `json:"errcode"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&output) != nil {
		return "", http.StatusBadGateway
	}
	switch output.Err {
	case 40029, 40163:
		return "", http.StatusBadRequest
	case 45009, 45011:
		return "", http.StatusTooManyRequests
	}
	if output.Err != 0 || !wechatMiniCredential.MatchString(output.OpenID) {
		return "", http.StatusBadGateway
	}
	return output.OpenID, http.StatusOK
}

func (h *AuthHandler) wechatMiniSubject(c *gin.Context, code string) (string, bool) {
	if h.wechatMini == nil {
		miniError(c, http.StatusServiceUnavailable, "微信小程序登录尚未开通")
		return "", false
	}
	openID, status := h.wechatMini.verifiedOpenID(c.Request.Context(), code)
	switch status {
	case http.StatusOK:
		return service.WechatMiniSubject(h.wechatMini.appID, openID), true
	case http.StatusBadRequest:
		miniError(c, status, "微信登录凭证已失效，请重试")
	case http.StatusTooManyRequests:
		miniError(c, status, "微信登录请求过于频繁")
	default:
		miniError(c, status, "暂时无法验证微信身份")
	}
	return "", false
}

func (provider *wechatMiniAuth) binding(ctx context.Context, subject string) (wechatMiniBinding, error) {
	var row wechatMiniBinding
	err := provider.db.WithContext(ctx).Where("app_id = ? AND subject = ?", provider.appID, subject).Take(&row).Error
	return row, err
}

func (h *AuthHandler) WechatMiniLogin(c *gin.Context) {
	if h.wechatMini == nil {
		miniError(c, http.StatusServiceUnavailable, "微信小程序登录尚未开通")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if c.ShouldBindJSON(&req) != nil {
		miniError(c, http.StatusBadRequest, "微信登录凭证无效")
		return
	}
	subject, ok := h.wechatMiniSubject(c, req.Code)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	binding, err := h.wechatMini.binding(ctx, subject)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		miniError(c, http.StatusServiceUnavailable, "暂时无法读取微信账户")
		return
	}
	var user *types.User
	if binding.UserID != nil {
		user, err = h.userService.GetUserByID(ctx, *binding.UserID)
	} else if h.resolveRegistrationMode(ctx) != config.AuthRegistrationModeSelfServe {
		miniError(c, http.StatusForbidden, "请先使用已有账户登录并绑定微信")
		return
	} else {
		user, err = h.provisionWechatMiniUser(ctx, subject)
	}
	if err != nil || user == nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法登录微信账户，请稍后重试")
		return
	}
	if !user.IsActive {
		miniError(c, http.StatusForbidden, "当前账户已停用")
		return
	}
	access, refresh, err := h.userService.GenerateTokens(ctx, user)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法签发登录会话")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "token": access, "refresh_token": refresh, "user": user})
}

func (h *AuthHandler) provisionWechatMiniUser(ctx context.Context, subject string) (*types.User, error) {
	provider := h.wechatMini
	db := provider.db.WithContext(ctx)
	seed := hex.EncodeToString(wechatMiniRandom(16))
	lease := hex.EncodeToString(wechatMiniRandom(16))
	address := "wx_" + seed + "@wechat.invalid"
	row := wechatMiniBinding{AppID: provider.appID, Subject: subject, PendingEmail: address, Lease: lease, LeaseUntil: time.Now().Add(time.Minute).Unix()}
	created := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if created.Error != nil {
		return nil, created.Error
	}
	if created.RowsAffected == 0 {
		existing, err := provider.binding(ctx, subject)
		if err != nil {
			return nil, err
		}
		if existing.UserID != nil {
			return h.userService.GetUserByID(ctx, *existing.UserID)
		}
		claimed := db.Model(&wechatMiniBinding{}).
			Where("app_id = ? AND subject = ? AND user_id IS NULL AND lease_until <= ?", provider.appID, subject, time.Now().Unix()).
			Updates(map[string]any{"lease": lease, "lease_until": row.LeaseUntil})
		if claimed.Error != nil || claimed.RowsAffected != 1 {
			return nil, errors.New("mini program registration is being processed")
		}
		address = existing.PendingEmail
	}

	pending := db.Model(&wechatMiniBinding{}).Where("app_id = ? AND subject = ? AND user_id IS NULL AND lease = ?", provider.appID, subject, lease)
	defer func() {
		// Release a failed attempt so a fresh one-time WeChat code can resume it.
		_ = pending.Session(&gorm.Session{Context: context.WithoutCancel(ctx)}).Update("lease_until", 0).Error
	}()

	user, err := h.userService.GetUserByEmail(ctx, address)
	if user == nil && (err == nil || errors.Is(err, service.ErrUserNotFound)) {
		user, err = h.userService.Register(ctx, &types.RegisterRequest{
			Username: "wx_" + hex.EncodeToString(wechatMiniRandom(10)), Email: address,
			Password: hex.EncodeToString(wechatMiniRandom(24)), TenantProvisioning: h.resolveDefaultTenantMode(ctx),
		})
	}
	if err != nil || user == nil {
		return nil, errors.New("failed to create mini program account")
	}
	done := pending.Updates(map[string]any{"user_id": user.ID, "pending_email": "", "lease": "", "lease_until": 0})
	if done.Error != nil || done.RowsAffected != 1 {
		return nil, errors.New("failed to bind mini program account")
	}
	return user, nil
}

func wechatMiniRandom(size int) []byte {
	value := make([]byte, size)
	rand.Read(value)
	return value
}

func (h *AuthHandler) WechatMiniBinding(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h.wechatMini == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"configured": false, "bound": false}})
		return
	}
	user, err := h.userService.GetCurrentUser(c.Request.Context())
	if err != nil || user == nil {
		miniError(c, http.StatusUnauthorized, "请先登录")
		return
	}
	var count int64
	if err := h.wechatMini.db.WithContext(c.Request.Context()).Model(&wechatMiniBinding{}).
		Where("app_id = ? AND user_id = ?", h.wechatMini.appID, user.ID).Count(&count).Error; err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法读取微信绑定")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"configured": true, "bound": count > 0, "can_unbind": count > 0 && !strings.HasSuffix(user.Email, "@wechat.invalid")}})
}

func (h *AuthHandler) BindWechatMini(c *gin.Context) {
	if h.wechatMini == nil {
		miniError(c, http.StatusServiceUnavailable, "微信小程序登录尚未开通")
		return
	}
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&req) != nil || req.Password == "" || len(req.Password) > 72 {
		miniError(c, http.StatusBadRequest, "请输入当前账户密码")
		return
	}
	ctx := c.Request.Context()
	user, err := h.userService.GetCurrentUser(ctx)
	if err != nil || user == nil || !user.IsActive {
		miniError(c, http.StatusUnauthorized, "请先登录")
		return
	}
	if h.userService.ValidatePassword(ctx, user.ID, req.Password) != nil {
		miniError(c, http.StatusForbidden, "当前账户密码不正确")
		return
	}
	subject, ok := h.wechatMiniSubject(c, req.Code)
	if !ok {
		return
	}
	provider := h.wechatMini
	row := wechatMiniBinding{AppID: provider.appID, Subject: subject, UserID: &user.ID}
	result := provider.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法绑定微信")
		return
	}
	if result.RowsAffected == 0 {
		existing, err := provider.binding(ctx, subject)
		if err != nil || existing.UserID == nil || *existing.UserID != user.ID {
			miniError(c, http.StatusConflict, "此微信或当前账户已有登录绑定")
			return
		}
	}
	h.WechatMiniBinding(c)
}

func (h *AuthHandler) UnbindWechatMini(c *gin.Context) {
	if h.wechatMini == nil {
		miniError(c, http.StatusServiceUnavailable, "微信小程序登录尚未开通")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&req) != nil || req.Password == "" || len(req.Password) > 72 {
		miniError(c, http.StatusBadRequest, "请输入当前账户密码")
		return
	}
	ctx := c.Request.Context()
	user, err := h.userService.GetCurrentUser(ctx)
	if err != nil || user == nil || !user.IsActive {
		miniError(c, http.StatusUnauthorized, "请先登录")
		return
	}
	if strings.HasSuffix(user.Email, "@wechat.invalid") {
		miniError(c, http.StatusForbidden, "此账户当前使用微信登录")
		return
	}
	if h.userService.ValidatePassword(ctx, user.ID, req.Password) != nil {
		miniError(c, http.StatusForbidden, "当前账户密码不正确")
		return
	}
	provider := h.wechatMini
	if err := provider.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("app_id = ? AND user_id = ?", provider.appID, user.ID).Delete(&wechatMiniBinding{}).Error; err != nil {
			return err
		}
		return service.ClearWechatNoticeIdentity(tx, provider.appID, user.ID)
	}); err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法解绑微信")
		return
	}
	h.WechatMiniBinding(c)
}
