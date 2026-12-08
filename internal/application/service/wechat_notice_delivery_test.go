package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type noticeTestTransport func(*http.Request) (*http.Response, error)

func (f noticeTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func noticeDeliveryFixture(t *testing.T) (*WechatNoticeDelivery, *automationFixture) {
	t.Helper()
	f := newAutomationFixture(t)
	for _, migration := range []string{"000054_wechat_mini_bindings.up.sql", "000055_wechat_notice_delivery.up.sql"} {
		data, err := os.ReadFile("../../../migrations/sqlite/" + migration)
		require.NoError(t, err)
		require.NoError(t, f.db.Exec(string(data)).Error)
	}
	require.NoError(t, f.db.Exec("CREATE TABLE IF NOT EXISTS users (id TEXT PRIMARY KEY, is_active BOOLEAN NOT NULL)").Error)
	require.NoError(t, f.db.Exec("INSERT INTO users (id,is_active) VALUES ('u',true),('other',true)").Error)
	require.NoError(t, f.db.Exec("INSERT INTO wechat_mini_bindings (app_id,subject,user_id) VALUES ('qa-app',?,'u')",
		WechatMiniSubject("qa-app", "verified-openid")).Error)
	d := &WechatNoticeDelivery{
		db: f.db, appID: "qa-app", secret: "fixture-app-secret", id: "fixture-template", target: "trial",
		fields: map[string]string{"thing1": "title", "phrase2": "status", "time3": "time"}, key: []byte(strings.Repeat("T", 32)),
	}
	require.True(t, d.Enabled())
	return d, f
}

func TestWechatNoticeUsesVerifiedConsentedDestinationOnce(t *testing.T) {
	d, f := noticeDeliveryFixture(t)
	notices := NewNotificationService(f.db)
	past := time.Now().UTC().Add(-time.Hour)
	future := time.Now().UTC().Add(time.Second)
	add := func(id, user, kind string, at time.Time) {
		notices.Notify(f.ctx, &types.Notification{ID: id, TenantID: automationTenant, UserID: user, Kind: kind, Title: "private raw title", Body: "private raw body", CreatedAt: at})
	}
	add("too-old", "u", types.NotificationAutomationSucceeded, past)
	require.ErrorIs(t, d.Authorize(f.ctx, "fake-openid"), ErrWechatNoticeIdentity)
	other := types.WithCaller(context.Background(), types.Caller{TenantID: automationTenant, UserID: "other"})
	require.ErrorIs(t, d.Authorize(other, "verified-openid"), ErrWechatNoticeIdentity)
	require.NoError(t, d.Authorize(f.ctx, "verified-openid"))
	require.NoError(t, d.Authorize(f.ctx, "verified-openid"))
	add("other-owner", "other", types.NotificationAutomationSucceeded, future)
	add("approval", "u", types.NotificationAutomationAwaitingApproval, future)
	add("first-delivery", "u", types.NotificationAutomationSucceeded, future)
	add("second-delivery", "u", types.NotificationAutomationFailed, future.Add(time.Second))

	var tokenCalls, sends int
	d.client = &http.Client{Transport: noticeTestTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "api.weixin.qq.com", req.URL.Host)
		var body map[string]any
		require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
		if req.URL.Path == "/cgi-bin/stable_token" {
			tokenCalls++
			require.Equal(t, "fixture-app-secret", body["secret"])
			return noticeTestResponse(`{"access_token":"service-token","expires_in":7200}`), nil
		}
		sends++
		require.Equal(t, "/cgi-bin/message/subscribe/send", req.URL.Path)
		require.Equal(t, "service-token", req.URL.Query().Get("access_token"))
		require.Equal(t, "verified-openid", body["touser"])
		require.Equal(t, "fixture-template", body["template_id"])
		require.Equal(t, "trial", body["miniprogram_state"])
		require.Equal(t, "pages/account/index?view=notifications", body["page"])
		fields := body["data"].(map[string]any)
		require.Equal(t, map[string]any{"value": "Miko 任务"}, fields["thing1"])
		require.Equal(t, map[string]any{"value": "已完成"}, fields["phrase2"])
		return noticeTestResponse(`{"errcode":0}`), nil
	})}
	status, err := d.Status(f.ctx)
	require.NoError(t, err)
	require.True(t, status.Subscribed)
	require.NoError(t, d.tick(f.ctx))
	require.NoError(t, d.tick(f.ctx))
	require.Equal(t, 1, tokenCalls)
	require.Equal(t, 1, sends)
	status, err = d.Status(f.ctx)
	require.NoError(t, err)
	require.False(t, status.Subscribed)
	require.Equal(t, "sent", status.LastStatus)
	var rows []wechatNoticeDelivery
	require.NoError(t, f.db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, "first-delivery", rows[0].NotificationID)
	require.Empty(t, rows[0].Destination)
}

