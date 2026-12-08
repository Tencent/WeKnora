package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrWechatNoticeIdentity = errors.New("wechat mini program account is not bound")
	wechatTemplateID        = regexp.MustCompile(`^[A-Za-z0-9_-]{10,200}$`)
	wechatField             = regexp.MustCompile(`^(thing|phrase|time|date)[0-9]{1,3}$`)
)

type wechatNoticeScope struct {
	AppID      string `gorm:"column:app_id;primaryKey"`
	TemplateID string `gorm:"column:template_id;primaryKey"`
	TenantID   uint64 `gorm:"column:tenant_id"`
	UserID     string `gorm:"column:user_id"`
	Subject    string
}

type wechatNoticeSubscription struct {
	Scope        wechatNoticeScope `gorm:"embedded"`
	Destination  string
	AuthorizedAt time.Time
}

func (wechatNoticeSubscription) TableName() string { return "wechat_notice_subscriptions" }

type wechatNoticeDelivery struct {
	Scope           wechatNoticeScope `gorm:"embedded"`
	NotificationID  string            `gorm:"column:notification_id;primaryKey"`
	Destination     string
	Kind            string
	Status          string
	Attempts        int
	CancelRequested bool
	NextAttemptAt   time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (wechatNoticeDelivery) TableName() string { return "wechat_notice_deliveries" }

type WechatNoticeStatus struct {
	Configured bool   `json:"configured"`
	TemplateID string `json:"template_id,omitempty"`
	Subscribed bool   `json:"subscribed"`
	LastStatus string `json:"last_status,omitempty"`
}

// WechatNoticeDelivery sends one opted-in automation result through the
// Mini Program subscription API. It never uses the interactive iLink channel.
type WechatNoticeDelivery struct {
	db     *gorm.DB
	appID  string
	secret string
	id     string
	target string
	fields map[string]string
	key    []byte
	client *http.Client

	tokenMu sync.Mutex
	token   string
	expires time.Time
}

func NewWechatNoticeDelivery(db *gorm.DB) *WechatNoticeDelivery {
	svc := &WechatNoticeDelivery{
		db: db, appID: os.Getenv("WECHAT_MINI_AUTH_APP_ID"), secret: os.Getenv("WECHAT_MINI_AUTH_APP_SECRET"),
		id: os.Getenv("WECHAT_MINI_PUSH_TEMPLATE_ID"), target: os.Getenv("WECHAT_MINI_PUSH_TARGET"),
		key: utils.GetAESKey(),
		client: &http.Client{Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	if svc.target == "" {
		svc.target = "formal"
	}
	if json.Unmarshal([]byte(os.Getenv("WECHAT_MINI_PUSH_FIELDS")), &svc.fields) != nil {
		svc.fields = nil
	}
	if svc.id != "" && !svc.Enabled() {
		logger.Warnf(context.Background(), "WeChat subscription delivery is disabled: check app, template, fields, target and encryption key")
	}
	return svc
}

func (s *WechatNoticeDelivery) Enabled() bool {
	if s == nil || s.db == nil || s.appID == "" || s.secret == "" || !wechatTemplateID.MatchString(s.id) ||
		len(s.key) != 32 || len(s.fields) < 2 || len(s.fields) > 5 ||
		(s.target != "formal" && s.target != "trial" && s.target != "developer") {
		return false
	}
	hasResult := false
	for name, field := range s.fields {
		isTime := strings.HasPrefix(name, "time") || strings.HasPrefix(name, "date")
		if !wechatField.MatchString(name) || (field != "title" && field != "status" && field != "time") ||
			isTime != (field == "time") || (strings.HasPrefix(name, "phrase") && field != "status") {
			return false
		}
		hasResult = hasResult || field == "status"
	}
	return hasResult
}

func (s *WechatNoticeDelivery) current(ctx context.Context, table string) *gorm.DB {
	tenant, user := notificationOwner(ctx)
	return s.db.WithContext(ctx).Table(table).Where("app_id = ? AND template_id = ? AND tenant_id = ? AND user_id = ?", s.appID, s.id, tenant, user)
}

func WechatMiniSubject(appID, openID string) string {
	hash := sha256.Sum256([]byte(appID + "\x00" + openID))
	return hex.EncodeToString(hash[:])
}

func (s *WechatNoticeDelivery) Status(ctx context.Context) (WechatNoticeStatus, error) {
	if !s.Enabled() {
		return WechatNoticeStatus{}, nil
	}
	out := WechatNoticeStatus{Configured: true, TemplateID: s.id}
	var count int64
	subscriptions := s.current(ctx, "wechat_notice_subscriptions").Where(`EXISTS (
		SELECT 1 FROM wechat_mini_bindings b
		WHERE b.app_id = wechat_notice_subscriptions.app_id AND b.user_id = wechat_notice_subscriptions.user_id
			AND b.subject = wechat_notice_subscriptions.subject
	)`)
	if err := subscriptions.Count(&count).Error; err != nil {
		return out, err
	}
	out.Subscribed = count != 0
	var row wechatNoticeDelivery
	err := s.current(ctx, "wechat_notice_deliveries").Order("updated_at DESC").Take(&row).Error
	if err == nil {
		out.LastStatus = row.Status
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return out, err
}

func (s *WechatNoticeDelivery) Authorize(ctx context.Context, openID string) error {
	if !s.Enabled() {
		return errors.New("wechat notification unavailable")
	}
	tenant, user := notificationOwner(ctx)
	if tenant == 0 || user == "" {
		return ErrWechatNoticeIdentity
	}
	subject := WechatMiniSubject(s.appID, openID)
	destination, err := utils.EncryptAESGCM(openID, s.key)
	if err != nil || !strings.HasPrefix(destination, utils.EncPrefix) {
		return errors.New("cannot encrypt wechat destination")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var binding struct{ Subject string }
		err := tx.Table("wechat_mini_bindings").Select("subject").Clauses(clause.Locking{Strength: "SHARE"}).
			Where("app_id = ? AND subject = ? AND user_id = ?", s.appID, subject, user).Take(&binding).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWechatNoticeIdentity
		}
		if err != nil {
			return err
		}
		row := wechatNoticeSubscription{
			Scope:       wechatNoticeScope{AppID: s.appID, TemplateID: s.id, TenantID: tenant, UserID: user, Subject: subject},
			Destination: destination, AuthorizedAt: time.Now().UTC(),
		}
		// A repeat request retains the existing authorization time. We never
		// convert one-time template consent into an unlimited subscription.
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
	})
}

// ClearWechatNoticeIdentity removes grants and unsent jobs across workspaces
// within the same transaction that removes the account's WeChat binding.
func ClearWechatNoticeIdentity(tx *gorm.DB, appID, user string) error {
	return revokeWechatNotices(tx, "app_id = ? AND user_id = ?", appID, user)
}

func revokeWechatNotices(tx *gorm.DB, where string, args ...any) error {
	if err := tx.Where(where, args...).Delete(&wechatNoticeSubscription{}).Error; err != nil {
		return err
	}
	return tx.Model(&wechatNoticeDelivery{}).Where(where, args...).Where("status IN ?", []string{"queued", "preparing", "sending"}).
		Updates(map[string]any{
			"cancel_requested": true,
			"status":           gorm.Expr("CASE WHEN status = ? THEN status ELSE ? END", "sending", "cancelled"),
			"destination":      gorm.Expr("CASE WHEN status = ? THEN destination ELSE ? END", "sending", ""),
		}).Error
}

func (s *WechatNoticeDelivery) Revoke(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	tenant, user := notificationOwner(ctx)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return revokeWechatNotices(tx, "app_id = ? AND template_id = ? AND tenant_id = ? AND user_id = ?", s.appID, s.id, tenant, user)
	})
}

