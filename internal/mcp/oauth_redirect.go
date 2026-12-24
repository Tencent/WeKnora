package mcp

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// oauthCallbackPath is the backend callback every MCP OAuth client this server
// registers must point at. The authorization server delivers the code here, so
// any other destination is a different (attacker-chosen) delivery address.
const oauthCallbackPath = "/api/v1/mcp-oauth/callback"

// RedirectContext carries the request facts a redirect_uri may be checked
// against. Origin is the browser's Origin header; a Referer is deliberately
// not used because it is attacker-controllable and adds no trust.
type RedirectContext struct {
	Origin string
	// Validated marks a redirect the caller already checked with a real
	// request context. The manager cannot see Origin headers, so it only
	// re-checks the callback path for such values; without the flag it also
	// needs APP_EXTERNAL_URL (or an Origin) to anchor the host.
	Validated bool
}

// ValidateRedirectURI accepts only the callback this deployment actually owns:
// an absolute http(s) URL without credentials, query or fragment, whose scheme
// and host are the deployment's own and whose path is the MCP OAuth callback,
// optionally behind a reverse-proxy prefix.
//
// Trust anchors, strongest first:
//  1. APP_EXTERNAL_URL, when set: the only host allowed.
//  2. The request Origin otherwise. This mirrors how the SPA derives the
//     callback (window.location.origin + API base), so sub-path deployments
//     work without extra configuration.
//
// The check matters because the dynamic client registration is stored once per
// (tenant, service) and reused by every later authorization of that service:
// one caller must not be able to point the shared registration at a host it
// controls.
func ValidateRedirectURI(raw string, req RedirectContext) (string, error) {
	// Validate the value exactly as received: trimming first would silently
	// drop a trailing CR/LF, which is precisely the shape an injected header
	// takes.
	//
	// A control character must never reach the authorization request (header or
	// query), and backslashes have no place in a URL — some parsers translate
	// them to slashes, which would silently move the callback path.
	if strings.ContainsRune(raw, '\\') || strings.IndexFunc(raw, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) >= 0 {
		return "", fmt.Errorf("redirect_uri contains invalid characters")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("redirect_uri is required")
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil ||
		u.Fragment != "" || u.RawQuery != "" || u.Opaque != "" {
		return "", fmt.Errorf("redirect_uri must be an absolute URL without credentials, query or fragment")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("redirect_uri must use http or https")
	}

	// A caller that already checked the host checked it against the same
	// request; the manager re-asserts only the path, which every registration
	// must address.
	if req.Validated {
		if !uriIsCallbackPath(u) {
			return "", fmt.Errorf("redirect_uri must point at %s", oauthCallbackPath)
		}
		return u.String(), nil
	}

	anchor, err := redirectAnchor(req)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(u.Scheme, anchor.Scheme) || !strings.EqualFold(u.Host, anchor.Host) {
		return "", fmt.Errorf("redirect_uri host is not this deployment")
	}
	if !uriIsCallbackPath(u) {
		return "", fmt.Errorf("redirect_uri must point at %s", oauthCallbackPath)
	}
	return u.String(), nil
}

// registrationRedirectOwned reports whether a stored registration points at
// this server's own callback. Only the completion handler can consume a code,
// so a registration aimed anywhere else is not a callback any flow of this
// deployment can finish. An empty value means the row predates redirect
// tracking and is left to be filled in by the next registration.
func registrationRedirectOwned(stored string) bool {
	stored = strings.TrimSpace(stored)
	if stored == "" {
		return true
	}
	u, err := url.Parse(stored)
	if err != nil || u.Host == "" {
		return false
	}
	return uriIsCallbackPath(u)
}

// uriIsCallbackPath reports whether the parsed URL addresses the MCP OAuth
// callback, allowing a reverse-proxy prefix in front of it.
func uriIsCallbackPath(u *url.URL) bool {
	path := strings.TrimSuffix(u.Path, "/")
	return path == oauthCallbackPath || strings.HasSuffix(path, oauthCallbackPath)
}

// redirectAnchor picks the deployment origin redirect_uri is checked against.
func redirectAnchor(req RedirectContext) (*url.URL, error) {
	if external := strings.TrimSpace(os.Getenv("APP_EXTERNAL_URL")); external != "" {
		anchor, err := url.Parse(external)
		if err != nil || anchor.Host == "" || (anchor.Scheme != "https" && anchor.Scheme != "http") {
			return nil, fmt.Errorf("APP_EXTERNAL_URL is not a usable absolute URL")
		}
		return &url.URL{Scheme: anchor.Scheme, Host: anchor.Host}, nil
	}
	origin := strings.TrimSpace(req.Origin)
	if origin == "" {
		return nil, fmt.Errorf("cannot verify redirect_uri: set APP_EXTERNAL_URL or send an Origin header")
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, fmt.Errorf("cannot verify redirect_uri: invalid Origin header")
	}
	return &url.URL{Scheme: parsed.Scheme, Host: parsed.Host}, nil
}
