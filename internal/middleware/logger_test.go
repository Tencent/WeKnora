package middleware

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSanitizeBody(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "browser device credentials",
			in: `{"pairing_link":"wss://example.com/#secret",` +
				`"next_token":"new-secret","deviceToken":"device-secret"}`,
			want: `{"pairing_link":"***","next_token":"***","deviceToken":"***"}`,
		},
		{
			name: "camelCase apiKey",
			in:   `{"modelName":"gpt-5.2","apiKey":"sk-secret-123","provider":"azure_openai"}`,
			want: `{"modelName":"gpt-5.2","apiKey":"***","provider":"azure_openai"}`,
		},
		{
			name: "snake_case api_key",
			in:   `{"api_key":"sk-secret-123"}`,
			want: `{"api_key":"***"}`,
		},
		{
			name: "PascalCase APIKey",
			in:   `{"APIKey":"sk-secret-123"}`,
			want: `{"APIKey":"***"}`,
		},
		{
			name: "secretKey camelCase",
			in:   `{"secretKey":"abc","accessKeyId":"id"}`,
			want: `{"secretKey":"***","accessKeyId":"id"}`,
		},
		{
			name: "refreshToken / accessToken camelCase",
			in:   `{"refreshToken":"rt","accessToken":"at"}`,
			want: `{"refreshToken":"***","accessToken":"***"}`,
		},
		{
			name: "password and token preserved as masked",
			in:   `{"password":"p","token":"t"}`,
			want: `{"password":"***","token":"***"}`,
		},
		{
			name: "IM channel app secret and webhook verify token",
			in:   `{"credentials":{"phone_number_id":"123","app_secret":"abc","verify_token":"vt"}}`,
			want: `{"credentials":{"phone_number_id":"123","app_secret":"***","verify_token":"***"}}`,
		},
		{
			name: "sandbox terminal handshake ticket in JSON body",
			in:   `{"success":true,"data":{"ticket":"eyJhbGciOiJIUzI1NiJ9.payload.signature","expires_in":120}}`,
			want: `{"success":true,"data":{"ticket":"***","expires_in":120}}`,
		},
		{
			name: "snake_case new_password and old_password",
			in:   `{"email":"alice@example.com","new_password":"FreshPass9","old_password":"OldPass9"}`,
			want: `{"email":"alice@example.com","new_password":"***","old_password":"***"}`,
		},
		{
			name: "extra whitespace around colon",
			in:   `{"apiKey"  :   "leak"}`,
			want: `{"apiKey":"***"}`,
		},
		{
			name: "MCP OAuth JWT bearer assertion",
			in:   `{"assertion":"eyJhbGciOiJFUzI1NiJ9.payload.signature","redirect_uri":"https://example.com/cb"}`,
			want: `{"assertion":"***","redirect_uri":"https://example.com/cb"}`,
		},
		{
			name: "non sensitive fields untouched",
			in:   `{"baseUrl":"https://example.com","modelName":"gpt"}`,
			want: `{"baseUrl":"https://example.com","modelName":"gpt"}`,
		},
		{
			name: "OAuth authorization response fields",
			in:   `{"authorization_url":"https://idp.example/authorize?state=secret","authorization_attempt":"secret-state"}`,
			want: `{"authorization_url":"***","authorization_attempt":"***"}`,
		},
		{
			name: "datasource connector credentials (WeCom Drive)",
			in:   `{"type":"wecom_drive","credentials":{"bot_id":"1111112","bot_secret":"dummy-secret"}}`,
			want: `{"type":"wecom_drive","credentials":{"bot_id":"1111112","bot_secret":"***"}}`,
		},
		{
			name: "datasource connector credentials (Seafile / Nextcloud)",
			in: `{"credentials":{"base_url":"http://127.0.0.1:9","api_token":"SF-TOKEN-LITERAL-123",` +
				`"app_password":"NC-APP-PW-LITERAL-123"}}`,
			want: `{"credentials":{"base_url":"http://127.0.0.1:9","api_token":"***","app_password":"***"}}`,
		},
		{
			name: "connector credentials in camelCase",
			in:   `{"botSecret":"bs","appSecret":"as","apiToken":"at"}`,
			want: `{"botSecret":"***","appSecret":"***","apiToken":"***"}`,
		},
		{
			name: "RSS auth_headers (newline-separated header lines)",
			in:   `{"credentials":{"auth_headers":"Authorization: Bearer abc\nX-Api-Key: xyz"}}`,
			want: `{"credentials":{"auth_headers":"***"}}`,
		},
		{
			name: "prefixed parser and storage backend keys",
			in: `{"mineru_api_key":"mk-1","mineru_server_api_key":"mk-2",` +
				`"secret_access_key":"sak-3","ssh_private_key":"-----BEGIN"}`,
			want: `{"mineru_api_key":"***","mineru_server_api_key":"***",` +
				`"secret_access_key":"***","ssh_private_key":"***"}`,
		},
		{
			name: "explicit list keys that have no credential suffix",
			in:   `{"authorization":"Bearer x","private_key":"-----BEGIN","ticket":"t"}`,
			want: `{"authorization":"***","private_key":"***","ticket":"***"}`,
		},
		{
			// String values keep the key match under test: a number would never
			// match the value pattern regardless of how the key is classified.
			name: "plural token counters and non-secret secret/token compounds are untouched",
			in: `{"max_tokens":"4096","total_tokens":"12","token_count":"3",` +
				`"password_policy":"8+ chars","secret_name":"prod",` +
				`"api_key_id":"kid-1","api_key_header":"X-API-Key"}`,
			want: `{"max_tokens":"4096","total_tokens":"12","token_count":"3",` +
				`"password_policy":"8+ chars","secret_name":"prod",` +
				`"api_key_id":"kid-1","api_key_header":"X-API-Key"}`,
		},
		{
			// GET /api/v1/models/:id reports credential state this way. The
			// value is an object, not a string, so nothing is masked.
			name: "credential status objects in a model response are untouched",
			in:   `{"credentials":{"api_key":{"configured":false},"app_secret":{"configured":true}}}`,
			want: `{"credentials":{"api_key":{"configured":false},"app_secret":{"configured":true}}}`,
		},
		{
			name: "inline image data URI",
			in:   `{"query":"see chart","image":"data:image/png;base64,` + strings.Repeat("A", 80) + `"}`,
			want: `{"query":"see chart","image":"data:image/png;base64,[redacted 80 chars]"}`,
		},
		{
			name: "data URI inside a secret field is still masked",
			in:   `{"apiKey":"data:image/png;base64,AAAA"}`,
			want: `{"apiKey":"***"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeBody(tc.in)
			if got != tc.want {
				t.Errorf("sanitizeBody(%q)\n got: %s\nwant: %s", tc.in, got, tc.want)
			}
		})
	}
}

// The logging middleware is registered ahead of Auth and of every route
// handler, so whatever it buffers is buffered before a route's own body cap can
// refuse the request. These tests pin both halves of that: the middleware stays
// inside its own log budget, and the handler still reads every byte.

// countingBody records how many bytes a reader actually pulled, so a test can
// tell "the middleware peeked" from "the middleware slurped the request".
type countingBody struct {
	io.Reader
	read int
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	return n, err
}

func (b *countingBody) Close() error { return nil }

// newJSONContext returns a context whose body is a countingBody, plus that
// counter, so a test can observe how much the middleware consumed.
func newJSONContext(t *testing.T, path, body string) (*gin.Context, *countingBody) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	counter := &countingBody{Reader: strings.NewReader(body)}
	c.Request.Body = counter
	c.Request.ContentLength = int64(len(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, counter
}

func TestReadRequestBodyKeepsShortBodyIntact(t *testing.T) {
	payload := `{"query":"refund policy","apiKey":"sk-secret"}`

	c, _ := newJSONContext(t, "/api/v1/knowledge-search", payload)
	got := readRequestBody(c)

	want := `{"query":"refund policy","apiKey":"***"}`
	if got != want {
		t.Fatalf("readRequestBody() = %q, want %q", got, want)
	}
	rest, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("handler read: %v", err)
	}
	if string(rest) != payload {
		t.Fatalf("handler saw %q, want the untouched body %q", rest, payload)
	}
}

// The datasource routes log their bodies, and each connector names its own
// credential keys inside "credentials". The three bodies below are what the
// access log used to copy through in plaintext (v0.9.3); the values are the
// dummy literals from that reproduction.
func TestReadRequestBodyRedactsConnectorCredentials(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		leak    string
	}{
		{
			name:    "WeCom Drive bot_secret",
			payload: `{"type":"wecom_drive","credentials":{"bot_id":"1","bot_secret":"WECOM-SECRET-LITERAL-123"}}`,
			leak:    "WECOM-SECRET-LITERAL-123",
		},
		{
			name: "Seafile api_token",
			payload: `{"type":"seafile","credentials":{"base_url":"http://127.0.0.1:9",` +
				`"api_token":"SF-TOKEN-LITERAL-123"}}`,
			leak: "SF-TOKEN-LITERAL-123",
		},
		{
			name: "Nextcloud app_password",
			payload: `{"type":"nextcloud","credentials":{"base_url":"http://127.0.0.1:9","username":"u",` +
				`"app_password":"NC-APP-PW-LITERAL-123"}}`,
			leak: "NC-APP-PW-LITERAL-123",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newJSONContext(t, "/api/v1/datasource/validate-credentials", tc.payload)
			got := readRequestBody(c)

			if strings.Contains(got, tc.leak) {
				t.Fatalf("access log body still carries the credential: %q", got)
			}
			if !strings.Contains(got, `"credentials":{`) || !strings.Contains(got, `"***"`) {
				t.Fatalf("readRequestBody() = %q, want the structure kept with the value masked", got)
			}
			rest, err := io.ReadAll(c.Request.Body)
			if err != nil {
				t.Fatalf("handler read: %v", err)
			}
			if string(rest) != tc.payload {
				t.Fatalf("handler saw %q, want the untouched body %q", rest, tc.payload)
			}
		})
	}
}

// A request larger than the log budget must cost the middleware no more than the
// log budget (plus one byte, to tell "exactly at the limit" from "over it").
func TestReadRequestBodyStaysInsideItsLogBudget(t *testing.T) {
	payload := strings.Repeat("a", maxBodySize*8)

	c, counter := newJSONContext(t, "/api/v1/knowledge-search", payload)
	got := readRequestBody(c)

	if budget := maxBodySize + 1; counter.read > budget {
		t.Fatalf("middleware read %d bytes of a %d byte request, want at most %d",
			counter.read, len(payload), budget)
	}
	if want := maxBodySize + len(bodyTruncatedMarker); len(got) != want {
		t.Fatalf("logged body is %d bytes, want %d (%d logged + %q)",
			len(got), want, maxBodySize, bodyTruncatedMarker)
	}
	if !strings.HasSuffix(got, bodyTruncatedMarker) {
		t.Fatalf("logged body %q does not end with the truncation marker", got)
	}
	rest, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("handler read: %v", err)
	}
	if len(rest) != len(payload) {
		t.Fatalf("handler saw %d bytes, want all %d of the request", len(rest), len(payload))
	}
}

// The peek must not become a cap the handler inherits: the route's own
// http.MaxBytesReader still sees the whole request and still decides.
func TestReadRequestBodyLeavesRouteBodyCapDeciding(t *testing.T) {
	const routeCap = 64 << 10
	payload := strings.Repeat("x", routeCap*2)

	c, _ := newJSONContext(t, "/api/v1/skills/catalog", payload)
	readRequestBody(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, routeCap)

	_, err := io.ReadAll(c.Request.Body)
	var tooLarge *http.MaxBytesError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("MaxBytesReader error = %v, want *http.MaxBytesError", err)
	}
}

func TestReadRequestBodyRedactsDataURI(t *testing.T) {
	payload := `{"image":"data:image/png;base64,` + strings.Repeat("A", maxBodySize) + `"}`

	c, _ := newJSONContext(t, "/api/v1/knowledge-search", payload)
	got := readRequestBody(c)

	if strings.Contains(got, strings.Repeat("A", 32)) {
		t.Fatalf("logged body still contains the base64 payload")
	}
	if !strings.Contains(got, "data:image/png;base64,[redacted ") {
		t.Fatalf("readRequestBody() = %q, want a redacted data URI", got)
	}
	rest, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("handler read: %v", err)
	}
	if string(rest) != payload {
		t.Fatalf("handler saw a redacted body; the request itself must stay intact")
	}
}

func TestReadRequestBodySkipsNonTextBodies(t *testing.T) {
	payload := "--x\r\nContent-Disposition: form-data; name=\"file\"\r\n\r\nbody\r\n--x--\r\n"

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/file", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=x")

	if got := readRequestBody(c); got != "[非文本类型，已跳过]" {
		t.Fatalf("readRequestBody() = %q, want the non-text marker", got)
	}
	rest, err := io.ReadAll(c.Request.Body)
	if err != nil || string(rest) != payload {
		t.Fatalf("non-text body was disturbed: %q (%v)", rest, err)
	}
}

func TestSanitizeQuery(t *testing.T) {
	got := sanitizeQuery("code=secret-code&state=secret-state&next=%2Fsettings&state=second")
	want := "code=%2A%2A%2A&next=%2Fsettings&state=%2A%2A%2A"
	if got != want {
		t.Fatalf("sanitizeQuery() = %q, want %q", got, want)
	}
}

// The sandbox terminal presents its handshake credential as a query parameter
// because a browser WebSocket upgrade cannot carry Authorization. Holding that
// value for its TTL is enough to open a shell in the session's sandbox, so the
// redaction is a security boundary, not cosmetics.
func TestSanitizeQueryRedactsTerminalTicket(t *testing.T) {
	got := sanitizeQuery("ticket=eyJhbGciOiJIUzI1NiJ9.payload.signature&provision=1&cols=120")
	want := "cols=120&provision=1&ticket=%2A%2A%2A"
	if got != want {
		t.Fatalf("sanitizeQuery() = %q, want %q", got, want)
	}
	if strings.Contains(got, "signature") {
		t.Fatalf("sanitizeQuery() leaked the ticket: %q", got)
	}
}

func TestSanitizeQueryRedactsWebhookVerifyToken(t *testing.T) {
	got := sanitizeQuery("hub.challenge=893265048&hub.mode=subscribe&hub.verify_token=shared-secret")
	want := "hub.challenge=893265048&hub.mode=subscribe&hub.verify_token=%2A%2A%2A"
	if got != want {
		t.Fatalf("sanitizeQuery() = %q, want %q", got, want)
	}
}

func TestSkipsBodyLoggingForSecretRoutes(t *testing.T) {
	for _, p := range []string{
		"/api/v1/agent/secure-forms/p1",
		"/api/v1/me/credential-vault",
		"/api/v1/me/credential-vault/abc",
		"/api/v1/local-browser/x",
		"/api/v1/me/browser",
		"/api/v1/agents/agent-1/embed-channels",
		"/api/v1/embed-channels/ch-1",
		"/api/v1/embed-channels/ch-1/rotate-token",
		"/api/v1/embed/ch-1/session-token",
		"/api/v1/organizations/org-1/invite-code",
		"/api/v1/im-channels",
		"/api/v1/im-channels/ch-1",
		"/api/v1/im-channels/ch-1/toggle",
		"/api/v1/agents/agent-1/im-channels",
		"/api/v1/wechat/qrcode/status",
		"/api/v1/sessions/s-1/secrets/scope_token",
		"/api/v1/sessions/s-1/secrets",
	} {
		if !skipsBodyLogging(p) {
			t.Errorf("%s must not have its body logged", p)
		}
	}
	for _, p := range []string{"/api/v1/agent/prompts/p1", "/api/v1/me/env-vars", "/api/v1/sessions/s-1"} {
		if skipsBodyLogging(p) {
			t.Errorf("%s keeps its body log", p)
		}
	}
}

func TestAccessLogOmitsCredentialsAndErrorDetails(t *testing.T) {
	var out bytes.Buffer
	l := logger.GetLogger(t.Context()).Logger
	old := l.Out
	l.SetOutput(&out)
	t.Cleanup(func() { l.SetOutput(old) })
	r := gin.New()
	r.Use(Logger())
	for _, route := range []string{
		"/api/v1/mcp-oauth/pair",
		"/api/v1/mcp-oauth/callback",
		"/api/v1/agents/:id/embed-channels",
		"/api/v1/embed-channels/:id",
		"/api/v1/embed/:id/session-token",
		"/api/v1/organizations/preview/:id",
	} {
		r.Any(route, func(c *gin.Context) {
			_, buffered := c.Writer.(*loggerResponseBodyWriter)
			require.False(t, buffered)
			_ = c.Error(errors.New("private-error"))
			c.JSON(400, gin.H{"publish_token": "private-response", "error": "private-answer"})
		})
		for _, method := range []string{"GET", "POST"} {
			out.Reset()
			path := strings.ReplaceAll(route, ":id", "private-id") + "?ticket=private-ticket&code=private-code"
			w := httptest.NewRecorder()
			req := httptest.NewRequest(method, path, strings.NewReader("code=private-form"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.ServeHTTP(w, req)
			require.Contains(t, w.Body.String(), "private-response")
			require.Contains(t, out.String(), route)
			require.NotContains(t, out.String(), "private-")
		}
	}
}
