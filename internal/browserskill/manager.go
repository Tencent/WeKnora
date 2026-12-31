// Package browserskill connects authenticated users to an unmodified BrowserSkill
// daemon. Browser operations, tab consent and command scheduling remain upstream.
package browserskill

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// AuthProtocol identifies the credential-bearing WebSocket subprotocol.
const (
	AuthProtocol = "bsk-auth."
	maxFrame     = 8 << 20
)

// Scope isolates browser ownership by tenant and user.
type Scope struct {
	Tenant uint64
	User   string
}

func (s Scope) key() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", s.Tenant, s.User)))
	return hex.EncodeToString(sum[:16])
}
func (s Scope) valid() bool { return s.Tenant != 0 && s.User != "" }

// Status describes the connection and current conversation task.
type Status struct {
	Action           string `json:"action,omitempty"`
	ActionElapsedMS  int64  `json:"action_elapsed_ms"`
	PageURL          string `json:"page_url,omitempty"`
	LastError        string `json:"last_error,omitempty"`
	Stopping         bool   `json:"stopping"`
	HelpPrompt       string `json:"help_prompt,omitempty"`
	Idle             bool   `json:"idle"` // Between turns; does not imply debugger release.
	NeedsHelp        bool   `json:"needs_help"`
	Enabled          bool   `json:"enabled"`
	Selected         bool   `json:"selected"`
	Connected        bool   `json:"connected"`
	ExtensionVersion string `json:"extension_version,omitempty"`
	Paused           bool   `json:"paused"`
	SessionID        string `json:"task_id,omitempty"`
}
type task struct {
	action                        string
	actionStarted, actionFinished time.Time
	pageURL, lastError            string
	lifecycleCancel               context.CancelFunc
	helpPrompt                    string
	commands                      chan struct{}
	helpCalls                     int
	previewAt                     time.Time
	previewData                   json.RawMessage
	previewBusy                   bool
	idle                          bool
	id                            string
	selected, paused              bool
	strictControl                 bool
	starting                      bool
	stopping                      bool
	forgotten                     bool
	epoch                         uint64
	calls                         map[uint64]context.CancelFunc
	nextCall                      uint64
}
type device struct {
	writeMu          sync.Mutex
	uiCalls          map[string]chan uiReply
	mu               sync.Mutex
	runtime          *daemon
	browserID        string
	extensionVersion string
	upstream         *websocket.Conn
	conn             *websocket.Conn
	ready            bool
	generation       uint64
	tasks            map[string]*task
	expires          time.Time
	recordID         string
	// connecting counts extension handshakes holding this device against
	// eviction; attaching excludes a second handshake while dialing unlocked.
	connecting int
	attaching  bool
}

// idleLocked reports whether the device only caches reloadable state.
// Interrupted tasks are durable and reload as paused on the next connection.
func (d *device) idleLocked() bool { return d.conn == nil && d.connecting == 0 && !d.attaching }

var errCapacity = errors.New("local browser connection capacity reached")

// Manager owns transient browser connections; authorization and interruption
// markers are durable. Other replicas route commands to the lease owner.
type Manager struct {
	seenRPC                            map[string]time.Time
	mu                                 sync.Mutex
	binary, publicURL                  string
	daemon                             *daemon
	starting                           chan struct{}
	closed                             bool
	maxConnections                     int
	devices                            map[string]*device
	store                              *Store
	nodeID, internalURL, clusterSecret string
	forwardClient                      *http.Client
}

