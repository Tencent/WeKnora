package cmdutil

import (
	"fmt"
	"net/url"
	"strings"
)

// NormalizeHost validates and canonicalizes a `--host` value. Trailing
// slashes are trimmed. Every failure path returns CodeInputInvalidArgument -
// a present-but-empty flag is treated as a bad value, not as a missing flag
// (cobra's required-flag layer is what catches the absent case).
//
// Rules:
//   - non-empty
//   - scheme is http or https
//   - URL parses
//   - u.Host is non-empty (rejects "http://" which url.Parse accepts)
//   - the path is not the API base: every SDK request already starts with
//     /api/v1, so a host ending in it requests /api/v1/api/v1/... and every
//     command fails with a 404 that names nothing. Copying the API base the
//     server prints is the usual way to get there.
func NormalizeHost(host string) (string, error) {
	host = strings.TrimRight(strings.TrimSpace(host), "/")
	if host == "" {
		return "", NewError(CodeInputInvalidArgument, "--host must not be empty")
	}
	if err := ValidateHTTPURL("--host", host); err != nil {
		return "", err
	}
	if err := CheckHostIsNotAPIBase("--host", host); err != nil {
		return "", err
	}
	return host, nil
}

// CheckHostIsNotAPIBase rejects a host whose path is the API base itself.
// Every SDK request is prefixed with /api/v1, so such a host requests
// /api/v1/api/v1/... and each command fails with a 404 that names nothing.
// label names the source of the value so environment callers get an error
// that points at the variable they set, not at a flag they never passed.
func CheckHostIsNotAPIBase(label, host string) error {
	parsed, err := url.Parse(host)
	if err != nil {
		return nil // malformed values are reported by the caller's own validation
	}
	if !strings.EqualFold(strings.TrimRight(parsed.Path, "/"), "/api/v1") {
		return nil
	}
	return &Error{
		Code:    CodeInputInvalidArgument,
		Message: fmt.Sprintf("%s %q includes the API base path /api/v1", label, host),
		Hint:    "pass the server origin instead (e.g. https://kb.example.com); the CLI appends /api/v1 itself",
	}
}

// ValidateHTTPURL applies the same http/https URL rules NormalizeHost uses,
// but parameterized by flagLabel so error messages name the caller's flag
// (e.g. "--host", "--from-url"). Returns CodeInputInvalidArgument on any
// failure. Empty `value` is not pre-checked here - callers that distinguish
// "missing" from "malformed" should test for empty before calling.
func ValidateHTTPURL(flagLabel, value string) error {
	u, err := url.Parse(value)
	if err != nil {
		return NewError(CodeInputInvalidArgument, fmt.Sprintf("%s %q is not a valid URL: %v", flagLabel, value, err))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return &Error{
			Code:    CodeInputInvalidArgument,
			Message: fmt.Sprintf("%s scheme must be http or https, got %q", flagLabel, u.Scheme),
			Hint:    "example: https://kb.example.com",
		}
	}
	if u.Host == "" {
		return NewError(CodeInputInvalidArgument, fmt.Sprintf("%s %q is missing the host portion", flagLabel, value))
	}
	return nil
}
