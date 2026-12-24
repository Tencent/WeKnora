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
//   - the path does not end in /api/v1, which the SDK appends itself
func NormalizeHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", NewError(CodeInputInvalidArgument, "--host must not be empty")
	}
	if err := ValidateHTTPURL("--host", host); err != nil {
		return "", err
	}
	if err := checkHostIsNotAPIBase("--host", host); err != nil {
		return "", err
	}
	return strings.TrimRight(host, "/"), nil
}

func checkHostIsNotAPIBase(label, host string) error {
	parsed, err := url.Parse(host)
	if err != nil {
		return nil // malformed values are reported by the caller's own validation
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimRight(parsed.Path, "/")), "/api/v1") {
		return nil
	}
	return &Error{
		Code:    CodeInputInvalidArgument,
		Message: fmt.Sprintf("%s %q includes the API base path /api/v1", label, host),
		Hint:    "pass the server origin or deployment subpath without /api/v1; the CLI appends /api/v1 itself",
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
