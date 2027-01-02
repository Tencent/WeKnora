package chatgptplan

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// The private model namespace and fixed Responses endpoint.
const (
	ModelPrefix = "plan-"
	ModelAlias  = alias
	BaseURL     = resource
)

// Store is single-process. Each owner has independent pending state, registration,
// token rotation and catalog. No listener or shared model credential is created.
type Store struct {
	dir, origin string
	box         cipher.AEAD
	http        *http.Client
	mu          sync.Mutex
	owners      map[string]*adapter
}

// NewStore validates the loopback origin and initializes encrypted storage.
func NewStore(dir, originURL, proxy string, key []byte) (*Store, error) {
	u, err := url.Parse(originURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" ||
		u.Port() == "" || originURL != "http://"+u.Host ||
		!filepath.IsAbs(dir) || len(key) != 32 {
		return nil, errors.New("invalid local ChatGPT configuration")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("invalid loopback port")
	}
	tr := &http.Transport{
		ForceAttemptHTTP2: true, ResponseHeaderTimeout: 45 * time.Second,
		TLSHandshakeTimeout: 12 * time.Second, IdleConnTimeout: 60 * time.Second,
	}
	if proxy != "" {
		dest, err := url.Parse(proxy)
		if err != nil || dest.Hostname() == "" || (dest.Scheme != "http" && dest.Scheme != "https") {
			return nil, errors.New("invalid ChatGPT proxy")
		}
		tr.Proxy = http.ProxyURL(dest)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 4 * time.Minute, Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Store{dir: dir, origin: originURL, http: client, box: box, owners: make(map[string]*adapter)}, nil
}

// Account is scoped by the authenticated caller, never by client-supplied identifiers.
type Account struct{ a *adapter }

// Account resolves one registration and serializes access across concurrent requests.
func (s *Store) Account(tenant uint64, user string) (Account, error) {
	if tenant == 0 || user == "" {
		return Account{}, errors.New("missing owner")
	}
	owner := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("weknora/chatgpt/v1/%d/%s", tenant, user))))
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.owners[owner]
	if a == nil {
		a = &adapter{
			http: s.http, owner: owner, box: s.box,
			path: filepath.Join(s.dir, owner+".enc"), redirect: s.origin + "/auth/callback",
		}
		if err := a.load(); err != nil {
			return Account{}, err
		}
		s.owners[owner] = a
	}
	return Account{a}, nil
}

// State is the complete browser-facing allowlist. Client IDs, subjects and
// credentials never appear in model definitions, job payloads or responses.
type State struct {
	Available  bool    `json:"available"`
	Registered bool    `json:"registered"`
	Connected  bool    `json:"connected"`
	Allowed    bool    `json:"allowed"`
	Email      string  `json:"email,omitempty"`
	Selected   string  `json:"selected,omitempty"`
	ModelID    string  `json:"model_id,omitempty"`
	Models     []model `json:"models,omitempty"`
	Result     string  `json:"result,omitempty"`
	Redirect   string  `json:"redirect,omitempty"`
}

// Stale or cross-account selections cannot silently bill another registration.
// Keep IDs short enough for message model references.
func (a *adapter) modelID() string {
	p := a.find(a.Active)
	if p == nil || !p.allowed() || p.Model == "" {
		return ""
	}
	hash := sha256.Sum256([]byte(a.owner + "\x00" + p.Client + "\x00" + p.Model))
	return fmt.Sprintf("%s%x", ModelPrefix, hash[:15])
}

func (a *adapter) state() State {
	v := State{Available: true, Registered: len(a.Profiles) > 0}
	if p := a.find(a.Active); p != nil && p.Access != "" {
		v.Email = p.Email
		v.Connected = true
		v.Allowed = p.allowed()
		if v.Allowed {
			v.Models = a.models
			v.Selected = p.Model
			v.ModelID = a.modelID()
		}
	}
	return v
}

// State returns the non-secret view of this connection.
func (acc Account) State() State {
	acc.a.mu.Lock()
	defer acc.a.mu.Unlock()
	return acc.a.state()
}

// Manage processes a browser action under the per-account lock.
func (acc Account) Manage(ctx context.Context, form url.Values, browser string) State {
	a := acc.a
	a.mu.Lock()
	defer a.mu.Unlock()
	var dest, result string
	action := form.Get("action")
	if action != "save" {
		a.tested = nil
	}
	switch action {
	case "test":
		result = a.testModel(ctx, form.Get("model"))
	case "save":
		result = a.enableModel(form.Get("model"))
	case "finish":
		result = a.finish(ctx, browser, form)
		if result == "connected" {
			if problem := a.catalog(ctx); problem != "" {
				result = problem
			}
		}
	case "connect":
		// Reuse the issued dynamic registration on reconnect, including after
		// revocation or a failed exchange. A user can explicitly change accounts
		// only after disconnecting.
		client := a.Active
		if client == "" && len(a.Profiles) > 0 {
			client = a.Profiles[len(a.Profiles)-1].Client
		}
		if form.Get("action") == "connect" && form.Get("new_account") == "true" {
			if a.Active != "" {
				return State{Available: true, Result: "invalid"}
			}
			client = ""
		}
		dest = a.begin(browser, client)
		if dest == "" {
			result = "invalid"
		}
	case "logout":
		result = a.logout(ctx, a.Active)
	case "models":
		result = a.catalog(ctx)
	case "pause":
		result = "invalid"
		if p := a.find(a.Active); p != nil {
			p.Model = ""
			result = "paused"
			if err := a.save(); err != nil {
				result = "storage"
			}
		}
	default:
		result = "invalid"
	}
	v := a.state()
	v.Redirect = dest
	v.Result = result
	return v
}

// Client is a request-scoped Responses transport. Credentials are attached only
// to requests constructed internally for the fixed OpenAI resource.
func (acc Account) Client(id string) *http.Client {
	return &http.Client{Timeout: 4 * time.Minute, Transport: transport{acc.a, id}}
}

type transport struct {
	a  *adapter
	id string
}

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body == nil {
		return nil, errors.New("empty ChatGPT request")
	}
	defer func() { _ = r.Body.Close() }()
	if t.id == "" || r.Method != http.MethodPost || r.URL.String() != resource+"/responses" {
		return nil, errors.New("invalid ChatGPT destination")
	}
	upstream, stream, problem := t.a.forward(r.Context(), r.Body, t.id)
	if problem != "" {
		return nil, fmt.Errorf("ChatGPT: %s", problem)
	}
	res := &http.Response{StatusCode: 200, Status: "200 OK", Header: make(http.Header), Request: r, ContentLength: -1}
	if !stream {
		defer func() { _ = upstream.Body.Close() }()
		data, problem := relay(upstream.Body, nil)
		if problem != "" {
			return nil, fmt.Errorf("ChatGPT: %s", problem)
		}
		res.Header.Set("Content-Type", "application/json")
		res.Body = io.NopCloser(bytes.NewReader(data))
		return res, nil
	}
	reader, writer := io.Pipe()
	res.Body = reader
	res.Header.Set("Content-Type", "text/event-stream")
	go func() {
		defer func() { _ = upstream.Body.Close() }()
		_, problem := relay(upstream.Body, writer)
		if problem != "" {
			_ = writer.CloseWithError(fmt.Errorf("ChatGPT: %s", problem))
			return
		}
		_ = writer.Close()
	}()
	return res, nil
}
