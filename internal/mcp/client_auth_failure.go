package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

var errUpstreamCredentialsRejected = errors.New("MCP server rejected credentials or denied access")

// ConnectionAuthFailure describes recognized authentication failures with
// messages safe to return to callers. The OAuth flag is true only when the
// caller can take action by starting an OAuth authorization.
func ConnectionAuthFailure(err error) (message string, oauthRequired bool) {
	var oauth *OAuthRequiredError
	var reauth *OAuthReauthorizationRequiredError
	switch {
	case errors.As(err, &oauth):
		return "This MCP server requires OAuth authorization. Switch the auth method to OAuth 2.0 and authorize.", true
	case errors.As(err, &reauth):
		return "Authorize this MCP service and try again.", true
	case errors.Is(err, errUpstreamCredentialsRejected), isBareMCPUnauthorized(err):
		return "The MCP server rejected the request. Check the configured credentials and permissions.", false
	default:
		return "", false
	}
}

// credentialResponseTransport recognizes auth errors that Streamable HTTP
// would otherwise turn into a legacy SSE hint on initialize. It leaves 401
// responses to the SDK so protected-resource metadata is still recognized.
type credentialResponseTransport struct {
	base http.RoundTripper
}

func (t credentialResponseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusForbidden ||
		(resp.StatusCode == http.StatusBadRequest && hasInvalidTokenError(resp)) {
		_ = resp.Body.Close()
		return nil, errUpstreamCredentialsRejected
	}
	return resp, nil
}

type bufferedMCPResponseBody struct {
	*bufio.Reader
	io.Closer
}

func hasInvalidTokenError(resp *http.Response) bool {
	const maxErrorBytes = 4096
	reader := bufio.NewReaderSize(resp.Body, maxErrorBytes+1)
	resp.Body = bufferedMCPResponseBody{Reader: reader, Closer: resp.Body}
	body, _ := reader.Peek(maxErrorBytes + 1)
	if len(body) > maxErrorBytes {
		return false
	}
	if bytes.Equal(bytes.TrimSpace(body), []byte("invalid_token")) {
		return true
	}
	var failure struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	return json.Unmarshal(body, &failure) == nil &&
		(failure.Error == "invalid_token" || failure.Message == "invalid_token")
}