func (s *WechatNoticeDelivery) reserve(ctx context.Context) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var candidate struct {
			Subscription   wechatNoticeSubscription `gorm:"embedded"`
			NotificationID string
			CreatedAt      time.Time
			Kind           string
		}
		selectRow := tx.Table("wechat_notice_subscriptions AS s").
			Select("s.*, n.id AS notification_id, n.created_at, n.kind").
			Joins("JOIN notifications n ON n.tenant_id = s.tenant_id AND n.user_id = s.user_id AND n.created_at > s.authorized_at").
			Joins("JOIN wechat_mini_bindings b ON b.app_id = s.app_id AND b.user_id = s.user_id AND b.subject = s.subject").
			Joins("JOIN users u ON u.id = s.user_id AND u.is_active = ?", true).
			Where("s.app_id = ? AND s.template_id = ?", s.appID, s.id).
			Where("n.kind IN ?", []string{types.NotificationAutomationSucceeded, types.NotificationAutomationFailed}).
			Where("NOT EXISTS (SELECT 1 FROM wechat_notice_deliveries d WHERE d.app_id = s.app_id AND d.template_id = s.template_id AND d.notification_id = n.id)").
			Order("n.created_at, n.id").Limit(1).Scan(&candidate)
		if selectRow.Error != nil || selectRow.RowsAffected == 0 {
			return selectRow.Error
		}
		used := tx.Where("app_id = ? AND template_id = ? AND tenant_id = ? AND user_id = ? AND authorized_at = ?",
			s.appID, s.id, candidate.Subscription.Scope.TenantID, candidate.Subscription.Scope.UserID, candidate.Subscription.AuthorizedAt).Delete(&wechatNoticeSubscription{})
		if used.Error != nil || used.RowsAffected != 1 {
			return used.Error
		}
		now := time.Now().UTC()
		job := wechatNoticeDelivery{
			Scope: candidate.Subscription.Scope, NotificationID: candidate.NotificationID, Kind: candidate.Kind,
			Destination: candidate.Subscription.Destination, CreatedAt: candidate.CreatedAt, Status: "queued",
			NextAttemptAt: now, UpdatedAt: now,
		}
		return tx.Create(&job).Error
	})
}

