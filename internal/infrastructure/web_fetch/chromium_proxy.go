package web_fetch

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/utils"
)

// startChromiumSSRFProxy starts an ephemeral loopback HTTP/CONNECT proxy that
// enforces WeKnora's SSRF outbound policy on every TCP dial made by headless
// Chromium. Routing Chromium through this proxy with --proxy-bypass-list=<-loopback>
// blocks literal-IP redirects (e.g. 169.254.169.254, 127.0.0.1, RFC1918),
// DNS rebinding, restricted ports, and ambient HTTP_PROXY/HTTPS_PROXY bypasses.
func startChromiumSSRFProxy(ctx context.Context) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("listen chromium ssrf proxy: %w", err)
	}

	transport := utils.NewSSRFSafeTransport(utils.SSRFSafeHTTPClientConfig{})
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				handleChromiumProxyConnect(ctx, w, r)
				return
			}
			handleChromiumProxyHTTP(transport, w, r)
		}),
	}

	go func() {
		_ = srv.Serve(ln)
	}()

	closeFn := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		transport.CloseIdleConnections()
	}
	return ln.Addr().String(), closeFn, nil
}

func handleChromiumProxyConnect(parentCtx context.Context, w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		return
	}
	if err := utils.CheckSSRFWhitelistOnly(host); err != nil {
		http.Error(w, "blocked by SSRF policy", http.StatusForbidden)
		return
	}
	dialCtx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	upstream, err := utils.SSRFSafeDialContext(dialCtx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		http.Error(w, "blocked by SSRF policy", http.StatusForbidden)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, buf, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = upstream.Close() }()

	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}

	errCh := make(chan error, 2)
	go func() {
		_, cpErr := io.Copy(upstream, buf)
		errCh <- cpErr
	}()
	go func() {
		_, cpErr := io.Copy(clientConn, upstream)
		errCh <- cpErr
	}()
	select {
	case <-parentCtx.Done():
	case <-errCh:
	}
}

func handleChromiumProxyHTTP(transport *http.Transport, w http.ResponseWriter, r *http.Request) {
	targetURL := r.URL.String()
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		http.Error(w, "unsupported proxy scheme", http.StatusForbidden)
		return
	}
	if err := utils.CheckSSRFWhitelistOnly(r.URL.Hostname()); err != nil {
		http.Error(w, "blocked by SSRF policy", http.StatusForbidden)
		return
	}
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authenticate")
	outReq.Header.Del("Proxy-Authorization")

	resp, err := transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "blocked by SSRF policy", http.StatusForbidden)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxAgentBodySize+1))
}
