package feishu

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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

func encryptFeishuTestEvent(t *testing.T, encryptKey string, plaintext []byte) string {
	t.Helper()
	key := sha256.Sum256([]byte(encryptKey))
	iv := make([]byte, aes.BlockSize)
	padLen := aes.BlockSize - len(plaintext)%aes.BlockSize
	padded := append(append([]byte(nil), plaintext...), make([]byte, padLen)...)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	block, err := aes.NewCipher(key[:])
	require.NoError(t, err)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	return base64.StdEncoding.EncodeToString(append(iv, ct...))
}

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

func TestFeishuVerifyCallbackEnforcesEncryptionSignatureAndTimestamp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		verifyToken = "verify-secret"
		encryptKey  = "encrypt-secret-key"
	)
	adapter := &Adapter{verificationToken: verifyToken, encryptKey: encryptKey}
	nowTS := strconv.FormatInt(time.Now().Unix(), 10)
	staleTS := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)

	plainEvent := fmt.Sprintf(`{"header":{"event_type":"im.message.receive_v1","token":%q,"create_time":%q}}`,
		verifyToken, strconv.FormatInt(time.Now().UnixMilli(), 10))
	encPayload, err := json.Marshal(map[string]string{
		"encrypt": encryptFeishuTestEvent(t, encryptKey, []byte(plainEvent)),
	})
	require.NoError(t, err)

	sign := func(ts, nonce string, body []byte) string {
		sum := sha256.Sum256([]byte(ts + nonce + encryptKey + string(body)))
		return fmt.Sprintf("%x", sum)
	}

	t.Run("valid encrypted callback with signature passes", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encPayload)))
		c.Request.Header.Set("X-Lark-Request-Timestamp", nowTS)
		c.Request.Header.Set("X-Lark-Request-Nonce", "nonce-1")
		c.Request.Header.Set("X-Lark-Signature", sign(nowTS, "nonce-1", encPayload))
		require.NoError(t, adapter.VerifyCallback(c))
	})

	t.Run("plaintext downgrade is rejected when encryptKey is set", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(plainEvent))
		c.Request.Header.Set("X-Lark-Request-Timestamp", nowTS)
		c.Request.Header.Set("X-Lark-Request-Nonce", "nonce-1")
		c.Request.Header.Set("X-Lark-Signature", sign(nowTS, "nonce-1", []byte(plainEvent)))
		require.Error(t, adapter.VerifyCallback(c))
	})

	t.Run("missing or invalid X-Lark-Signature is rejected", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encPayload)))
		require.Error(t, adapter.VerifyCallback(c))

		c2, _ := gin.CreateTestContext(httptest.NewRecorder())
		c2.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encPayload)))
		c2.Request.Header.Set("X-Lark-Request-Timestamp", nowTS)
		c2.Request.Header.Set("X-Lark-Request-Nonce", "nonce-1")
		c2.Request.Header.Set("X-Lark-Signature", "deadbeef")
		require.Error(t, adapter.VerifyCallback(c2))
	})

	t.Run("stale timestamp is rejected", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encPayload)))
		c.Request.Header.Set("X-Lark-Request-Timestamp", staleTS)
		c.Request.Header.Set("X-Lark-Request-Nonce", "nonce-1")
		c.Request.Header.Set("X-Lark-Signature", sign(staleTS, "nonce-1", encPayload))
		require.Error(t, adapter.VerifyCallback(c))
	})
}