func (s *WechatNoticeDelivery) tick(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	// After a crash the remote service may have already accepted a sending row.
	// Record that ambiguity, without risking a duplicate external notification.
	queue := s.db.WithContext(ctx).Model(&wechatNoticeDelivery{}).Where("app_id = ? AND template_id = ?", s.appID, s.id)
	stale := time.Now().UTC().Add(-time.Minute)
	if err := queue.Session(&gorm.Session{}).Where("status = ? AND updated_at < ?", "sending", stale).
		Updates(map[string]any{"status": "unknown", "destination": ""}).Error; err != nil {
		return err
	}
	// A worker that stopped while preparing made no send request. Its old
	// attempt cannot resume once the next worker claims this row.
	if err := queue.Session(&gorm.Session{}).Where("status = ? AND updated_at < ?", "preparing", stale).
		Update("status", "queued").Error; err != nil {
		return err
	}
	if err := s.reserve(ctx); err != nil {
		return err
	}
	var job wechatNoticeDelivery
	err := queue.Session(&gorm.Session{}).Where("status = ? AND next_attempt_at <= ?", "queued", time.Now().UTC()).
		Order("next_attempt_at, created_at, notification_id").Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	row := queue.Session(&gorm.Session{}).Where("notification_id = ?", job.NotificationID)
	claimed := row.Session(&gorm.Session{}).Where("status = ? AND attempts = ?", "queued", job.Attempts).
		Updates(map[string]any{"status": "preparing", "attempts": gorm.Expr("attempts + 1")})
	if claimed.Error != nil || claimed.RowsAffected != 1 {
		return claimed.Error
	}
	job.Attempts++
	status := s.deliver(ctx, job)
	resultCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	sending := row.Session(&gorm.Session{Context: resultCtx}).
		Where("status IN ? AND attempts = ?", []string{"preparing", "sending"}, job.Attempts)
	if status == "retry" {
		if job.Attempts < 3 {
			delay := time.Duration(job.Attempts) * time.Minute
			retry := sending.Session(&gorm.Session{}).Where("cancel_requested = ?", false).
				Updates(map[string]any{"status": "queued", "next_attempt_at": time.Now().UTC().Add(delay)})
			if retry.Error != nil || retry.RowsAffected == 1 {
				return retry.Error
			}
		}
		return sending.Updates(map[string]any{
			"status": gorm.Expr("CASE WHEN cancel_requested THEN ? ELSE ? END", "cancelled", "failed"), "destination": "",
		}).Error
	}
	return sending.Updates(map[string]any{"status": status, "destination": ""}).Error
}

func (s *WechatNoticeDelivery) Run(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := s.tick(ctx); err != nil && ctx.Err() == nil {
				logger.Warnf(ctx, "WeChat subscription dispatch could not finish a queue tick")
			}
		}
	}
}

