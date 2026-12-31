package feishu

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestURLVerificationRequiresFeishuToken(t *testing.T) {
	for _, tt := range []struct {
		token  string
		status int
	}{
		{"", http.StatusForbidden},
		{"wrong", http.StatusForbidden},
		{"test-token", http.StatusOK},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
			`{"type":"url_verification","token":"test-token","challenge":"test-challenge"}`))
		adapter := &Adapter{verificationToken: tt.token}
		require.True(t, adapter.HandleURLVerification(c))
		require.Equal(t, tt.status, w.Code)
		require.Equal(t, tt.status == http.StatusOK, strings.Contains(w.Body.String(), "test-challenge"))
	}
}
