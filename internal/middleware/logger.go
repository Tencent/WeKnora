package middleware

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	maxBodySize = 1024 * 10 // 最大记录10KB的body内容
	// bodyTruncatedMarker 是日志里跟在被截断的 body 后面的标记。
	bodyTruncatedMarker = "... [内容过长，已截断]"
)

// replayedBody 把日志窥探消费掉的字节还给 handler，让它读到的 body 与没有这层
// 中间件时完全一致；Close 仍然关闭原始 body，连接得以释放。
type replayedBody struct {
	io.Reader
	io.Closer
}

// loggerResponseBodyWriter 自定义ResponseWriter用于捕获响应内容（用于logger中间件）
type loggerResponseBodyWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

// Write 重写Write方法，同时写入buffer和原始writer。
// 限制buffer大小，避免SSE等流式响应导致内存无限增长。
// 这里只做字节上限，字符边界留到写日志时统一处理：按块回退会让被丢弃的字节
// 无法被后续写入补齐，同一份响应会因 Write 的切分方式不同而记录出不同内容。
func (r *loggerResponseBodyWriter) Write(b []byte) (int, error) {
	if room := maxBodySize + 1 - r.body.Len(); room > 0 {
		if len(b) <= room {
			r.body.Write(b)
		} else {
			r.body.Write(b[:room])
		}
	}
	return r.ResponseWriter.Write(b)
}

// sensitiveFieldRegex 匹配 JSON 中的敏感字段（不区分大小写，兼容 snake_case / camelCase / PascalCase）。
// 键名按后缀判定：以 secret / token / password / passwd / api_key / secret_key / private_key /
// secret_access_key 结尾的一律视为凭据，各连接器、解析器与对象存储后端自带的凭据键（bot_secret、
// api_token、app_password、app_secret、mineru_api_key、secret_access_key …）无需逐个登记；
// 复数计数字段（max_tokens、total_tokens）与非后缀键（api_key_id、api_key_header）不受影响。
// 后缀形态之外的键单独列出。
// $1 捕获原始字段名（包括两侧引号），保持日志中的字段名不变，仅将值替换为 "***"。
var sensitiveFieldRegex = regexp.MustCompile(
	`(?i)("(?:[^"]*(?:secret|token|password|passwd|` +
		`api[_-]?key|secret[_-]?key|private[_-]?key|secret[_-]?access[_-]?key)|` +
		`ticket|invite[_-]?code|pairing[_-]?link|authorization|authorization[_-]?url|authorization[_-]?attempt|` +
		`assertion|auth[_-]?headers)")\s*:\s*"[^"]*"`,
)

// dataURIRegex matches an inline data URI whose payload is base64. Request logs
// are capped at 10KB, and an image upload still fills that cap with file bytes.
var dataURIRegex = regexp.MustCompile(`(?i)\bdata:[^\s"'<>]{0,128};base64,[A-Za-z0-9+/=\r\n]*`)

// sanitizeBody 清理敏感信息，并把 data URI 的 base64 载荷换成长度标记。
func sanitizeBody(body string) string {
	redacted := dataURIRegex.ReplaceAllStringFunc(body, redactDataURI)
	return sensitiveFieldRegex.ReplaceAllString(redacted, `$1:"***"`)
}

func redactDataURI(match string) string {
	marker := ";base64,"
	idx := strings.Index(strings.ToLower(match), marker)
	if idx < 0 {
		return "data:[redacted]"
	}
	payloadLen := len(match) - idx - len(marker)
	return fmt.Sprintf("%s;base64,[redacted %d chars]", match[:idx], payloadLen)
}

var sensitiveQueryFields = map[string]struct{}{
	"access_token":          {},
	"authorization_attempt": {},
	"code":                  {},
	// hub.verify_token is the shared secret of the Meta (WhatsApp) webhook
	// handshake; it arrives as a query parameter on the callback GET.
	"hub.verify_token": {},
	"hub_verify_token": {},
	"id_token":         {},
	"refresh_token":    {},
	"state":            {},
	// ticket is the sandbox terminal's WebSocket handshake credential. A
	// browser cannot set Authorization on an upgrade, so it travels in the
	// query string; anyone holding it for its 2-minute TTL can open a shell
	// in the session's sandbox, which is why it must never reach a log line.
	"ticket": {},
	"token":  {},
}

