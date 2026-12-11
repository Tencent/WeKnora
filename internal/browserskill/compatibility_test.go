package browserskill

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestBrowserSkillReleaseMatchesCurrentExtension(t *testing.T) {
	data, err := os.ReadFile("../../scripts/browserskill-release.json")
	require.NoError(t, err)
	var release struct {
		Version   string `json:"version"`
		Extension struct {
			Version      string `json:"version"`
			SourceCommit string `json:"source_commit"`
		} `json:"extension"`
		Daemon struct {
			SourceCommit string `json:"source_commit"`
		} `json:"daemon"`
	}
	require.NoError(t, json.Unmarshal(data, &release))
	// BrowserSkill 0.6.0 speaks protocol 2.0. The previous 0.4.1 pin with
	// protocol 1.8 rejected the current public extension on every reconnect.
	require.Equal(t, "0.6.0", release.Version)
	require.Equal(t, "0.6.0", release.Extension.Version)
	require.Equal(t, "84e3a245ad27e0482ec2763d623ac6e0fd885f92", release.Extension.SourceCommit)
	require.Equal(t, release.Extension.SourceCommit, release.Daemon.SourceCommit)
}

func TestProtocolMajorMismatchIsReportedInAccountStatus(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var handshake struct {
			ID string `json:"id"`
		}
		if conn.ReadJSON(&handshake) != nil {
			return
		}
		_ = conn.WriteJSON(map[string]any{
			"id": handshake.ID,
			"error": map[string]any{
				"code":    "protocol_error",
				"message": "protocol major mismatch (peer=2.0, local=1.8)",
			},
		})
	}))
	defer upstream.Close()
	parsed, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(parsed.Port())
	require.NoError(t, err)

	m := NewManager(testStore(t))
	m.binary = "fake-bsk"
	m.daemon = &daemon{port: port, done: make(chan struct{}), home: t.TempDir()}
	server := httptest.NewServer(m)
	defer server.Close()
	scope := Scope{1, "compatibility"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	link, err := m.Pair(ctx, scope, server.URL)
	require.NoError(t, err)
	link = redeemTestPair(ctx, t, m, link)
	parts := strings.Split(link, "#")
	conn, _, err := (&websocket.Dialer{
		Subprotocols: []string{AuthProtocol + parts[1]},
	}).Dial(
		parts[0],
		http.Header{"Origin": []string{"chrome-extension://" + strings.Repeat("a", 32)}},
	)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.WriteJSON(map[string]any{
		"id": "hs-new-extension", "method": "system.handshake", "params": map[string]any{
			"client": "browser-skill-extension", "version": "0.6.0",
			"protocol_version": "2.0", "min_compatible_protocol": "2.0",
			"instance_id": "compat", "label": "Compatibility",
			"browser": map[string]string{"name": "chrome", "version": "125"},
		},
	}))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	var rejection struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, conn.ReadJSON(&rejection))
	require.Contains(t, rejection.Error.Message, "protocol major mismatch")
	require.Eventually(t, func() bool {
		account, err := m.Account(ctx, scope)
		return err == nil && account.ExtensionVersion == "0.6.0" &&
			strings.Contains(account.LastError, "protocol major mismatch")
	}, 2*time.Second, 20*time.Millisecond)
	account, err := m.Account(ctx, scope)
	require.NoError(t, err)
	require.False(t, account.Connected)
	require.Contains(t, account.LastError, "peer=2.0")
	require.Contains(t, account.LastError, "local=1.8")
}