func TestWechatNoticeRevocationAndUncertainDeliveryNeverSendTwice(t *testing.T) {
	d, f := noticeDeliveryFixture(t)
	var sends int
	d.client = &http.Client{Transport: noticeTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/cgi-bin/stable_token" {
			return noticeTestResponse(`{"access_token":"token","expires_in":7200}`), nil
		}
		sends++
		return nil, errors.New("lost provider response")
	})}
	require.NoError(t, d.Authorize(f.ctx, "verified-openid"))
	NewNotificationService(f.db).Notify(f.ctx, &types.Notification{
		TenantID: automationTenant, UserID: "u", Kind: types.NotificationAutomationFailed, Title: "failed", CreatedAt: time.Now().UTC().Add(time.Second),
	})
	require.NoError(t, d.reserve(f.ctx))
	require.NoError(t, d.Revoke(f.ctx))
	require.NoError(t, d.tick(f.ctx))
	require.Zero(t, sends)
	require.NoError(t, d.Authorize(f.ctx, "verified-openid"))
	notices := NewNotificationService(f.db)
	notices.Notify(f.ctx, &types.Notification{
		ID: "possible-provider-success", TenantID: automationTenant, UserID: "u", Kind: types.NotificationAutomationFailed, Title: "failed",
		CreatedAt: time.Now().UTC().Add(2 * time.Second),
	})
	require.NoError(t, d.tick(f.ctx))
	require.NoError(t, d.tick(f.ctx))
	require.Equal(t, 1, sends)
	var row wechatNoticeDelivery
	require.NoError(t, f.db.Where("notification_id = ?", "possible-provider-success").Take(&row).Error)
	require.Equal(t, "unknown", row.Status)
	require.Empty(t, row.Destination)
}

func TestWechatNoticeRetriesWhenWeChatDidNotReceiveMessage(t *testing.T) {
	d, f := noticeDeliveryFixture(t)
	require.NoError(t, d.Authorize(f.ctx, "verified-openid"))
	NewNotificationService(f.db).Notify(f.ctx, &types.Notification{
		ID: "retry-result", TenantID: automationTenant, UserID: "u", Kind: types.NotificationAutomationSucceeded,
		Title: "finished", CreatedAt: time.Now().UTC().Add(time.Second),
	})
	var tokenCalls, sends int
	d.client = &http.Client{Transport: noticeTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/cgi-bin/stable_token" {
			tokenCalls++
			if tokenCalls == 1 {
				return nil, errors.New("temporary token outage")
			}
			return noticeTestResponse(`{"access_token":"token","expires_in":7200}`), nil
		}
		sends++
		return noticeTestResponse(`{"errcode":0}`), nil
	})}
	require.NoError(t, d.tick(f.ctx))
	require.NoError(t, d.tick(f.ctx))
	require.Equal(t, 1, tokenCalls)
	require.Zero(t, sends)
	status, err := d.Status(f.ctx)
	require.NoError(t, err)
	require.Equal(t, "queued", status.LastStatus)
	require.NoError(t, f.db.Model(&wechatNoticeDelivery{}).Where("notification_id = ?", "retry-result").
		Update("next_attempt_at", time.Now().UTC().Add(-time.Second)).Error)
	require.NoError(t, d.tick(f.ctx))
	require.Equal(t, 2, tokenCalls)
	require.Equal(t, 1, sends)
	status, err = d.Status(f.ctx)
	require.NoError(t, err)
	require.Equal(t, "sent", status.LastStatus)
}

func TestWechatNoticeRevocationDuringTokenRequestPreventsSend(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		name := "initial token"
		if refresh {
			name = "token rejected and refreshing"
		}
		t.Run(name, func(t *testing.T) {
			d, f := noticeDeliveryFixture(t)
			require.NoError(t, d.Authorize(f.ctx, "verified-openid"))
			NewNotificationService(f.db).Notify(f.ctx, &types.Notification{
				ID: "revoked-before-send", TenantID: automationTenant, UserID: "u",
				Kind: types.NotificationAutomationSucceeded, Title: "finished", CreatedAt: time.Now().UTC().Add(time.Second),
			})
			var sends int
			d.client = &http.Client{Transport: noticeTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/cgi-bin/stable_token" {
					if !refresh || sends > 0 {
						status, err := d.Status(f.ctx)
						require.NoError(t, err)
						if refresh {
							require.Equal(t, "sending", status.LastStatus)
						} else {
							require.Equal(t, "preparing", status.LastStatus)
						}
						require.NoError(t, d.Revoke(f.ctx))
					}
					return noticeTestResponse(`{"access_token":"token","expires_in":7200}`), nil
				}
				require.Equal(t, "/cgi-bin/message/subscribe/send", req.URL.Path)
				sends++
				return noticeTestResponse(`{"errcode":40001}`), nil
			})}
			require.NoError(t, d.tick(f.ctx))
			require.NoError(t, d.tick(f.ctx))
			if refresh {
				require.Equal(t, 1, sends)
			} else {
				require.Zero(t, sends)
			}
			status, err := d.Status(f.ctx)
			require.NoError(t, err)
			require.False(t, status.Subscribed)
			require.Equal(t, "cancelled", status.LastStatus)
			var job wechatNoticeDelivery
			require.NoError(t, f.db.Where("notification_id = ?", "revoked-before-send").Take(&job).Error)
			require.Empty(t, job.Destination)
		})
	}
}

func noticeTestResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