func (s *WechatNoticeDelivery) post(ctx context.Context, path string, payload any, output any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.weixin.qq.com"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	result, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer result.Body.Close()
	if result.StatusCode != http.StatusOK {
		return errors.New("wechat provider returned HTTP " + strconv.Itoa(result.StatusCode))
	}
	return json.NewDecoder(io.LimitReader(result.Body, 16384)).Decode(output)
}

func (s *WechatNoticeDelivery) accessToken(ctx context.Context, rejected string) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if s.token != "" && s.token != rejected && time.Until(s.expires) > time.Minute {
		return s.token, nil
	}
	var output struct {
		Token   string `json:"access_token"`
		Expires int    `json:"expires_in"`
		Code    int    `json:"errcode"`
	}
	input := map[string]any{"grant_type": "client_credential", "appid": s.appID, "secret": s.secret, "force_refresh": rejected != ""}
	if err := s.post(ctx, "/cgi-bin/stable_token", input, &output); err != nil || output.Code != 0 || output.Token == "" || output.Expires <= 0 {
		return "", errors.New("wechat service access token unavailable")
	}
	s.token = output.Token
	s.expires = time.Now().Add(time.Duration(output.Expires) * time.Second)
	return s.token, nil
}

// markSending is the point at which a delivery can no longer be cancelled
// locally. Token acquisition and refresh happen before this decision.
func (s *WechatNoticeDelivery) markSending(ctx context.Context, job wechatNoticeDelivery, status string) (bool, error) {
	db := s.db.WithContext(ctx)
	binding := db.Table("wechat_mini_bindings b").Select("1").
		Joins("JOIN users u ON u.id = b.user_id AND u.is_active = ?", true).
		Where("b.app_id = ? AND b.subject = ? AND b.user_id = ?", s.appID, job.Scope.Subject, job.Scope.UserID)
	result := db.Model(&wechatNoticeDelivery{}).
		Where("app_id = ? AND template_id = ? AND notification_id = ?", s.appID, s.id, job.NotificationID).
		Where("status = ? AND attempts = ? AND cancel_requested = ?", status, job.Attempts, false).
		Where("EXISTS (?)", binding).Update("status", "sending")
	return result.RowsAffected == 1, result.Error
}

func (s *WechatNoticeDelivery) deliver(ctx context.Context, job wechatNoticeDelivery) string {
	if !strings.HasPrefix(job.Destination, utils.EncPrefix) {
		return "failed"
	}
	openID, err := utils.DecryptAESGCM(job.Destination, s.key)
	if err != nil || WechatMiniSubject(s.appID, openID) != job.Scope.Subject {
		return "failed"
	}
	token, err := s.accessToken(ctx, "")
	if err != nil {
		return "retry"
	}
	state := "已完成"
	if job.Kind == types.NotificationAutomationFailed {
		state = "未完成"
	}
	china := time.FixedZone("CST", 8*60*60)
	values := map[string]string{"title": "Miko 任务", "status": state, "time": job.CreatedAt.In(china).Format("2006-01-02 15:04")}
	fields := make(map[string]map[string]string, len(s.fields))
	for key, value := range s.fields {
		content := values[value]
		if strings.HasPrefix(key, "date") {
			content = content[:10]
		}
		fields[key] = map[string]string{"value": content}
	}
	body := map[string]any{
		"touser": openID, "template_id": s.id, "data": fields, "page": "pages/account/index?view=notifications",
		"miniprogram_state": s.target, "lang": "zh_CN",
	}
	status := "preparing"
	for attempt := 0; attempt < 2; attempt++ {
		allowed, err := s.markSending(ctx, job, status)
		if err != nil {
			return "retry"
		}
		if !allowed {
			return "cancelled"
		}
		status = "sending"
		var output struct {
			Code *int `json:"errcode"`
		}
		if err := s.post(ctx, "/cgi-bin/message/subscribe/send?access_token="+url.QueryEscape(token), body, &output); err != nil || output.Code == nil {
			return "unknown"
		}
		switch *output.Code {
		case 0:
			return "sent"
		case 43101:
			return "declined"
		case 45009, 45011:
			return "retry"
		case 40001, 40014, 42001:
			if attempt == 1 {
				return "failed"
			}
			token, err = s.accessToken(ctx, token)
			if err != nil {
				return "retry"
			}
		default:
			return "failed"
		}
	}
	return "failed"
}