// sanitizeQuery prevents OAuth authorization codes, CSRF/attempt state, and
// handshake credentials from being copied into access logs. Parsing the query
// also covers repeated and percent-encoded parameters without relying on
// fragile string replacement.
func sanitizeQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "[invalid query omitted]"
	}
	for key := range values {
		if _, sensitive := sensitiveQueryFields[strings.ToLower(key)]; sensitive {
			values[key] = []string{"***"}
		}
	}
	return values.Encode()
}

// readRequestBody 读取请求体（限制大小用于日志，但把剩余字节原样交还后续handler）
func readRequestBody(c *gin.Context) string {
	if c.Request.Body == nil {
		return ""
	}

	// 检查Content-Type，只记录JSON类型
	contentType := c.GetHeader("Content-Type")
	if !strings.Contains(contentType, "application/json") &&
		!strings.Contains(contentType, "application/x-www-form-urlencoded") &&
		!strings.Contains(contentType, "text/") {
		return "[非文本类型，已跳过]"
	}

	// 重置request body：把已窥探的前缀接回未读取的剩余部分，handler 仍能读到完整
	// 数据，但中间件自身只驻留日志需要的那点字节。
	//
	// 这里原本是无上限的 io.ReadAll(c.Request.Body)。Logger 注册在 Auth 之前
	// （router.go NewRouter），因此对所有请求执行，而任何路由的
	// http.MaxBytesReader（limitJSONBody / limitUploadBody / browserskill 的 4 KiB
	// 授权接口）都是在 handler 里才装上的：body 早已被整体读进内存，那些 cap 只剩
	// 报错的意义，没有限住内存的作用。没有 cap 的路由（对话、检索、IM webhook、
	// MCP 端点）则连上限都不存在。
	bodyBytes, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBodySize+1))
	originalBody := c.Request.Body
	c.Request.Body = &replayedBody{
		Reader: io.MultiReader(bytes.NewReader(bodyBytes), originalBody),
		Closer: originalBody,
	}
	if err != nil {
		return "[读取请求体失败]"
	}

	// 用于日志的body（限制大小，且不把多字节字符切一半）
	truncated := len(bodyBytes) > maxBodySize
	bodyStr := common.TruncateUTF8Bytes(string(bodyBytes), maxBodySize)
	if truncated {
		bodyStr += bodyTruncatedMarker
	}

	return sanitizeBody(bodyStr)
}

// RequestID middleware adds a unique request ID to the context
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get request ID from header or generate a new one
		requestID := c.GetHeader("X-Request-ID")
		if requestID == "" {
			requestID = uuid.New().String()
		}
		safeRequestID := secutils.SanitizeForLog(requestID)
		// Set request ID in header
		c.Header("X-Request-ID", requestID)

		// Set request ID in context
		c.Set(types.RequestIDContextKey.String(), requestID)

		// Set logger in context
		requestLogger := logger.GetLogger(c)
		requestLogger = requestLogger.WithField("request_id", safeRequestID)
		c.Set(types.LoggerContextKey.String(), requestLogger)

		// Set request ID in the global context for logging
		c.Request = c.Request.WithContext(
			context.WithValue(
				context.WithValue(c.Request.Context(), types.RequestIDContextKey, requestID),
				types.LoggerContextKey, requestLogger,
			),
		)

		c.Next()
	}
}

func metadataOnlyPath(path string) bool {
	path = strings.TrimRight(path, "/")
	for _, base := range []string{
		"/api/v1/embed", "/api/v1/embed-channels", "/api/v1/organizations", "/api/v1/mcp-oauth",
	} {
		if path == base || strings.HasPrefix(path, base+"/") {
			return true
		}
	}
	return strings.HasPrefix(path, "/api/v1/agents/") && strings.HasSuffix(path, "/embed-channels")
}

