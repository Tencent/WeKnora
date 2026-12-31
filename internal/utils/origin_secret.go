package utils

import (
	"net/url"
	"strings"
)

// NormalizeOrigin extracts the canonical origin ("scheme://host[:port]" or
// lowercased "host[:port]" for scheme-less endpoints) from raw, removing
// default ports (80 for http, 443 for https) and path/query/fragment segments.
// Empty input returns "".
func NormalizeOrigin(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil || u.Hostname() == "" {
			return strings.ToLower(strings.TrimRight(trimmed, "/"))
		}
		scheme := strings.ToLower(u.Scheme)
		host := strings.ToLower(u.Hostname())
		port := u.Port()
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			port = ""
		}
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			host = "[" + host + "]"
		}
		if port != "" {
			return scheme + "://" + host + ":" + port
		}
		return scheme + "://" + host
	}

	// Scheme-less endpoint (e.g. "minio.internal:9000/bucket" or "oss-cn-hangzhou.aliyuncs.com").
	lower := strings.ToLower(strings.TrimRight(trimmed, "/"))
	if slash := strings.IndexByte(lower, '/'); slash >= 0 {
		lower = lower[:slash]
	}
	if q := strings.IndexByte(lower, '?'); q >= 0 {
		lower = lower[:q]
	}
	return lower
}

// SameOrigin reports whether prevRaw and nextRaw resolve to the same canonical
// origin. Used across credential-bearing resources (models, connectors, parser
// engines, storage backends, sandboxes) so changing a destination endpoint
// cannot silently reuse stored write-only secrets.
func SameOrigin(prevRaw, nextRaw string) bool {
	return NormalizeOrigin(prevRaw) == NormalizeOrigin(nextRaw)
}

// SameEndpoint reports whether prevRaw and nextRaw resolve to the same
// canonical origin AND normalized URL path (ignoring trailing slashes). Use
// this over SameOrigin when a secret should stay bound to a specific path on a
// shared host (for example a self-hosted parser mounted behind a reverse proxy).
func SameEndpoint(prevRaw, nextRaw string) bool {
	if !SameOrigin(prevRaw, nextRaw) {
		return false
	}
	return normalizeEndpointPath(prevRaw) == normalizeEndpointPath(nextRaw)
}

func normalizeEndpointPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if u, err := url.Parse(trimmed); err == nil {
			return strings.TrimRight(u.Path, "/")
		}
	}
	trimmed = strings.TrimRight(trimmed, "/")
	if q := strings.IndexByte(trimmed, '?'); q >= 0 {
		trimmed = trimmed[:q]
	}
	if slash := strings.IndexByte(trimmed, '/'); slash >= 0 {
		return strings.TrimRight(trimmed[slash:], "/")
	}
	return ""
}

// SameDestination reports whether an update keeps the same effective outbound
// destination. When both prevURL and nextURL are explicit, their normalized
// origins are compared; when either side omits an explicit URL (falling back to
// a provider default endpoint), both URLs must be empty and the providers must
// match.
func SameDestination(prevURL, prevProvider, nextURL, nextProvider string) bool {
	pURL := strings.TrimSpace(prevURL)
	nURL := strings.TrimSpace(nextURL)
	if pURL == "" || nURL == "" {
		if pURL != nURL {
			return false
		}
		pProv := strings.ToLower(strings.TrimSpace(prevProvider))
		nProv := strings.ToLower(strings.TrimSpace(nextProvider))
		if nProv != "" && pProv != "" && nProv != pProv {
			return false
		}
		return true
	}
	return SameOrigin(pURL, nURL)
}

// MergeOriginBoundSecret merges an incoming secret field against existing under
// origin-binding semantics:
//   - If sameDestination is true and isRedactedOrEmpty(incoming) holds,
//     existing is preserved.
//   - If sameDestination is false and isRedactedOrEmpty(incoming) holds, "" is
//     returned so stored secrets are never redirected to a new destination.
//   - If the caller supplied a concrete new secret, incoming is returned as-is.
func MergeOriginBoundSecret(
	sameDestination bool,
	incoming, existing string,
	isRedactedOrEmpty func(string) bool,
) string {
	if isRedactedOrEmpty == nil {
		isRedactedOrEmpty = func(s string) bool { return strings.TrimSpace(s) == "" }
	}
	if !isRedactedOrEmpty(incoming) {
		return incoming
	}
	if sameDestination {
		return existing
	}
	return ""
}