// NewManager configures the gateway from environment variables and a durable store.
func NewManager(stores ...*Store) *Manager {
	m := &Manager{
		binary:         os.Getenv("BROWSERSKILL_BINARY"),
		publicURL:      os.Getenv("BROWSERSKILL_PUBLIC_URL"),
		devices:        map[string]*device{},
		maxConnections: connectionLimit(),
		nodeID:         randomID(),
		internalURL:    os.Getenv("BROWSERSKILL_INTERNAL_URL"),
		clusterSecret:  os.Getenv("BROWSERSKILL_CLUSTER_SECRET"),
		forwardClient: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if len(stores) > 0 {
		m.store = stores[0]
	}
	return m
}

// Enabled reports whether the browser integration has been configured.
func (m *Manager) Enabled() bool { return m != nil && m.binary != "" }

func (m *Manager) get(s Scope) *device {
	if m == nil || !s.valid() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.devices[s.key()]
}

// Status reads this node's transient task state without creating a task.
func (m *Manager) Status(s Scope, session string) Status {
	result := Status{Enabled: m.Enabled()}
	d := m.get(s)
	if d == nil {
		return result
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	result.Connected = d.conn != nil && d.ready && time.Now().Before(d.expires)
	if result.Connected {
		result.ExtensionVersion = d.extensionVersion
	}
	if t := d.tasks[session]; t != nil {
		result.Selected = t.selected
		result.Paused = t.paused
		result.Action = t.action
		result.Stopping = t.stopping
		result.PageURL = t.pageURL
		result.LastError = t.lastError
		if !t.actionStarted.IsZero() {
			end := t.actionFinished
			if end.IsZero() {
				end = time.Now()
			}
			result.ActionElapsedMS = end.Sub(t.actionStarted).Milliseconds()
		}
		result.Idle = t.idle
		result.SessionID = t.id
		result.NeedsHelp = t.helpCalls > 0 && !t.paused
		if result.NeedsHelp {
			result.HelpPrompt = t.helpPrompt
		}
	}
	return result
}

func pairingEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid BrowserSkill public URL")
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "wss" && (!local || u.Scheme != "ws") {
		return "", errors.New("BrowserSkill public URL requires WSS")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("BrowserSkill public URL must not contain credentials, query or fragment")
	}
	return u.String(), nil
}

// pairingURL uses the explicit gateway override, or the browser's page origin.
// The origin only builds a link returned to the caller; it is never dialed by
// the server. Using the page origin preserves external ports behind proxies.
func (m *Manager) pairingURL(origin string) (string, error) {
	if m.publicURL != "" {
		return pairingEndpoint(m.publicURL)
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("invalid BrowserSkill page origin")
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", errors.New("BrowserSkill page origin requires HTTP or HTTPS")
	}
	u.Path = "/api/v1/local-browser/extension"
	return pairingEndpoint(u.String())
}

// Pair issues a five-minute, single-use activation link. Existing device
// authorization is replaced only when the extension redeems it successfully.
func (m *Manager) Pair(ctx context.Context, s Scope, origin string) (string, error) {
	if !m.Enabled() || !s.valid() || m.store == nil {
		return "", errors.New("local browser is unavailable")
	}
	endpoint, err := m.pairingURL(origin)
	if err != nil {
		return "", err
	}
	token := randomToken()
	err = m.store.createPair(
		ctx,
		PairingRecord{
			ScopeKey:  s.key(),
			TokenHash: tokenHash(token),
			Tenant:    s.Tenant,
			User:      s.User,
			ExpiresAt: time.Now().Add(pairingLifetime),
		},
	)
	if err != nil {
		return "", err
	}
	return endpoint + "#" + token, nil
}

// ensureDevice shares the daemon, but never shares authorization or task maps.
func (m *Manager) ensureDevice(ctx context.Context, s Scope) (*device, error) {
	return m.acquireDevice(ctx, s, false)
}

// acquireDevice optionally reserves the device for an extension handshake;
// the caller must release a reservation by decrementing d.connecting.
// Capacity counts live members only: other members' idle devices are evicted.
func (m *Manager) acquireDevice(ctx context.Context, s Scope, reserve bool) (*device, error) {
	runtime, err := m.ensureDaemon(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || runtime.exited() {
		return nil, errors.New("BrowserSkill daemon unavailable")
	}
	self := s.key()
	for key, old := range m.devices {
		old.mu.Lock()
		if old.runtime != runtime || (!old.expires.IsZero() && time.Now().After(old.expires)) ||
			(key != self && old.idleLocked()) {
			delete(m.devices, key)
			disconnectDeviceLocked(old)
			old.expires = time.Time{}
		}
		old.mu.Unlock()
	}
	d := m.devices[self]
	if d == nil {
		if len(m.devices) >= m.maxConnections {
			return nil, errCapacity
		}
		rows, err := m.store.tasks(ctx, s)
		if err != nil {
			return nil, err
		}
		d = &device{runtime: runtime, tasks: map[string]*task{}}
		for _, row := range rows {
			d.tasks[row.Session] = &task{selected: true, paused: true}
		}

		m.devices[self] = d
	}
	if reserve {
		d.mu.Lock()
		d.connecting++
		d.mu.Unlock()
	}
	return d, nil
}

// Caller holds d.mu. Never stops the shared daemon.
func disconnectDeviceLocked(d *device) {
	if d.conn != nil {
		_ = d.conn.Close()
	}
	if d.upstream != nil {
		_ = d.upstream.Close()
	}
	d.conn, d.upstream = nil, nil
	d.ready = false
	d.browserID = ""
	d.extensionVersion = ""
	d.generation++
	for _, t := range d.tasks {
		t.id = ""
		t.previewData = nil
		pauseTask(t)
	}
}

// Revoke invalidates the member's durable grant and closes its local connection.
func (m *Manager) Revoke(ctx context.Context, s Scope) error {
	if m == nil || m.store == nil {
		return errors.New("local browser is unavailable")
	}
	if err := m.store.revoke(ctx, s); err != nil {
		return err
	}
	m.disconnectScope(s)
	return nil
}

func (m *Manager) disconnectScope(s Scope) {
	m.mu.Lock()
	d := m.devices[s.key()]
	delete(m.devices, s.key())
	m.mu.Unlock()
	if d != nil {
		d.mu.Lock()
		disconnectDeviceLocked(d)
		d.expires = time.Time{}
		d.mu.Unlock()
	}
}

// ServeHTTP authenticates each extension before dialing the shared daemon.
// Only the handshake identity is rewritten; browser execution stays upstream.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/authorize") {
		m.AuthorizeHTTP(w, r)
		return
	}
	if r.URL.Path == internalPath {
		m.InternalHTTP(w, r)
		return
	}
	if !m.Enabled() {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	origin := r.Header.Get("Origin")
	if !validExtensionOrigin(origin) {
		http.Error(w, "invalid extension origin", http.StatusForbidden)
		return
	}
	protocols := websocket.Subprotocols(r)
	if len(protocols) != 1 || !strings.HasPrefix(protocols[0], AuthProtocol) {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	token := strings.TrimPrefix(protocols[0], AuthProtocol)
	if len(token) != 43 {
		http.Error(w, "invalid pairing", http.StatusUnauthorized)
		return
	}
	authCtx, authCancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer authCancel()
	if m.store == nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return
	}
	record, err := m.store.authenticate(authCtx, tokenHash(token))
	if err != nil {
		http.Error(w, "device authorization invalid; pair again", http.StatusUnauthorized)
		return
	}
	d, err := m.acquireDevice(authCtx, record.scope(), true)
	if errors.Is(err, errCapacity) {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.Error(w, "browser runtime unavailable", http.StatusServiceUnavailable)
		return
	}
	// Idle once this handler returns, so the next member's connection can evict it.
	defer func() { d.mu.Lock(); d.connecting--; d.mu.Unlock() }()
	leaseKey := randomID()
	if err = m.store.claim(authCtx, record, m.nodeID, m.internalURL, leaseKey); err != nil {
		http.Error(w, "browser connection owned elsewhere; retry shortly", http.StatusConflict)
		return
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.store.release(ctx, record.ID, leaseKey)
	}()
	d.mu.Lock()
	if d.conn != nil || d.attaching {
		d.mu.Unlock()
		http.Error(w, "browser already connected", http.StatusConflict)
		return
	}
	// Dial and upgrade unlocked: a slow peer must not stall other members'
	// lookups, which lock every device while holding the manager lock.
	d.attaching = true
	attachGeneration := d.generation
	d.mu.Unlock()
	up, conn, err := m.attach(w, r, d, origin, protocols)
	d.mu.Lock()
	d.attaching = false
	if err != nil {
		d.mu.Unlock()
		return
	}
	if d.generation != attachGeneration {
		// Revoked, re-paired or evicted after a daemon restart while dialing.
		d.mu.Unlock()
		_ = conn.Close()
		_ = up.Close()
		return
	}
	d.recordID = record.ID
	d.expires = record.ExpiresAt
	d.conn = conn
	d.upstream = up
	d.ready = false
	// The lease identity is assigned by the authenticated gateway, never the extension.
	d.extensionVersion = ""
	d.browserID = leaseKey
	browserID := d.browserID
	d.generation++
	generation := d.generation
	d.mu.Unlock()
	defer func() {
		_ = conn.Close()
		_ = up.Close()
		d.mu.Lock()
		if d.generation == generation {
			disconnectDeviceLocked(d)
		}
		d.mu.Unlock()
	}()
	leaseCtx, leaseCancel := context.WithCancel(context.Background())
	defer leaseCancel()
	go m.watchLease(leaseCtx, d, record.ID, leaseKey, conn, up, generation)
	conn.SetReadLimit(maxFrame)
	up.SetReadLimit(maxFrame)
	// Complete and verify the first handshake before publishing readiness.
	// This keeps identity assignment out of the generic frame forwarding path.
	reply, extensionVersion, err := relayHandshake(conn, up, browserID)
	if err != nil {
		reportHandshakeRejection(conn, err)
		return
	}
	d.mu.Lock()
	if d.generation != generation {
		d.mu.Unlock()
		return
	}
	d.ready = true
	d.extensionVersion = extensionVersion
	d.mu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if conn.WriteMessage(websocket.TextMessage, reply) != nil {
		return
	}
	done := make(chan struct{}, 2)
	pump := func(dst, src *websocket.Conn, events bool) {
		defer func() { done <- struct{}{} }()
		for {
			typ, data, e := src.ReadMessage()
			if e != nil {
				return
			}
			if typ != websocket.TextMessage {
				return
			}
			if events {
				if m.receiveUI(d, data) {
					continue
				}
				if m.observe(d, data) {
					continue
				}
			}
			if !events {
				d.writeMu.Lock()
			}
			_ = dst.SetWriteDeadline(time.Now().Add(10 * time.Second))
			writeErr := dst.WriteMessage(typ, data)
			if !events {
				d.writeMu.Unlock()
			}
			if writeErr != nil {
				return
			}
		}
	}
	go pump(up, conn, true)
	go pump(conn, up, false)
	<-done
	_ = conn.Close()
	_ = up.Close()
	<-done
}

// attach dials the shared daemon, then upgrades the extension connection.
// On failure the extension has already received an HTTP error response.
func (m *Manager) attach(
	w http.ResponseWriter,
	r *http.Request,
	d *device,
	origin string,
	protocols []string,
) (up, conn *websocket.Conn, err error) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	target := fmt.Sprintf("ws://127.0.0.1:%d", d.runtime.port)
	loopbackDialer := &websocket.Dialer{
		HandshakeTimeout: 5 * time.Second,
		Proxy:            nil,
	}
	up, _, err = loopbackDialer.DialContext(ctx, target, http.Header{"Origin": []string{origin}})
	if err != nil {
		http.Error(w, "daemon unavailable", http.StatusServiceUnavailable)
		return nil, nil, err
	}
	upgrader := websocket.Upgrader{
		CheckOrigin:      func(*http.Request) bool { return true },
		Subprotocols:     protocols,
		HandshakeTimeout: 5 * time.Second,
	}
	conn, err = upgrader.Upgrade(w, r, nil)
	if err != nil {
		_ = up.Close()
		return nil, nil, err
	}
	return up, conn, nil
}

