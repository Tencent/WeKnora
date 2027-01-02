// Package chatgptplan handles personal ChatGPT grants and their Responses transport.
package chatgptplan

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	issuer    = "https://auth.openai.com"
	resource  = "https://api.openai.com/v1"
	dynamicID = "dynamic_agent_client"
	planScope = "chatgpt.tokens.use.direct"
)

// Keep all server-side credentials out of templates, client responses and logs.
type profile struct {
	Client, Subject, Email string
	Access, Refresh, Scope string
	Expires                time.Time
	Model                  string
}

func (p profile) allowed() bool {
	return p.Access != "" && slices.Contains(strings.Fields(p.Scope), planScope)
}

type registry struct {
	Host     string
	Active   string
	Profiles []profile
}
type attempt struct {
	Client, State, Nonce, Verifier, Browser string
	Deadline                                time.Time
}

type adapter struct {
	http     *http.Client
	path     string
	redirect string
	box      cipher.AEAD
	owner    string
	// Serialize registration and token rotation per owner.
	// Inference snapshots credentials under the lock and streams without it.
	mu sync.Mutex
	registry
	pending *attempt
	models  []model
	tested  *modelTest
}

func randomID() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (a *adapter) load() error {
	data, err := os.ReadFile(a.path)
	if errors.Is(err, os.ErrNotExist) {
		var id [16]byte
		rand.Read(id[:])
		id[6] = id[6]&0x0f | 0x40
		id[8] = id[8]&0x3f | 0x80
		a.Host = fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
		return a.save()
	}
	if err == nil {
		data, err = a.box.Open(nil, nil, data, []byte(a.owner))
	}
	if err != nil || json.Unmarshal(data, &a.registry) != nil || a.Host == "" {
		return errors.New("cannot read the local registration file")
	}
	return nil
}

// Sync and rename the complete record, including the rotated refresh token.
func (a *adapter) save() error {
	f, err := os.CreateTemp(filepath.Dir(a.path), ".credentials-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	data, err := json.Marshal(a.registry)
	if err == nil {
		data = a.box.Seal(nil, nil, data, []byte(a.owner))
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), a.path)
}

func (a *adapter) find(client string) *profile {
	for i := range a.Profiles {
		if client != "" && a.Profiles[i].Client == client {
			return &a.Profiles[i]
		}
	}
	return nil
}

// Called with mu held. Only an issued registration ID may be used for reauthorization.
func (a *adapter) begin(browser, client string) string {
	if client != "" && a.find(client) == nil {
		return ""
	}
	p := &attempt{
		Client: client, State: randomID(), Nonce: randomID(),
		Verifier: randomID(), Browser: browser, Deadline: time.Now().Add(10 * time.Minute),
	}
	a.pending = p
	challenge := sha256.Sum256([]byte(p.Verifier))
	v := url.Values{
		"response_type": {"code"}, "redirect_uri": {a.redirect}, "resource": {resource},
		"scope": {"openid profile email offline_access resource.invoke " + planScope},
		"state": {p.State}, "nonce": {p.Nonce}, "ext_agent_host_id": {a.Host},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if client == "" {
		v.Set("client_id", dynamicID)
		v.Set("agent_name_hint", "WeKnora Local")
	} else {
		v.Set("client_id", client)
		if a.find(client).Access != "" && !a.find(client).allowed() {
			v.Set("prompt", "consent")
		}
	}
	return issuer + "/api/accounts/authorize?" + v.Encode()
}

type claims struct {
	jwt.RegisteredClaims
	Nonce string `json:"nonce"`
	Email string `json:"email"`
}

type jwk struct{ Kty, Kid, N, E, Use, Alg string }

func (a *adapter) keys(ctx context.Context) ([]jwk, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/jwks.json", nil)
	res, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	var set struct{ Keys []jwk }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(&set) != nil ||
		len(set.Keys) == 0 {
		return nil, errors.New("OpenAI signing keys unavailable")
	}
	return set.Keys, nil
}

func (a *adapter) verify(ctx context.Context, raw, client, nonce string) (*claims, error) {
	c := &claims{}
	_, err := jwt.ParseWithClaims(raw, c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		keys, err := a.keys(ctx)
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			if k.Kid != kid || kid == "" || k.Kty != "RSA" ||
				(k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != "RS256") {
				continue
			}
			n, errN := base64.RawURLEncoding.DecodeString(k.N)
			e, errE := base64.RawURLEncoding.DecodeString(k.E)
			if errN != nil || errE != nil || len(n) < 256 || len(e) > 4 {
				break
			}
			return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, nil
		}
		return nil, errors.New("no matching signing key")
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer),
		jwt.WithAudience(client), jwt.WithExpirationRequired())
	if err != nil || nonce == "" || c.Nonce != nonce || c.Subject == "" {
		return nil, errors.New("invalid OpenAI identity")
	}
	return c, nil
}

type grant struct {
	Access   string  `json:"access_token"`
	Refresh  string  `json:"refresh_token"`
	Identity string  `json:"id_token"`
	Expires  int     `json:"expires_in"`
	Type     string  `json:"token_type"`
	Scope    *string `json:"scope"`
	Error    string  `json:"error"`
}

