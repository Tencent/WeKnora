package im_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/im/dingtalk"
	"github.com/Tencent/WeKnora/internal/im/feishu"
	"github.com/Tencent/WeKnora/internal/im/mattermost"
	"github.com/Tencent/WeKnora/internal/im/qqbot"
	"github.com/Tencent/WeKnora/internal/im/slack"
	"github.com/Tencent/WeKnora/internal/im/telegram"
	"github.com/Tencent/WeKnora/internal/im/whatsapp"
	"github.com/Tencent/WeKnora/internal/im/yunzhijia"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMissingWebhookSecretsFailClosed(t *testing.T) {
	for _, adapter := range []im.Adapter{
		&dingtalk.Adapter{}, &feishu.Adapter{}, &mattermost.Adapter{}, &qqbot.Adapter{},
		&slack.Adapter{}, &telegram.Adapter{}, &whatsapp.Adapter{}, &yunzhijia.Adapter{},
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("POST", "/callback", nil)
		require.Error(t, adapter.VerifyCallback(ctx), "%T", adapter)
	}
}

func TestWebhookSecretsMustBeNonblankAndMatch(t *testing.T) {
	for _, tc := range []struct {
		secret, provided string
		valid            bool
	}{
		{"", "", false},
		{"   ", "   ", false},
		{"test-secret", "other", false},
		{"test-secret", "test-secret", true},
	} {
		for _, adapter := range []im.Adapter{
			telegram.NewWebhookAdapter("test-bot", tc.secret),
			mattermost.NewAdapter(nil, tc.secret, "", false),
		} {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			body := strings.NewReader(`{"token":"` + tc.provided + `"}`)
			c.Request = httptest.NewRequest("POST", "/callback", body)
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.Header.Set("X-Telegram-Bot-Api-Secret-Token", tc.provided)
			err := adapter.VerifyCallback(c)
			require.Equal(t, tc.valid, err == nil, "%T", adapter)
		}
	}
}

func TestSlackRejectsAttackerDownload(t *testing.T) {
	// A nil API client also proves rejection happens before any SDK/network call.
	adapter := &slack.Adapter{}
	for _, target := range []string{
		"https://evil.example/download", "https://files.slack.com.evil.example/",
		"http://files.slack.com/file", "https://files.slack.com:444/file",
	} {
		_, _, err := adapter.DownloadFile(context.Background(), &im.IncomingMessage{
			FileKey: "file", Extra: map[string]string{"url_private_download": target},
		})
		require.Error(t, err)
	}
}

func TestDingtalkRejectsAttackerReply(t *testing.T) {
	adapter := &dingtalk.Adapter{}
	err := adapter.SendReply(context.Background(),
		&im.IncomingMessage{Extra: map[string]string{"session_webhook": "https://evil.example/"}},
		&im.ReplyMessage{Content: "synthetic"})
	require.Error(t, err)
}