// skipsBodyLogging reports routes whose bodies carry credentials, page
// content or screenshots. Their access metadata is still logged; their
// bodies are never read or buffered. sanitizeBody is no substitute: it only
// knows fixed key names, and a value containing \" ends its match early.
func skipsBodyLogging(path string) bool {
	if metadataOnlyPath(path) {
		return true
	}
	return strings.HasPrefix(path, "/api/v1/local-browser/") ||
		path == "/api/v1/me/browser" || strings.HasSuffix(path, "/local-browser") ||
		strings.HasPrefix(path, "/api/v1/agent/secure-forms/") ||
		path == "/api/v1/me/credential-vault" || strings.HasPrefix(path, "/api/v1/me/credential-vault/") ||
		path == "/api/v1/im-channels" || strings.HasPrefix(path, "/api/v1/im-channels/") ||
		(strings.HasPrefix(path, "/api/v1/agents/") && strings.HasSuffix(path, "/im-channels")) ||
		strings.HasPrefix(path, "/api/v1/wechat/") ||
		(strings.HasPrefix(path, "/api/v1/sessions/") &&
			(strings.Contains(path, "/secrets/") || strings.HasSuffix(path, "/secrets")))
}

// Logger middleware logs request details with request ID, input and output
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		raw := c.Request.URL.RawQuery

		isWikiStats := strings.HasPrefix(path, "/api/v1/knowledgebase/") && strings.HasSuffix(path, "/wiki/stats")
		if strings.HasPrefix(path, "/assets/") || isWikiStats {
			c.Next()
			return
		}

		metadataOnly := metadataOnlyPath(path) || metadataOnlyPath(c.FullPath())
		skipBody := metadataOnly || skipsBodyLogging(path)
		// 读取请求体（在Next之前读取，因为Next会消费body）
		var requestBody string
		if !skipBody && (c.Request.Method == "POST" || c.Request.Method == "PUT" || c.Request.Method == "PATCH") {
			requestBody = readRequestBody(c)
		}

		// 创建响应体捕获器
		responseBody := &bytes.Buffer{}
		responseWriter := &loggerResponseBodyWriter{
			ResponseWriter: c.Writer,
			body:           responseBody,
		}
		if !skipBody {
			c.Writer = responseWriter
		}

		// Process request
		c.Next()

		// Get request ID from context
		requestID, exists := c.Get(types.RequestIDContextKey.String())
		requestIDStr := "unknown"
		if exists {
			if idStr, ok := requestID.(string); ok && idStr != "" {
				requestIDStr = idStr
			}
		}
		safeRequestID := secutils.SanitizeForLog(requestIDStr)

		// Calculate latency
		latency := time.Since(start)

		// Get client IP and status code
		clientIP := c.ClientIP()
		statusCode := c.Writer.Status()
		method := c.Request.Method

		if metadataOnly {
			path = c.FullPath()
		} else if raw != "" {
			path = path + "?" + sanitizeQuery(raw)
		}

		// 读取响应体
		responseBodyStr := ""
		if responseBody.Len() > 0 {
			contentType := c.Writer.Header().Get("Content-Type")
			if strings.Contains(contentType, "text/event-stream") {
				responseBodyStr = "[SSE流式响应，已跳过]"
			} else if strings.Contains(contentType, "application/json") ||
				strings.Contains(contentType, "text/") {
				bodyBytes := responseBody.Bytes()
				if len(bodyBytes) > maxBodySize {
					responseBodyStr = common.TruncateUTF8Bytes(string(bodyBytes), maxBodySize) + bodyTruncatedMarker
				} else {
					responseBodyStr = string(bodyBytes)
				}
				responseBodyStr = sanitizeBody(responseBodyStr)
			} else {
				responseBodyStr = "[非文本类型，已跳过]"
			}
		}

		// 构建日志消息
		logMsg := logger.GetLogger(c)
		logMsg = logMsg.WithFields(map[string]interface{}{
			"request_id":  safeRequestID,
			"method":      method,
			"path":        secutils.SanitizeForLog(path),
			"status_code": statusCode,
			"size":        c.Writer.Size(),
			"latency":     latency.String(),
			"client_ip":   secutils.SanitizeForLog(clientIP),
		})

		// 添加请求体（如果有）
		if requestBody != "" {
			logMsg = logMsg.WithField("request_body", secutils.SanitizeForLog(requestBody))
		}

		// 添加响应体（如果有）
		if responseBodyStr != "" {
			logMsg = logMsg.WithField("response_body", secutils.SanitizeForLog(responseBodyStr))
		}
		if last := c.Errors.Last(); !metadataOnly && last != nil && last.Err != nil {
			logMsg = logMsg.WithField("error", secutils.SanitizeForLog(last.Err.Error()))
		}
		switch {
		case statusCode >= 500:
			logMsg.Error()
		case statusCode >= 400:
			logMsg.Warn()
		default:
			logMsg.Info()
		}
	}
}
