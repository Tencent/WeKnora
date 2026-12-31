package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/utils"
	ws "github.com/gorilla/websocket"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

func TestValidateFeishuWSURLBlocksPrivateAndMetadataTargets(t *testing.T) {
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	for _, bad := range []string{
		"ws://169.254.169.254/latest/meta-data",
		"wss://127.0.0.1:8080/ws",
		"ws://localhost:50051/ws",
		"http://open.feishu.cn/ws",
		"file:///etc/passwd",
	} {
		if _, err := validateFeishuWSURL(bad); err == nil {
			t.Errorf("validateFeishuWSURL(%q) succeeded, want SSRF/scheme rejection", bad)
		}
	}
}

func TestSafeLarkWSClientBlocksSSRFBootstrapAndReturnedWSURL(t *testing.T) {
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	// Bootstrap server returning a cloud metadata WebSocket URL.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"URL": "ws://169.254.169.254/latest/meta-data/?device_id=d1&service_id=1",
			},
		})
	}))
	defer srv.Close()

	// Without whitelist, bootstrap itself is blocked by SSRF guard.
	cli := newSafeLarkWSClient("app", "secret", srv.URL, dispatcher.NewEventDispatcher("", ""), &feishuLoggerAdapter{
		region: RegionFeishu, appID: "app",
	})
	if err := cli.connect(context.Background()); err == nil {
		t.Fatal("expected connect to non-whitelisted loopback bootstrap URL to fail")
	}

	// Even when bootstrap host is whitelisted, a returned metadata WS URL must be blocked.
	utils.SetSSRFWhitelistFromRaw("127.0.0.1/32")
	if err := cli.connect(context.Background()); err == nil || !strings.Contains(err.Error(), "SSRF") {
		t.Fatalf("expected metadata WS URL to be rejected by SSRF guard, got: %v", err)
	}
}

func TestSafeLarkWSClientConnectsAndClosesCleanlyWhenWhitelisted(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1/32")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	upgrader := ws.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var wsConnected atomic.Bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == larkws.GenEndpointUri {
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?device_id=dev1&service_id=42"
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"URL": wsURL,
					"ClientConfig": map[string]any{
						"PingInterval":      60,
						"ReconnectInterval": 60,
						"ReconnectNonce":    0,
						"ReconnectCount":    1,
					},
				},
			})
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wsConnected.Store(true)
		defer func() { _ = conn.Close() }()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	cli := newSafeLarkWSClient("app", "secret", srv.URL, dispatcher.NewEventDispatcher("", ""), &feishuLoggerAdapter{
		region: RegionFeishu, appID: "app",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := cli.connect(ctx); err != nil {
		t.Fatalf("connect() failed: %v", err)
	}
	if !wsConnected.Load() {
		t.Fatal("expected WebSocket server to receive handshake")
	}
	cli.Close()
}