// handshakeReject carries the daemon's structured handshake error frame.
// Incompatible protocol peers (for example a 2.0 extension against a 1.x
// daemon) receive this frame right before the daemon kicks the socket.
type handshakeReject struct {
	frame json.RawMessage
}

func (e *handshakeReject) Error() string {
	var decoded struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(e.frame, &decoded) == nil && decoded.Error.Code != "" {
		return "BrowserSkill handshake rejected: " + decoded.Error.Code + ": " + decoded.Error.Message
	}
	return "BrowserSkill handshake rejected"
}

// reportHandshakeRejection logs the daemon's handshake rejection reason and
// relays the structured error frame to the extension, which classifies error
// replies to its own handshake request. Without it the reason exists only in
// the daemon's discarded stdout while the extension sees a bare close and
// the UI reports a plain offline state.
func reportHandshakeRejection(conn *websocket.Conn, err error) {
	var rejected *handshakeReject
	if !errors.As(err, &rejected) {
		return
	}
	log.Printf("WARN: %v", err)
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = conn.WriteMessage(websocket.TextMessage, rejected.frame)
}

func relayHandshake(conn, up *websocket.Conn, browserID string) ([]byte, string, error) {
	deadline := time.Now().Add(5 * time.Second)
	_ = conn.SetReadDeadline(deadline)
	_ = up.SetReadDeadline(deadline)
	_ = up.SetWriteDeadline(deadline)
	defer func() {
		_ = conn.SetReadDeadline(time.Time{})
		_ = up.SetReadDeadline(time.Time{})
	}()
	typ, data, err := conn.ReadMessage()
	if err != nil {
		return nil, "", err
	}
	var frame map[string]json.RawMessage
	if typ != websocket.TextMessage || json.Unmarshal(data, &frame) != nil {
		return nil, "", errors.New("invalid browser handshake")
	}
	var method, id string
	var params map[string]json.RawMessage
	if json.Unmarshal(frame["method"], &method) != nil || method != "system.handshake" ||
		json.Unmarshal(frame["id"], &id) != nil || id == "" ||
		json.Unmarshal(frame["params"], &params) != nil || params == nil {
		return nil, "", errors.New("expected browser handshake")
	}
	params["instance_id"], _ = json.Marshal(browserID)
	frame["params"], _ = json.Marshal(params)
	if err := up.WriteJSON(frame); err != nil {
		return nil, "", err
	}
	typ, reply, err := up.ReadMessage()
	if err != nil {
		return nil, "", err
	}
	var response struct {
		ID     string `json:"id"`
		Result struct {
			Protocol string `json:"protocol_version"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if typ != websocket.TextMessage || json.Unmarshal(reply, &response) != nil ||
		response.ID != id {
		return nil, "", errors.New("BrowserSkill handshake failed")
	}
	if len(response.Error) != 0 && string(response.Error) != "null" {
		return nil, "", &handshakeReject{frame: reply}
	}
	if response.Result.Protocol == "" {
		return nil, "", errors.New("BrowserSkill handshake failed")
	}
	// This is the extension's version, not browser.version or protocol_version.
	var version string
	if json.Unmarshal(params["version"], &version) != nil || len(version) > 64 {
		version = ""
	}
	return reply, strings.TrimSpace(version), nil
}

func validExtensionOrigin(origin string) bool {
	const prefix = "chrome-extension://"
	if !strings.HasPrefix(origin, prefix) {
		return false
	}
	id := strings.TrimPrefix(origin, prefix)
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if c < 'a' || c > 'p' {
			return false
		}
	}
	return true
}

// observe consumes window interrupts at the gateway, which owns explicit pause
// and resume. Forwarding them as well leaves a second, one-shot daemon marker
// that passive resume reads cannot clear and rejects the next user-approved
// action. pauseTask cancels active RPCs through the normal daemon cancel path.
func (m *Manager) observe(d *device, data []byte) bool {
	var e struct {
		Event   string `json:"event"`
		Payload struct {
			Session string `json:"session_id"`
			Reason  string `json:"reason"`
			TabID   uint64 `json:"tab_id"`
		} `json:"payload"`
	}
	if json.Unmarshal(data, &e) != nil {
		return false
	}
	if e.Event != "session.user_interrupt" && e.Event != "session.window_closed" && e.Event != "session.ended" {
		return false
	}
	if e.Event == "session.ended" && (e.Payload.Reason != "user_moved_tab" || e.Payload.TabID == 0) {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.tasks {
		if t.id != "" && t.id == e.Payload.Session {
			if e.Event == "session.window_closed" && t.stopping {
				continue
			}
			pauseTask(t)
			if e.Event == "session.window_closed" || e.Event == "session.ended" {
				t.id = ""
			}
		}
	}
	return e.Event == "session.user_interrupt"
}

type rpcReply struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

func rpc(ctx context.Context, d *device, method string, params any) (json.RawMessage, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(d.runtime.home, "run", "daemon.sock"))
	if err != nil {
		return nil, errors.New("BrowserSkill daemon unavailable")
	}
	defer func() { _ = conn.Close() }()
	timeout := 35 * time.Second
	if IsHumanStep(strings.TrimPrefix(method, "tool.")) {
		timeout = HumanStepTimeout
	}
	deadline := time.Now().Add(timeout)
	if t, ok := ctx.Deadline(); ok {
		deadline = t
	}
	_ = conn.SetDeadline(deadline)
	bytes := make([]byte, 12)
	if _, err = rand.Read(bytes); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(bytes)
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if err = json.NewEncoder(conn).Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxFrame)).ReadBytes('\n')
	if err != nil {
		if method != "cancel" {
			cancelRPC(d, id)
		}
		return nil, errors.New("browser command interrupted or timed out; do not replay actions automatically")
	}
	var reply rpcReply
	if json.Unmarshal(line, &reply) != nil {
		return nil, errors.New("invalid BrowserSkill response")
	}
	if reply.ID != id {
		// The daemon answers unrecognized request methods with an uncorrelated
		// protocol error. This socket carries only one request; preserve the
		// actionable version mismatch without accepting other mismatched replies.
		if reply.ID == "0" && reply.Error != nil && reply.Error.Code == "protocol_error" {
			return nil, &RPCError{
				Code: "daemon_incompatible",
				Message: "BrowserSkill daemon rejected the request protocol; " +
					"rebuild bsk and the extension from the same pinned source baseline",
			}
		}
		return nil, errors.New("invalid BrowserSkill response ID")
	}
	if reply.Error != nil {
		// A dialog response suspends the original operation in 2.0. Cancel
		// that RPC before releasing its handle, leaving the decision to the user.
		if reply.Error.Code == "dialog_pending" && method != "cancel" {
			cancelRPC(d, id)
		}
		reply.Error.BoundDetails()
		return nil, reply.Error
	}
	return reply.Result, nil
}

func cancelRPC(d *device, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = rpc(ctx, d, "cancel", map[string]any{"rpc_id": id})
}

// checkLastTabClose prevents Chrome from removing the Agent Window as a side
// effect of closing its final tab. Creating a placeholder here would revoke the
// caller's shared-control receipt, so the caller must create it explicitly and
// synchronize the original target before choosing the close action.
func checkLastTabClose(ctx context.Context, d *device, session string, tabID any) error {
	target, ok := numericID(tabID)
	if !ok {
		return nil // The extension reports the invalid parameter itself.
	}
	list, err := rpc(ctx, d, "tool.tab_list", map[string]any{"session_id": session, "scope": "agent"})
	if err != nil {
		return err
	}
	var listed struct {
		Tabs []struct {
			ID float64 `json:"tab_id"`
		} `json:"tabs"`
	}
	if json.Unmarshal(list, &listed) != nil {
		return errors.New("invalid BrowserSkill tab list")
	}
	if len(listed.Tabs) == 1 && listed.Tabs[0].ID == target {
		return &RPCError{
			Code: "permission_denied",
			Message: "Before closing the last tab, create an about:blank task tab, then cooperate sync " +
				"with the original tab_id and inspect its state before closing it",
			Data: json.RawMessage(`{"reason":"last_tab_requires_placeholder","effect_state":"none"}`),
		}
	}
	return nil
}

func numericID(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

var methods = map[string]bool{
	"cooperate":           true,
	"snapshot":            true,
	"observe":             true,
	"navigate":            true,
	"navigate_back":       true,
	"navigate_forward":    true,
	"reload":              true,
	"click":               true,
	"fill":                true,
	"press":               true,
	"hover":               true,
	"wheel":               true,
	"scroll_to":           true,
	"select":              true,
	"tab_list":            true,
	"tab_create":          true,
	"tab_select":          true,
	"tab_close":           true,
	"tab_borrow":          true,
	"tab_return":          true,
	"get_html":            true,
	"evaluate":            true,
	"screenshot":          true,
	"focus":               true,
	"blur":                true,
	"console":             true,
	"network":             true,
	"wait_for_navigation": true,
	"wait_ms":             true,
	"window_resize":       true,
	"emulate":             true,
	"request_help":        true,
}

// 2.0 expands CLI aliases from its session cache. The gateway returns the
// extension's original IDs, so these aliases are never caller evidence here.
var cliReceiptAlias = regexp.MustCompile(`^[co][1-9][0-9]*$`)

func missingControlReceipt(method string, params map[string]any) bool {
	contextID, _ := params["context_id"].(string)
	observationID, _ := params["observation_id"].(string)
	contextID = strings.TrimSpace(contextID)
	if cliReceiptAlias.MatchString(contextID) || cliReceiptAlias.MatchString(strings.TrimSpace(observationID)) {
		return true
	}
	if contextID != "" {
		return false
	}
	// The daemon can inject a target context, but never an observation.
	// A bare navigation, close or viewport operation needs both on a live
	// page. Only the extension knows if this tab is blank or needs recovery.
	switch method {
	case "navigate", "navigate_back", "navigate_forward", "reload", "tab_close", "window_resize", "emulate":
		return params["observation_id"] != nil || params["expect"] != nil || params["depends_on"] != nil
	case "observe":
		return params["probe_hover"] == true
	case "click", "fill", "press", "hover", "wheel", "scroll_to", "select", "evaluate", "focus", "blur":
		return true
	}
	return false
}

// Sync may automatically release an idle hold in 2.0. Read the same tab's
// status first so a browser-side Hold still requires explicit hand-back.
func controlHeld(ctx context.Context, d *device, id string, tabID any) (bool, error) {
	params := map[string]any{"session_id": id, "action": "status"}
	if tabID != nil {
		params["tab_id"] = tabID
	}
	raw, err := rpc(ctx, d, "tool.cooperate", params)
	if err != nil {
		return false, err
	}
	var control struct {
		Stopped bool `json:"stopped"`
		State   struct {
			Mode string `json:"mode"`
		} `json:"state"`
	}
	if err := json.Unmarshal(raw, &control); err != nil {
		return false, err
	}
	return control.Stopped || control.State.Mode == "held", nil
}

// Call serializes authorized automation commands within a conversation task.
func (m *Manager) Call(
	ctx context.Context,
	s Scope,
	session, method string,
	params map[string]any,
) (json.RawMessage, error) {
	if result, remote, err := m.route(ctx, s, session, "call", method, params); remote || err != nil {
		return result, err
	}
	if !methods[method] {
		return nil, errors.New("unsupported BrowserSkill tool")
	}
	d := m.get(s)
	if d == nil {
		return nil, errors.New("local browser is not paired")
	}
	// Serialize automation only; preview traffic has a separate UI channel.
	d.mu.Lock()
	target := d.tasks[session]
	if target == nil {
		d.mu.Unlock()
		return nil, errors.New("select a browser task first")
	}
	if target.commands == nil {
		target.commands = make(chan struct{}, 1)
	}
	gate := target.commands
	epoch := target.epoch
	d.mu.Unlock()
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-gate }()
	d.mu.Lock()
	t := d.tasks[session]
	if t == nil || t != target || !t.selected {
		d.mu.Unlock()
		return nil, errors.New("local browser task ended; wait for a new user turn")
	}
	if d.conn == nil || !d.ready || time.Now().After(d.expires) {
		d.mu.Unlock()
		return nil, errors.New("local browser is offline; keep Chrome and the extension open for reconnection")
	}
	if t.paused || t.stopping || t.epoch != epoch {
		d.mu.Unlock()
		return nil, pausedError()
	}
	if t.id == "" {
		d.mu.Unlock()
		if err := m.Control(ctx, s, session, "auto_start"); err != nil {
			return nil, err
		}
		d.mu.Lock()
		// Recheck after session creation: pause, deletion or disconnect may have
		// happened while the extension was opening the task window.
		if d.tasks[session] != t || !t.selected || t.paused || t.id == "" || d.conn == nil || !d.ready ||
			time.Now().After(d.expires) {
			d.mu.Unlock()
			return nil, errors.New("local browser was interrupted; ask the user to resume")
		}
	}
	if missingControlReceipt(method, params) {
		d.mu.Unlock()
		return nil, &RPCError{
			Code:    "permission_denied",
			Message: "Inspect the cooperate sync result and pass its context_id and any required observation_id",
			Data:    json.RawMessage(`{"reason":"cooperation_sync_required","effect_state":"none"}`),
		}
	}
	// A script with expect can bypass the upstream observation check in
	// target mode. Strict mode already consumes its context on every action.
	if method == "evaluate" && !t.strictControl {
		if observation, _ := params["observation_id"].(string); strings.TrimSpace(observation) == "" {
			d.mu.Unlock()
			return nil, &RPCError{
				Code: "permission_denied", Message: "Pass the original observation_id from cooperate sync for scripts",
				Data: json.RawMessage(`{"reason":"observation_required","effect_state":"none"}`),
			}
		}
	}
	t.idle = false
	t.action, t.actionStarted, t.actionFinished, t.lastError = method, time.Now(), time.Time{}, ""
	if method == "navigate" {
		requestedURL, _ := params["url"].(string)
		t.pageURL = statusPageURL(requestedURL)
	}
	if method == "tab_select" || method == "tab_close" || method == "tab_return" {
		t.pageURL = ""
	}
	id := t.id
	callCtx, cancel := context.WithCancel(ctx)
	t.nextCall++
	callID := t.nextCall
	if t.calls == nil {
		t.calls = map[uint64]context.CancelFunc{}
	}
	t.calls[callID] = cancel
	helping := IsHumanStep(method)
	if helping {
		t.helpCalls++
		t.helpPrompt, _ = params["prompt"].(string)
	}
	d.mu.Unlock()
	defer func() {
		cancel()
		d.mu.Lock()
		delete(t.calls, callID)
		if helping {
			t.helpCalls--
			t.helpPrompt = ""
		}
		d.mu.Unlock()
	}()
	clean := map[string]any{}
	for k, v := range params {
		if k != "session_id" && k != "browser_instance_id" {
			clean[k] = v
		}
	}
	// Reading page content does not require every image, ad and subframe to load.
	// Callers can explicitly request load/networkidle for a page that needs it.
	switch method {
	case "cooperate":
		if clean["action"] == "sync" {
			if _, supplied := clean["control_policy"]; !supplied {
				clean["control_policy"] = "auto"
			}
		}
	case "navigate", "navigate_back", "navigate_forward", "reload":
		if _, supplied := clean["wait_until"]; !supplied {
			clean["wait_until"] = "domcontentloaded"
		}
	}
	if method == "request_help" {
		// A model-proposed page predicate is not evidence that the human step
		// finished (e.g. login pages can already contain "History"). Require
		// the user's explicit Continue action, including for legacy callers.
		delete(clean, "completion_criteria")
	}
	// wait_ms is a daemon-local timer. Its only accepted field is duration_ms.
	if method != "wait_ms" {
		clean["session_id"] = id
	}
	if helping {
		// Keep all transports inside the same bounded human-wait budget.
		if method == "tab_borrow" {
			// Borrow confirmation uses a distinct protocol field. timeout_ms is
			// ignored by this method, leaving the extension's shorter default.
			clean["confirmation_timeout_ms"] = humanTimeoutMS(clean["confirmation_timeout_ms"])
			delete(clean, "timeout_ms")
		} else {
			clean["timeout_ms"] = humanTimeoutMS(clean["timeout_ms"])
		}
	}
	var result json.RawMessage
	var err error
	syncing := method == "cooperate" && clean["action"] == "sync"
	if syncing {
		var held bool
		held, err = controlHeld(callCtx, d, id, clean["tab_id"])
		if err == nil && held {
			err = &RPCError{
				Code: "permission_denied", Message: "Return control in the BrowserSkill browser overlay before syncing",
				Data: json.RawMessage(`{"reason":"control_held","effect_state":"none"}`),
			}
		}
	}
	if method == "tab_close" {
		err = checkLastTabClose(callCtx, d, id, clean["tab_id"])
	}
	if err == nil {
		result, err = rpc(callCtx, d, "tool."+method, clean)
	}
	if method == "request_help" && err == nil {
		var help struct {
			Outcome string `json:"outcome"`
		}
		if json.Unmarshal(result, &help) != nil || (help.Outcome != "continued" && help.Outcome != "completed") {
			d.mu.Lock()
			pauseTask(t)
			d.mu.Unlock()
		}
	}
	if sessionGone(err) {
		d.mu.Lock()
		if t.id == id {
			t.id = ""
			pauseTask(t)
		}
		d.mu.Unlock()
	}
	if interruptedCommand(err) {
		d.mu.Lock()
		pauseTask(t)
		d.mu.Unlock()
	}
	d.mu.Lock()
	t.actionFinished = time.Now()
	var page struct {
		URL      string          `json:"url"`
		FinalURL string          `json:"final_url"`
		Error    string          `json:"error_text"`
		OK       *bool           `json:"ok"`
		Failure  json.RawMessage `json:"error"`
		Policy   string          `json:"control_policy"`
	}
	if json.Unmarshal(result, &page) == nil {
		if syncing && err == nil && t.id == id {
			t.strictControl = page.Policy == "strict"
		}
		if page.FinalURL != "" {
			t.pageURL = statusPageURL(page.FinalURL)
		} else if page.URL != "" {
			t.pageURL = statusPageURL(page.URL)
		}
	}
	if err != nil {
		t.lastError = err.Error()
	} else if NavigationIncomplete(method, result) {
		t.lastError = page.Error
		if t.lastError == "" {
			t.lastError = "Navigation did not reach the requested loading phase. " +
				"Observe the current page before continuing."
		}
	} else if method == "evaluate" && page.OK != nil && !*page.OK {
		var failure struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(page.Failure, &failure)
		t.lastError = failure.Text
	}
	if len(t.lastError) > 1200 {
		t.lastError = string([]rune(t.lastError)[:min(len([]rune(t.lastError)), 1200)])
	}
	d.mu.Unlock()
	return result, err
}

func interruptedCommand(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) &&
		(rpcErr.Code == "timeout" || rpcErr.Code == "cancelled" || rpcErr.Code == "user_aborted" ||
			rpcErr.Code == "dialog_pending") {
		return true
	}
	return strings.Contains(err.Error(), "user_aborted") ||
		strings.Contains(err.Error(), "interrupted or timed out") ||
		strings.Contains(err.Error(), "unfinished command")
}

func sessionGone(err error) bool {
	return err != nil && err.Error() == "not_found: session not registered or already stopped"
}

func pauseTask(t *task) {
	t.paused = true
	t.epoch++
	for _, cancel := range t.calls {
		cancel()
	}
}

// Control selects, starts, pauses, resumes or ends a conversation task.
func (m *Manager) Control(ctx context.Context, s Scope, session, action string) error {
	if _, remote, err := m.route(ctx, s, session, "control", action, nil); remote || err != nil {
		return err
	}
	d := m.get(s)
	if d == nil && action == "select" && m.Enabled() && s.valid() {
		var err error
		d, err = m.ensureDevice(ctx, s)
		if err != nil {
			return err
		}
	}
	if d == nil && action == "stop" && m.store != nil {
		return m.store.clearTask(ctx, s, session)
	}
	if d == nil && action == "pause" {
		// Idle devices are evicted; nothing runs and durable tasks reload paused.
		return nil
	}
	if d == nil {
		return errors.New("pair a browser first")
	}
	if action == "stop" {
		return m.stopTask(ctx, s, session, d, false)
	}
	d.mu.Lock()
	t := d.tasks[session]
	if action == "auto_start" && (t == nil || !t.selected || t.paused || t.forgotten) {
		d.mu.Unlock()
		return errors.New("local browser is not selected or is paused; ask the user to resume")
	}
	if t == nil {
		if len(d.tasks) >= 64 {
			d.mu.Unlock()
			return errors.New("end an existing browser task before starting another")
		}
		t = &task{}
		d.tasks[session] = t
	}
	if action == "pause" {
		pauseTask(t)
		d.mu.Unlock()
		return nil
	}
	if action != "start" && action != "resume" && action != "stop" && action != "select" && action != "auto_start" {
		d.mu.Unlock()
		return errors.New("invalid browser control")
	}
	if t.forgotten || t.stopping {
		d.mu.Unlock()
		return errors.New("browser conversation was deleted or its task is ending")
	}
	if action == "select" {
		// Re-selecting a tab never clears an interruption or resumes a task.
		t.selected = true
		d.mu.Unlock()
		return nil
	}
	if action == "auto_start" && t.id != "" {
		d.mu.Unlock()
		return nil
	}
	if t.starting {
		d.mu.Unlock()
		return errors.New("browser task lifecycle is busy")
	}
	if d.conn == nil || !d.ready || time.Now().After(d.expires) {
		d.mu.Unlock()
		return errors.New("browser is disconnected")
	}
	if len(t.calls) > 0 {
		d.mu.Unlock()
		return errors.New("pause and wait for the current operation before changing the task")
	}
	id := t.id
	generation := d.generation
	browserID := d.browserID
	t.starting = true
	t.selected = true
	if action == "auto_start" {
		// The first queued command creates the session on behalf of the whole
		// queue. Only a user interruption/resume invalidates queued commands.
		t.paused = true
	} else {
		pauseTask(t)
	}
	epoch := t.epoch
	lifecycleCtx, lifecycleCancel := context.WithCancel(ctx)
	t.lifecycleCancel = lifecycleCancel
	defer lifecycleCancel()
	d.mu.Unlock()
	method := "session.start"
	params := map[string]any{"focused": false, "browser_instance_id": browserID}
	if id != "" {
		// A passive observe also restores the official control toolbar, which
		// a browser-side stop hides. It does not release the user's hold.
		method = "tool.observe"
		params = map[string]any{"session_id": id}
	}
	// Persist before creating a window: a crash can never forget an active task.
	if err := m.store.markTask(ctx, s, session); err != nil {
		d.mu.Lock()
		t.starting = false
		t.lifecycleCancel = nil
		d.mu.Unlock()
		return err
	}
	result, err := rpc(lifecycleCtx, d, method, params)
	// A cancel acknowledgement can precede the extension's terminal response.
	// Only the passive resume read may be retried while that response drains.
	drainUntil := time.Now().Add(2 * time.Second)
	for method == "tool.observe" && err != nil &&
		strings.Contains(err.Error(), "unfinished command") && time.Now().Before(drainUntil) {
		select {
		case <-lifecycleCtx.Done():
			err = lifecycleCtx.Err()
		case <-time.After(50 * time.Millisecond):
			result, err = rpc(lifecycleCtx, d, method, params)
		}
		if lifecycleCtx.Err() != nil {
			break
		}
	}
	if id != "" && action == "resume" {
		var held bool
		if err == nil {
			held, err = controlHeld(lifecycleCtx, d, id, nil)
		}
		if held {
			err = &RPCError{
				Code: "task_paused",
				Message: "Resume control in the BrowserSkill browser overlay first, " +
					"then click Continue operation in the conversation preview",
			}
		}
		// Chrome error pages cannot supply frames even for status. The user
		// explicitly resumed. The extension still checks recovery operations.
		var rpcErr *RPCError
		var failure struct {
			Reason string `json:"reason"`
		}
		if errors.As(err, &rpcErr) && rpcErr.Code == "permission_denied" &&
			json.Unmarshal(rpcErr.Data, &failure) == nil && failure.Reason == "page_load_failed" {
			err = nil
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t.starting = false
	t.lifecycleCancel = nil
	if err != nil {
		if sessionGone(err) && t.id == id {
			t.id = ""
		}
		return err
	}
	if d.generation != generation {
		return errors.New("browser connection changed; start a new task explicitly")
	}
	if id == "" {
		var reply struct {
			ID        string `json:"session_id"`
			BrowserID string `json:"browser_instance_id"`
		}
		if json.Unmarshal(result, &reply) != nil || reply.ID == "" || reply.BrowserID != browserID {
			return errors.New("invalid task response")
		}
		t.id = reply.ID
		t.strictControl = false
	}
	if t.epoch == epoch {
		t.paused = false
		t.idle = false
	}
	return nil
}

// Preview is read-only and remains available while the user has paused actions.
func (m *Manager) Preview(ctx context.Context, s Scope, session string) (json.RawMessage, error) {
	if result, remote, err := m.route(ctx, s, session, "preview", "", nil); remote || err != nil {
		return result, err
	}
	d := m.get(s)
	if d == nil {
		return nil, errors.New("browser unavailable")
	}
	d.mu.Lock()
	t := d.tasks[session]
	if t == nil || t.id == "" || d.conn == nil || !d.ready || time.Now().After(d.expires) {
		d.mu.Unlock()
		return nil, errors.New("browser unavailable")
	}
	if len(t.previewData) > 0 && (t.idle || time.Since(t.previewAt) < 900*time.Millisecond) {
		cached := append(json.RawMessage(nil), t.previewData...)
		d.mu.Unlock()
		return cached, nil
	}
	if t.idle {
		d.mu.Unlock()
		return nil, errors.New("browser task is idle; no preview captured yet")
	}
	if t.previewBusy {
		d.mu.Unlock()
		return nil, errors.New("preview capture in progress")
	}
	t.previewBusy = true
	id := t.id
	d.mu.Unlock()
	defer func() { d.mu.Lock(); t.previewBusy = false; d.mu.Unlock() }()
	frame, err := m.callUI(ctx, s, session, "ui.task_preview")
	if err != nil {
		return nil, err
	}
	var capture struct {
		Image  string `json:"image_base64"`
		Format string `json:"format"`
	}
	if json.Unmarshal(frame, &capture) != nil || capture.Image == "" || capture.Format != "jpeg" {
		return nil, errors.New("invalid preview frame")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if t.id != id || !d.ready || d.tasks[session] != t {
		return nil, errors.New("browser task changed during capture")
	}
	t.previewAt = time.Now()
	t.previewData = append(json.RawMessage(nil), frame...)
	return frame, nil
}

// ForgetAll prevents further agent calls when all of a member's conversations are deleted.
// BrowserSkill performs the actual tab-return/Agent Window cleanup.
func (m *Manager) ForgetAll(s Scope) {
	if m == nil || m.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := m.store.tasks(ctx, s)
	if err != nil {
		return
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Session)
	}
	m.Forget(s, ids)
}

// Forget stops and removes the specified deleted conversations' browser tasks.
func (m *Manager) Forget(s Scope, sessions []string) {
	if m == nil || m.store == nil {
		return
	}
	// Deletion can arrive at any app replica. Forward cleanup to the live owner.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, session := range sessions {
		if _, remote, err := m.route(ctx, s, session, "forget", "", nil); remote || err != nil {
			if err == nil {
				_ = m.store.clearTask(ctx, s, session)
			}
			continue
		}
		m.forgetLocal(s, []string{session})
	}
}

func (m *Manager) forgetLocal(s Scope, sessions []string) {
	d := m.get(s)
	if d == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, session := range sessions {
			_ = m.store.clearTask(ctx, s, session)
		}
		return
	}
	d.mu.Lock()
	forgotten := make(map[string]*task)
	for _, session := range sessions {
		if t := d.tasks[session]; t != nil {
			pauseTask(t)
			t.selected = false
			t.forgotten = true
			forgotten[session] = t
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = m.store.clearTask(ctx, s, session)
			cancel()
		}
	}
	d.mu.Unlock()
	for session, original := range forgotten {
		go func(session string, original *task) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			// A session.start already in flight can still create a window. Wait
			// for its ID and cancellation cleanup before asking upstream to stop.
			var id string
			var generation uint64
			for {
				d.mu.Lock()
				if d.tasks[session] != original {
					d.mu.Unlock()
					return
				}
				busy := original.starting || len(original.calls) > 0
				id, generation = original.id, d.generation
				d.mu.Unlock()
				if !busy {
					break
				}
				select {
				case <-ctx.Done():
					return // Retain the tombstone; native session idle cleanup remains active.
				case <-time.After(50 * time.Millisecond):
				}
			}
			if id != "" {
				if err := stopBrowserSession(ctx, d, session, original, id, generation); err != nil {
					return
				}
			}
			d.mu.Lock()
			if t := d.tasks[session]; t == original && (t.id == id || t.id == "") {
				if err := m.store.clearTask(ctx, s, session); err == nil {
					delete(d.tasks, session)
				}
			}
			d.mu.Unlock()
		}(session, original)
	}
}
