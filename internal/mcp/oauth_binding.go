package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// BrowserLogin carries a one-time code only when a different user agent
// will open the authorization page. The code never travels in a URL.
type BrowserLogin struct {
	URL         string `json:"authorization_url"`
	Attempt     string `json:"authorization_attempt"`
	PairingCode string `json:"pairing_code,omitempty"`
}

type browserHandoff struct {
	URL         string
	Attempt     string
	Proof       string
	PairingCode string
}

func (m *OAuthManager) startIMLogin(
	ctx context.Context, service *types.MCPService, tenantID uint64, principal types.Principal,
	redirect, frontend string,
) (BrowserLogin, error) {
	proof := rand.Text()
	target, state, err := m.StartAuthorization(ctx, service, tenantID, principal, redirect, frontend, proof)
	if err != nil {
		return BrowserLogin{}, err
	}
	code, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		return BrowserLogin{}, err
	}
	ticket := rand.Text()
	handoff := &browserHandoff{URL: target, Attempt: state, Proof: proof, PairingCode: fmt.Sprintf("%08d", code)}
	if err := m.states.Put(ctx, "pair:"+ticket, OAuthState{Handoff: handoff}); err != nil {
		return BrowserLogin{}, err
	}
	return BrowserLogin{
		URL:     strings.TrimSuffix(redirect, oauthCallbackPath) + "/api/v1/mcp-oauth/pair?ticket=" + ticket,
		Attempt: state, PairingCode: handoff.PairingCode,
	}, nil
}

// PairBrowser consumes a separate ticket even on a wrong code, so there is
// only one guess. The provider authorization state is never a pairing ticket.
func (m *OAuthManager) PairBrowser(ctx context.Context, ticket, code string) (target, state, proof string, err error) {
	if len(ticket) < 20 || len(ticket) > 128 || len(code) != 8 {
		return "", "", "", errors.New("invalid or expired pairing code")
	}
	st, err := m.states.Take(ctx, "pair:"+ticket)
	if err != nil {
		return "", "", "", err
	}
	if st.Handoff == nil || subtle.ConstantTimeCompare([]byte(st.Handoff.PairingCode), []byte(code)) != 1 {
		return "", "", "", errors.New("invalid or expired pairing code")
	}
	return st.Handoff.URL, st.Handoff.Attempt, st.Handoff.Proof, nil
}

func verifyCallback(st OAuthState, proof, issuer string) error {
	digest := sha256.Sum256([]byte(proof))
	if proof == "" || subtle.ConstantTimeCompare(digest[:], st.BrowserHash) != 1 {
		return errors.New("OAuth browser mismatch")
	}
	if (st.RequireIssuer && issuer == "") || (issuer != "" && issuer != st.Issuer) {
		return errors.New("OAuth issuer mismatch")
	}
	return nil
}

// mcp-go v1.1.1 omits the RFC 9207 flag. Observe the same response it
// consumes, so a second discovery request cannot yield a different policy.
type issuerMetadata struct {
	http.RoundTripper
	required bool
}

func (m *issuerMetadata) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := m.RoundTripper.RoundTrip(r)
	if err != nil || r.Method != http.MethodGet || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	defer func() { _ = resp.Body.Close() }()
	const maxMetadata = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadata+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxMetadata {
		return nil, errors.New("OAuth metadata exceeds limit")
	}
	var metadata struct {
		RequireIssuer bool `json:"authorization_response_iss_parameter_supported"`
	}
	if json.Unmarshal(body, &metadata) == nil && metadata.RequireIssuer {
		m.required = true
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}