func (a *adapter) postForm(ctx context.Context, path string, v url.Values) (*http.Response, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/api/accounts/oauth/"+path,
		strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.http.Do(req)
}

func (a *adapter) exchange(ctx context.Context, client string, v url.Values) (grant, string) {
	v.Set("client_id", client)
	v.Set("resource", resource)
	res, err := a.postForm(ctx, "token", v)
	if err != nil {
		return grant{}, "network"
	}
	defer func() { _ = res.Body.Close() }()
	var g grant
	if json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(&g) != nil {
		return grant{}, "exchange"
	}
	switch g.Error {
	case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired",
		"refresh_token_invalidated", "refresh_token_reused":
		return grant{}, "expired"
	}
	if res.StatusCode != 200 || g.Access == "" || g.Expires <= 0 || g.Expires > 86400 ||
		!strings.EqualFold(g.Type, "Bearer") {
		return grant{}, "exchange"
	}
	return g, ""
}

func (p *profile) set(g grant) {
	p.Access = g.Access
	p.Refresh = g.Refresh
	p.Expires = time.Now().Add(time.Duration(g.Expires) * time.Second)
	if g.Scope != nil {
		p.Scope = *g.Scope
	}
	if !p.allowed() {
		p.Model = ""
	}
}

func (p *profile) clear() {
	*p = profile{Client: p.Client, Email: p.Email, Subject: p.Subject}
}

func (a *adapter) finish(ctx context.Context, browser string, v url.Values) string {
	p := a.pending
	if p == nil || time.Now().After(p.Deadline) || p.Browser != browser ||
		len(v["state"]) != 1 || v.Get("state") != p.State {
		return "invalid"
	}
	a.pending = nil
	if v.Has("error") {
		return "denied"
	}
	if len(v["code"]) != 1 || v.Get("code") == "" || len(v["client_id"]) > 1 ||
		(v.Has("iss") && v.Get("iss") != issuer) {
		return "invalid"
	}
	client := v.Get("client_id")
	if p.Client == "" {
		if client == "" || client == dynamicID || len(client) > 256 || a.find(client) != nil {
			return "invalid"
		}
		// An issued ID survives a failed first code exchange.
		a.Profiles = append(a.Profiles, profile{Client: client})
		if a.save() != nil {
			return "storage"
		}
	} else {
		if v.Has("client_id") && client != p.Client {
			return "invalid"
		}
		client = p.Client
	}
	entry := a.find(client)
	if entry == nil {
		return "invalid"
	}
	g, problem := a.exchange(ctx, client, url.Values{
		"grant_type": {"authorization_code"}, "code": {v.Get("code")},
		"code_verifier": {p.Verifier}, "redirect_uri": {a.redirect},
	})
	if problem != "" {
		return problem
	}
	c, err := a.verify(ctx, g.Identity, client, p.Nonce)
	if err != nil || (entry.Subject != "" && entry.Subject != c.Subject) {
		return "identity"
	}
	next := profile{Client: client, Subject: c.Subject, Email: c.Email}
	next.set(g)
	*entry = next
	a.Active = client
	a.models = nil
	if a.save() != nil {
		entry.clear()
		return "storage"
	}
	if !entry.allowed() {
		return "scope"
	}
	return "connected"
}

// Caller holds mu. Never retry an invalid grant or race rotating refresh tokens.
func (a *adapter) access(ctx context.Context) (string, string) {
	p := a.find(a.Active)
	if p == nil || p.Access == "" {
		return "", "login"
	}
	if !p.allowed() {
		return "", "scope"
	}
	if time.Until(p.Expires) > time.Minute {
		return p.Access, ""
	}
	if p.Refresh == "" {
		return "", "expired"
	}
	g, problem := a.exchange(ctx, p.Client, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {p.Refresh}})
	if problem == "expired" {
		p.clear()
		if a.save() != nil {
			return "", "storage"
		}
	}
	if problem != "" {
		return "", problem
	}
	p.set(g)
	if a.save() != nil {
		p.clear()
		return "", "storage"
	}
	if !p.allowed() {
		return "", "scope"
	}
	return p.Access, ""
}

func (a *adapter) logout(ctx context.Context, client string) string {
	p := a.find(client)
	if p == nil {
		return "invalid"
	}
	a.pending = nil
	result := "signedout"
	if p.Refresh != "" {
		res, err := a.postForm(ctx, "revoke", url.Values{
			"token": {p.Refresh}, "token_type_hint": {"refresh_token"}, "client_id": {p.Client},
		})
		if err != nil {
			result = "localonly"
		} else {
			_ = res.Body.Close()
			if res.StatusCode != 200 {
				result = "localonly"
			}
		}
	} else if p.Access != "" {
		result = "localonly"
	}
	p.clear()
	if a.Active == client {
		a.models = nil
		a.Active = ""
	}
	if a.save() != nil {
		return "storage"
	}
	return result
}
