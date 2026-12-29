package browserskill

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// newWSClient opens one connected websocket pair. The returned client conn is
// the endpoint tests hand to gateway helpers; peer is the other side.
func newWSClient(t *testing.T) (client, peer *websocket.Conn) {
	t.Helper()
	ready := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		ready <- conn
	}))
	t.Cleanup(server.Close)
	url := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	upgraded := <-ready
	t.Cleanup(func() { _ = upgraded.Close() })
	return conn, upgraded
}

func TestRelayHandshakePropagatesDaemonRejection(t *testing.T) {
	conn, extensionPeer := newWSClient(t)
	up, daemonPeer := newWSClient(t)

	go func() {
		_ = extensionPeer.WriteJSON(map[string]any{
			"id": "hs-1", "method": "system.handshake",
			"params": map[string]any{"version": "0.6.0", "protocol_version": "2.0"},
		})
	}()

	rejection := map[string]any{
		"id": "hs-1",
		"error": map[string]any{
			"code":    "version_too_old",
			"message": "protocol major mismatch (peer=2.0, local=1.8)",
			"data":    map[string]any{"peer_protocol_version": "2.0", "daemon_protocol_version": "1.8"},
		},
	}
	exchange := make(chan error, 1)
	var forwarded map[string]any
	go func() {
		if err := daemonPeer.ReadJSON(&forwarded); err != nil {
			exchange <- err
			return
		}
		exchange <- daemonPeer.WriteJSON(rejection)
	}()

	_, _, err := relayHandshake(conn, up, "instance")
	require.NoError(t, <-exchange)

	params, ok := forwarded["params"].(map[string]any)
	require.True(t, ok, "gateway must forward the handshake request")
	require.Equal(t, "instance", params["instance_id"], "the gateway owns the instance id")

	var rejected *handshakeReject
	require.ErrorAs(t, err, &rejected)
	require.ErrorContains(t, err, "version_too_old")
	require.ErrorContains(t, err, "protocol major mismatch (peer=2.0, local=1.8)")
	var frame map[string]any
	require.NoError(t, json.Unmarshal(rejected.frame, &frame))
	require.Nil(t, frame["result"], "the rejection frame must be relayed untouched")
	require.Equal(t, "hs-1", frame["id"], "the reply keeps the extension's rpc id")
}

func TestReportHandshakeRejectionForwardsFrameToExtension(t *testing.T) {
	conn, extensionPeer := newWSClient(t)
	frame := json.RawMessage(`{"id":"hs-1","error":{"code":"version_too_old",` +
		`"message":"protocol major mismatch (peer=2.0, local=1.8)"}}`)
	reportHandshakeRejection(conn, &handshakeReject{frame: frame})

	require.NoError(t, extensionPeer.SetReadDeadline(time.Now().Add(2*time.Second)))
	var forwarded map[string]any
	require.NoError(t, extensionPeer.ReadJSON(&forwarded))
	rejection, ok := forwarded["error"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "version_too_old", rejection["code"])
	require.Equal(t, "protocol major mismatch (peer=2.0, local=1.8)", rejection["message"])
}

func TestReportHandshakeRejectionIgnoresOtherHandshakeFailures(t *testing.T) {
	conn, extensionPeer := newWSClient(t)
	reportHandshakeRejection(conn, errors.New("BrowserSkill handshake failed"))

	require.NoError(t, extensionPeer.SetReadDeadline(time.Now().Add(150*time.Millisecond)))
	_, _, err := extensionPeer.ReadMessage()
	require.Error(t, err, "no frame may be forwarded for failures without a daemon rejection")
}

func TestHandshakeRejectErrorMessage(t *testing.T) {
	require.EqualError(t, &handshakeReject{frame: json.RawMessage(
		`{"id":"hs-1","error":{"code":"version_too_old","message":"nope"}}`)},
		"BrowserSkill handshake rejected: version_too_old: nope")
	require.EqualError(t, &handshakeReject{frame: json.RawMessage(`garbage`)},
		"BrowserSkill handshake rejected")
}

func TestBundledExtensionMatchesRelease(t *testing.T) {
	data, err := os.ReadFile("../../scripts/browserskill-release.json")
	require.NoError(t, err)
	var release struct {
		Extension struct {
			Version string `json:"version"`
		} `json:"extension"`
	}
	require.NoError(t, json.Unmarshal(data, &release))
	require.Equal(t, release.Extension.Version, bundledExtensionVersion)
}

func TestDownloadExtensionAfterUpgrade(t *testing.T) {
	old := "browser-skill-weknora-0.4.1.zip"
	current := "browser-skill-weknora-" + bundledExtensionVersion + ".zip"
	m := NewManager()
	m.binary = "bsk"
	t.Cleanup(m.Close)
	for _, tc := range []struct {
		name, configured string
		archives         []string
		want             string
	}{
		{"clean upgrade", old, []string{current}, current},
		{"in place", old, []string{old, current, "browser-skill-weknora-0.10.0.zip"}, current},
		{"old only", old, []string{old}, ""},
		{"missing pin", current, []string{old}, ""},
		{"custom", "custom.zip", []string{"custom.zip", current}, "custom.zip"},
		{"missing custom", "custom.zip", []string{current}, ""},
		{"disabled", "", []string{current}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, archive := range tc.archives {
				require.NoError(t, os.WriteFile(filepath.Join(dir, archive), []byte(archive), 0o600))
			}
			configured := tc.configured
			if configured != "" {
				configured = filepath.Join(dir, configured)
			}
			t.Setenv("BROWSERSKILL_EXTENSION_PATH", configured)
			status, err := m.Account(t.Context(), Scope{1, "用户"})
			require.NoError(t, err)
			require.Equal(t, tc.want != "", status.ExtensionAvailable)
			w := httptest.NewRecorder()
			m.DownloadExtension(w, httptest.NewRequest(http.MethodGet, "/api/v1/me/browser/extension", nil))
			if tc.want == "" {
				require.Equal(t, http.StatusNotFound, w.Code)
				return
			}
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, tc.want, w.Body.String())
		})
	}
}
