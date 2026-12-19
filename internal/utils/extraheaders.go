package utils

import (
	"net/http"
	"strings"
)

// reservedHeaderKeys 列出不允许被用户自定义头覆盖的关键请求头。
// 这些头由各 provider 的签名、鉴权或 SSE 流程控制，覆盖后可能直接导致调用失败。
var reservedHeaderKeys = map[string]struct{}{
	"authorization":     {},
	"api-key":           {},
	"x-api-key":         {},
	"x-goog-api-key":    {},
	"content-type":      {},
	"content-length":    {},
	"accept-encoding":   {},
	"host":              {},
	"connection":        {},
	"transfer-encoding": {},
}

// credentialHeaderKeys 是由 APIKey 填充的鉴权头。自定义头只有在对应头尚未
// 被鉴权流程写入时才能补位，避免用户配置的 Authorization 在 APIKey 为空时
// 被直接丢弃（模型只配置自定义鉴权头的场景）。
var credentialHeaderKeys = map[string]struct{}{
	"authorization":  {},
	"api-key":        {},
	"x-api-key":      {},
	"x-goog-api-key": {},
}

// IsReservedHeader 判断某个 header key 是否为保留 header，保留 header 不允许被自定义头覆盖。
func IsReservedHeader(key string) bool {
	_, ok := reservedHeaderKeys[strings.ToLower(strings.TrimSpace(key))]
	return ok
}

// ApplyCustomHeaders 将用户自定义的 header 写入 http.Request。
// 保留 header（Authorization、api-key、Content-Type 等）会被跳过以避免破坏
// 鉴权/签名；例外是尚未由鉴权流程设置的鉴权头，此时允许自定义头补位，让只
// 配置了自定义 Authorization 的模型也能正常调用。其它 header 会直接覆盖同名
// 条目，允许用户替换默认值（例如 Accept）。
func ApplyCustomHeaders(req *http.Request, headers map[string]string) {
	if req == nil || len(headers) == 0 {
		return
	}
	for k, v := range headers {
		name := strings.TrimSpace(k)
		if name == "" {
			continue
		}
		lower := strings.ToLower(name)
		if IsReservedHeader(lower) {
			_, credential := credentialHeaderKeys[lower]
			if !credential || req.Header.Get(name) != "" {
				continue
			}
		}
		req.Header.Set(name, v)
	}
}
