package web_fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestChromiumSSRFProxyBlocksLoopbackAndMetadata(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal-secret"))
	}))
	defer internal.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	proxyAddr, closeProxy, err := startChromiumSSRFProxy(ctx)
	if err != nil {
		t.Fatalf("startChromiumSSRFProxy failed: %v", err)
	}
	defer closeProxy()

	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		t.Fatalf("parse proxy url: %v", err)
	}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}

	for _, target := range []string{
		internal.URL,
		"http://169.254.169.254/latest/meta-data/",
		"http://127.0.0.1:8080/health",
	} {
		resp, err := client.Get(target)
		if err != nil {
			// Blocking CONNECT or refusing the connection is also acceptable.
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("target %s: expected 403 Forbidden from SSRF proxy, got %d", target, resp.StatusCode)
		}
	}
}
