package router

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

// preAuthExactRoutes and preAuthRoutePrefixes declare every route intentionally
// registered BEFORE the global middleware.Auth middleware. Each listed surface
// either serves public health/docs/static assets or enforces its own dedicated
// authentication (IM webhook signatures, embed publish tokens, MCP endpoint
// bearer tokens, short-lived capability/WS tickets, or local loopback tokens).
//
// Any route added before middleware.Auth that is not listed here triggers an
// immediate startup panic in assertPreAuthRoutesAreReviewed.
var preAuthExactRoutes = map[string]bool{
	"GET /health":                                    true,
	"GET /swagger/*any":                              true,
	"GET /r/:token":                                  true,
	"HEAD /r/:token":                                 true,
	"GET /api/v1/embed-frame-policy":                 true,
	"GET /api/v1/im/callback/:channel_id":            true,
	"POST /api/v1/im/callback/:channel_id":           true,
	"GET /mcp/:endpoint_id":                          true,
	"POST /mcp/:endpoint_id":                         true,
	"DELETE /mcp/:endpoint_id":                       true,
	"GET /api/v1/sessions/:id/sandbox/terminal":      true,
	"GET /api/v1/sessions/:id/sandbox/desktop":       true,
	"GET /api/v1/local-browser/extension":            true,
	"POST /api/v1/local-browser/extension/authorize": true,
	"POST /api/v1/local-browser/internal":            true,
}

var preAuthRoutePrefixes = []string{
	"/api/v1/embed/:channel_id/",
}

// assertPreAuthRoutesAreReviewed must be invoked right before attaching the
// global middleware.Auth middleware in NewRouter. Every route already mounted
// on engine bypasses middleware.Auth, so it must appear in the reviewed
// pre-auth manifest above.
func assertPreAuthRoutesAreReviewed(routes gin.RoutesInfo) {
	var unreviewed []string
	for _, ri := range routes {
		if isReviewedPreAuthRoute(ri.Method, ri.Path) {
			continue
		}
		unreviewed = append(unreviewed, fmt.Sprintf("%s %s", ri.Method, ri.Path))
	}
	if len(unreviewed) > 0 {
		sort.Strings(unreviewed)
		panic("unreviewed route(s) registered before global Auth middleware: " + strings.Join(unreviewed, ", "))
	}
}

func isReviewedPreAuthRoute(method, routePath string) bool {
	if preAuthExactRoutes[method+" "+routePath] {
		return true
	}
	for _, prefix := range preAuthRoutePrefixes {
		if strings.HasPrefix(routePath, prefix) {
			return true
		}
	}
	// Static SPA routes served in Lite/embedded web mode (GET/HEAD on root or
	// frontend asset paths outside /api/).
	if (method == "GET" || method == "HEAD") && !strings.HasPrefix(routePath, "/api/") {
		if routePath == "/" || strings.HasPrefix(routePath, "/assets/") ||
			strings.HasPrefix(routePath, "/embed/") || strings.HasPrefix(routePath, "/favicon") {
			return true
		}
	}
	return false
}
