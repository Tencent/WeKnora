package securitycheck

import (
	"fmt"
	"go/ast"
	"strings"
	"testing"
)

// TestNoUnsafeOutboundClients prevents new code in internal/ from bypassing
// SSRF-pinned HTTP, WebSocket, and gRPC transports. Existing technical debt is
// strictly ratcheted so it can only shrink.
func TestNoUnsafeOutboundClients(t *testing.T) {
	files := parseGoTree(t, "internal")

	httpHelperHits := map[string][]string{}
	defaultTransportHits := map[string][]string{}
	wsDefaultDialerHits := map[string][]string{}
	grpcDialHits := map[string][]string{}
	larkWSHits := map[string][]string{}

	for _, gf := range files {
		if strings.HasPrefix(gf.relPath, "internal/utils/") {
			continue
		}
		httpPkgs := importAliases(gf.file, "net/http")
		wsPkgs := importAliases(gf.file, "github.com/gorilla/websocket")
		grpcPkgs := importAliases(gf.file, "google.golang.org/grpc")
		larkWSPkgs := importAliases(gf.file, "github.com/larksuite/oapi-sdk-go/v3/ws")

		ast.Inspect(gf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			line := gf.fset.Position(sel.Pos()).Line
			site := fmt.Sprintf("line %d: %s.%s", line, ident.Name, sel.Sel.Name)

			if httpPkgs[ident.Name] {
				switch sel.Sel.Name {
				case "Get", "Post", "PostForm", "Head":
					httpHelperHits[gf.relPath] = append(httpHelperHits[gf.relPath], site)
				case "DefaultClient", "DefaultTransport":
					defaultTransportHits[gf.relPath] = append(defaultTransportHits[gf.relPath], site)
				}
			}
			if wsPkgs[ident.Name] && sel.Sel.Name == "DefaultDialer" {
				if !strings.Contains(gf.src, "SSRFSafeDialContext") {
					wsDefaultDialerHits[gf.relPath] = append(wsDefaultDialerHits[gf.relPath], site)
				}
			}
			if grpcPkgs[ident.Name] && (sel.Sel.Name == "Dial" || sel.Sel.Name == "NewClient") {
				if !strings.Contains(gf.src, "SSRFSafeGRPCDialer") &&
					!strings.Contains(gf.src, "WithContextDialer") {
					grpcDialHits[gf.relPath] = append(grpcDialHits[gf.relPath], site)
				}
			}
			if larkWSPkgs[ident.Name] && sel.Sel.Name == "NewClient" {
				larkWSHits[gf.relPath] = append(larkWSHits[gf.relPath], site)
			}
			return true
		})
	}

	assertRatchetedViolations(
		t,
		"no-raw-http-helpers",
		"use utils.NewSSRFSafeHTTPClient instead of http.Get/Post/PostForm/Head",
		httpHelperHits,
		map[string]int{},
	)

	assertRatchetedViolations(
		t,
		"no-default-http-client-or-transport",
		"use utils.NewSSRFSafeHTTPClient / utils.NewSSRFSafeTransport instead of http.DefaultClient/DefaultTransport",
		defaultTransportHits,
		map[string]int{
			"internal/im/yunzhijia/adapter.go":            1,
			"internal/infrastructure/web_search/proxy.go": 1,
			"internal/sandbox/e2b_remote_client.go":       1,
			"internal/sandbox/envd_compat_transport.go":   1,
			"internal/sandbox/gateway_transport.go":       1,
		},
	)

	assertRatchetedViolations(
		t,
		"no-default-websocket-dialer",
		"construct websocket.Dialer with NetDialContext: utils.SSRFSafeDialContext",
		wsDefaultDialerHits,
		map[string]int{
			"internal/browserskill/manager.go":   1,
			"internal/im/yunzhijia/websocket.go": 1,
		},
	)

	assertRatchetedViolations(
		t,
		"no-unpinned-grpc-dial",
		"pass grpc.WithContextDialer(utils.SSRFSafeGRPCDialer) to grpc.Dial / grpc.NewClient",
		grpcDialHits,
		map[string]int{},
	)

	assertRatchetedViolations(
		t,
		"no-unpinned-larkws-client",
		"wrap or replace larkws HTTP bootstrap + WebSocket dialer with utils.SSRFSafeDialContext",
		larkWSHits,
		map[string]int{
			// Known P0 debt: larkws.NewClient uses unpinned HTTP + websocket.DefaultDialer.
			"internal/im/feishu/longconn.go": 1,
		},
	)
}

// TestModelImageResolverNoNewDiskFallback ratchets the raw os.ReadFile fallback
// in internal/models/api/images.go so no additional unguarded disk reads can be
// introduced and removing the existing fallback locks the count at 0.
func TestModelImageResolverNoNewDiskFallback(t *testing.T) {
	files := parseGoTree(t, "internal/models/api")
	hits := map[string][]string{}

	for _, gf := range files {
		if gf.relPath != "internal/models/api/images.go" {
			continue
		}
		osPkgs := importAliases(gf.file, "os")
		ast.Inspect(gf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || !osPkgs[ident.Name] {
				return true
			}
			if sel.Sel.Name == "ReadFile" || sel.Sel.Name == "Open" {
				line := gf.fset.Position(sel.Pos()).Line
				hits[gf.relPath] = append(hits[gf.relPath], fmt.Sprintf("line %d: os.%s", line, sel.Sel.Name))
			}
			return true
		})
	}

	assertRatchetedViolations(
		t,
		"model-image-resolver-fail-closed",
		"fail closed when LocalImageResolver returns false instead of falling back to os.ReadFile",
		hits,
		map[string]int{},
	)
}
