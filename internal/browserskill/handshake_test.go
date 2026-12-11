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

func TestExtensionPathFallsBackToNewestSiblingArchive(t *testing.T) {
	dir := t.TempDir()
	writeArchive := func(name string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("zip"), 0o600))
	}
	writeArchive("browser-skill-weknora-0.6.0.zip")
	writeArchive("browser-skill-weknora-0.4.1.zip")
	writeArchive("browser-skill-weknora-0.10.0.zip")
	writeArchive("browser-skill-weknora-unversioned.zip")
	writeArchive("unrelated.zip")
	t.Setenv("BROWSERSKILL_EXTENSION_PATH", filepath.Join(dir, "browser-skill-weknora-0.5.0.zip"))
	require.Equal(t, filepath.Join(dir, "browser-skill-weknora-0.10.0.zip"), extensionPath(),
		"the newest release archive wins over the missing configured path")
}

func TestExtensionPathPrefersConfiguredArchive(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "custom", "pairing.zip")
	require.NoError(t, os.MkdirAll(filepath.Dir(configured), 0o700))
	require.NoError(t, os.WriteFile(configured, []byte("zip"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "browser-skill-weknora-0.6.0.zip"), []byte("zip"), 0o600))
	t.Setenv("BROWSERSKILL_EXTENSION_PATH", configured)
	require.Equal(t, configured, extensionPath())
}

func TestExtensionPathEmptyWithoutAnyArchive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROWSERSKILL_EXTENSION_PATH", filepath.Join(dir, "browser-skill-weknora-0.6.0.zip"))
	require.Empty(t, extensionPath())
}

func TestOlderExtensionArchiveOrdering(t *testing.T) {
	name := func(version string) string {
		return "browser-skill-weknora-" + version + ".zip"
	}
	require.True(t, olderExtensionArchive(name("0.4.1"), name("0.6.0")))
	require.True(t, olderExtensionArchive(name("0.6.0"), name("0.10.0")), "numeric, not lexical")
	require.False(t, olderExtensionArchive(name("0.6.0"), name("0.6")))
	require.True(t, olderExtensionArchive(name("unversioned"), name("0.6.0")))
	require.False(t, olderExtensionArchive(name("0.6.0"), name("unversioned")))
	require.False(t, olderExtensionArchive(name("0.6.0"), name("0.6.0")))
}
