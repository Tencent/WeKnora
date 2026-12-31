package slack

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestURLVerificationRequiresSlackSignature(t *testing.T) {
	const body = `{"type":"url_verification","challenge":"test-challenge"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("test-secret"))
	_, _ = fmt.Fprintf(mac, "v0:%s:%s", ts, body)
	for _, tt := range []struct {
		secret string
		status int
	}{
		{"", http.StatusForbidden},
		{"wrong", http.StatusForbidden},
		{"test-secret", http.StatusOK},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("X-Slack-Request-Timestamp", ts)
		c.Request.Header.Set("X-Slack-Signature", fmt.Sprintf("v0=%x", mac.Sum(nil)))
		adapter := &Adapter{signingSecret: tt.secret}
		require.True(t, adapter.HandleURLVerification(c))
		require.Equal(t, tt.status, w.Code)
		require.Equal(t, tt.status == http.StatusOK, strings.Contains(w.Body.String(), "test-challenge"))
	}
}
