package mcp

import (
	"errors"
	"net/url"
	"os"
	"strings"
)

const oauthCallbackPath = "/api/v1/mcp-oauth/callback"

// ValidateRedirectURI checks the workspace-wide redirect. Only server
// configuration can determine the public address, including any proxy prefix.
func ValidateRedirectURI(raw string) (string, error) {
	return validateRedirectURI(raw, externalBaseURL())
}

func externalBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_EXTERNAL_URL")), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("FRONTEND_BASE_URL")), "/")
	}
	return base
}

func validateRedirectURI(raw, base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		strings.ContainsAny(base, "\\?#\r\n\t") || u.RawPath != "" {
		return "", errors.New("configure APP_EXTERNAL_URL to enable MCP OAuth")
	}
	if raw != base+oauthCallbackPath {
		return "", errors.New("redirect_uri must match the configured MCP callback")
	}
	return raw, nil
}

// PairOrigin is the only allowed origin for submitting a browser pairing code.
func PairOrigin() string {
	base := externalBaseURL()
	if _, err := validateRedirectURI(base+oauthCallbackPath, base); err != nil {
		return ""
	}
	u, _ := url.Parse(base)
	return u.Scheme + "://" + u.Host
}
