package router

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// routeRegistration is one route line collected from the router source:
// receiver variable, HTTP method, path and the guard constructors applied
// through the rbacGuards receiver `g`.
type routeRegistration struct {
	receiver string
	method   string
	path     string
	guards   []string
	file     string
	line     int
}

// key identifies a route independently of the file/line so the expected tables
// stay readable: `receiver METHOD "path"` (e.g. `chunks DELETE "/:knowledge_id"`).
func (r routeRegistration) key() string {
	return r.receiver + " " + r.method + " " + strconv.Quote(r.path)
}

func (r routeRegistration) hasGuard(prefix string) bool {
	for _, guard := range r.guards {
		if strings.HasPrefix(guard, prefix) {
			return true
		}
	}
	return false
}

// hasOwnedKBGuard reports whether the route still uses one of the
// OwnedKBOrAdmin-family guards (OwnedKBOrAdmin, ...FromKbIDParam,
// OwnedKnowledgeKBOrAdmin, OwnedChunkKBOrAdmin*, OwnedWikiKBOrAdmin). The agent
// ownership guards (OwnedAgentOrAdmin) are a different axis and do not match.
func (r routeRegistration) hasOwnedKBGuard() bool {
	for _, guard := range r.guards {
		if strings.HasPrefix(guard, "Owned") && strings.Contains(guard, "KBOrAdmin") {
			return true
		}
	}
	return false
}

// unwrapIdent returns the base identifier of an expression, walking through
// method calls and selectors (`kb.With(...).DELETE` -> "kb").
func unwrapIdent(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return unwrapIdent(e.X)
	case *ast.CallExpr:
		return unwrapIdent(e.Fun)
	case *ast.ParenExpr:
		return unwrapIdent(e.X)
	case *ast.IndexExpr:
		return unwrapIdent(e.X)
	default:
		return ""
	}
}

func httpMethodName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.SelectorExpr:
		name := e.Sel.Name
		if strings.HasPrefix(name, "Method") {
			return strings.ToUpper(strings.TrimPrefix(name, "Method"))
		}
		return strings.ToUpper(name)
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			if v, err := strconv.Unquote(e.Value); err == nil {
				return strings.ToUpper(v)
			}
		}
	}
	return ""
}

// guardNames extracts the rbacGuards constructors used on a route. Guards are
// always called as `g.Name(...)`; anything else (handlers, apiKey policies) is
// ignored.
func guardNames(args []ast.Expr) []string {
	var names []string
	for _, arg := range args {
		call, ok := arg.(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		if unwrapIdent(sel.X) != "g" {
			continue
		}
		names = append(names, sel.Sel.Name)
	}
	return names
}

// collectRouteRegistrations parses every production route file in this package
// and returns the registrations in source order.
func collectRouteRegistrations(t *testing.T) []routeRegistration {
	t.Helper()
	paths, err := filepath.Glob("routes_*.go")
	require.NoError(t, err)
	require.NotEmpty(t, paths)

	var registrations []routeRegistration
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr, "parsing %s", path)
		ast.Inspect(file, func(node ast.Node) bool {
			stmt, ok := node.(*ast.ExprStmt)
			if !ok {
				return true
			}
			call, ok := stmt.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			var args []ast.Expr
			var method string
			switch sel.Sel.Name {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "Handle":
				if len(call.Args) < 2 {
					return true
				}
				method = strings.ToUpper(sel.Sel.Name)
				args = call.Args[1:]
			case "apiKeyRoute":
				if len(call.Args) < 4 {
					return true
				}
				method = httpMethodName(call.Args[1])
				args = call.Args[3:]
			default:
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			routePath, unquoteErr := strconv.Unquote(lit.Value)
			if unquoteErr != nil {
				return true
			}
			registrations = append(registrations, routeRegistration{
				receiver: unwrapIdent(sel.X),
				method:   method,
				path:     routePath,
				guards:   guardNames(args),
				file:     path,
				line:     fset.Position(call.Pos()).Line,
			})
			return true
		})
	}
	return registrations
}

// expectedContentWriteRoutes is the PR-C per-route inventory of design §2.2:
// document/chunk/FAQ/tag/wiki/image content writes and the whole-KB index
// rebuild, switched from OwnedXxxKBOrAdmin to the state-aware KBContentWrite
// family. The test fails both when a content route is missed and when a
// setting/share route is wrongly swapped.
var expectedContentWriteRoutes = map[string]struct{}{
	// Chunks (PR 5 chain, now state-aware).
	`chunks DELETE "/:knowledge_id/:id"`:            {},
	`chunks DELETE "/:knowledge_id"`:                {},
	`chunks PUT "/:knowledge_id/:id"`:               {},
	`chunks POST "/:knowledge_id/:id/revert"`:       {},
	`chunks DELETE "/by-id/:id/questions"`:          {},
	`chunks PUT "/by-id/:id/questions"`:             {},
	`chunks POST "/by-id/:id/questions/regenerate"`: {},
	// Documents under /knowledge-bases/:id/knowledge.
	`kb POST "/file"`:                  {},
	`kb POST "/url"`:                   {},
	`kb POST "/manual"`:                {},
	`kb POST "/:knowledge_id/reparse"`: {},
	`kb POST "/batch-reparse"`:         {},
	`kb PUT "/folders"`:                {},
	// Whole-KB index rebuild (content, not an index-policy setting).
	`kbRebuild POST "/rebuild-index"`: {},
	// Documents addressed by /knowledge/:id.
	`k DELETE "/:id"`:                  {},
	`k PUT "/:id"`:                     {},
	`k POST "/:id/regenerate-summary"`: {},
	`k PUT "/manual/:id"`:              {},
	`k POST "/:id/reparse"`:            {},
	`k POST "/:id/cancel-parse"`:       {},
	`k PUT "/image/:id/:chunk_id"`:     {},
	// FAQ entries.
	`faq POST "/entries"`:                             {},
	`faq PATCH "/entries"`:                            {},
	`faq POST "/entry"`:                               {},
	`faq PUT "/entries/:entry_id"`:                    {},
	`faq POST "/entries/:entry_id/similar-questions"`: {},
	`faq PUT "/entries/fields"`:                       {},
	`faq PUT "/entries/tags"`:                         {},
	`faq DELETE "/entries"`:                           {},
	`faq PUT "/import/last-result/display"`:           {},
	// KB tags.
	`kbTags POST ""`:           {},
	`kbTags PUT "/:tag_id"`:    {},
	`kbTags DELETE "/:tag_id"`: {},
	// Wiki pages/folders/maintenance.
	`wiki POST "/pages"`:                  {},
	`wiki PUT "/move-page"`:               {},
	`wiki PUT "/pages/*slug"`:             {},
	`wiki DELETE "/pages/*slug"`:          {},
	`wiki POST "/revert"`:                 {},
	`wiki POST "/folders"`:                {},
	`wiki PUT "/folders/:folder_id"`:      {},
	`wiki DELETE "/folders/:folder_id"`:   {},
	`wiki POST "/retry"`:                  {},
	`wiki POST "/rebuild-links"`:          {},
	`wiki POST "/auto-fix"`:               {},
	`wiki PUT "/issues/:issue_id/status"`: {},
}

// expectedOwnedKBOrAdminRoutes is every route that must KEEP the legacy
// ownership matrix: KB settings/metadata, KB deletion, the activity feed,
// organization sharing of a KB, and initialization (model/storage/index policy)
// configuration. A KB editor member may write content but must not change or
// delete the KB, expose it, or read its audit trail (design §6.1 rows 5-7, 13;
// §2.2 "不改" list).
var expectedOwnedKBOrAdminRoutes = map[string]struct{}{
	`kb DELETE ""`: {},
	// routes_knowledge.go: KB lifecycle / metadata / activity.
	`kbManagement PUT "/:id"`:                   {},
	`kbManagement PATCH "/:id"`:                 {},
	`kbManagement POST "/:id/profile/generate"`: {},
	`kbManagement DELETE "/:id"`:                {},
	`r GET "/knowledge-bases/:id/activity"`:     {},
	// routes_agent.go: sharing exposes the KB beyond its workspace.
	`kbShares POST ""`:             {},
	`kbShares PUT "/:share_id"`:    {},
	`kbShares DELETE "/:share_id"`: {},
	// routes_infra.go: initialization configuration (:kbId parameter).
	`g POST "/initialization/initialize/:kbId"`: {},
	`g PUT "/initialization/config/:kbId"`:      {},
}

// TestKBContentWriteRouteWiring locks every KB content-write route to the
// state-aware KBContentWrite guard (PR-C, design §2.2) while the setting/share/
// delete routes keep OwnedKBOrAdmin. It also enforces the "always keep
// KBAccessWrite" rule: KBContentWrite alone would neither mint the Editor
// operation grant nor enforce the API-key KB allow-list.
func TestKBContentWriteRouteWiring(t *testing.T) {
	require.Len(t, expectedContentWriteRoutes, 45,
		"the design §2.2 content-write inventory is 46 routes; keep the table and the report in sync")
	require.Len(t, expectedOwnedKBOrAdminRoutes, 11,
		"the ownership-matrix keep-list covers 10 routes across the three route files")
	registrations := collectRouteRegistrations(t)
	require.Greater(t, len(registrations), 100,
		"route parsing returned too few routes; the wiring test would be vacuous")

	found := make(map[string]struct{})
	var extraContent, missingContent, rewireCandidates []string
	for _, reg := range registrations {
		_, wantContent := expectedContentWriteRoutes[reg.key()]
		hasContentGuard := reg.hasGuard("KBContentWrite")
		if hasContentGuard {
			if !wantContent {
				extraContent = append(extraContent, reg.file+":"+strconv.Itoa(reg.line)+" "+reg.key())
				continue
			}
			found[reg.key()] = struct{}{}
			require.Falsef(t, reg.hasOwnedKBGuard(),
				"%s: content-write route must not keep the legacy OwnedKBOrAdmin guard (double gating)", reg.key())
			require.Truef(t, reg.hasGuard("KBAccessWrite"),
				"%s: content-write route must keep the KBAccessWrite guard (Editor grant + API-key allow-list)",
				reg.key())
			continue
		}
		// Every route that still uses the ownership matrix must be on the explicit
		// keep-list: a missed rewire silently regresses to the old matrix, while a
		// wrong rewire would expose KB settings to editor members.
		if reg.hasOwnedKBGuard() {
			if _, ok := expectedOwnedKBOrAdminRoutes[reg.key()]; !ok {
				rewireCandidates = append(rewireCandidates,
					reg.file+":"+strconv.Itoa(reg.line)+" "+reg.key())
			}
		}
	}
	for key := range expectedContentWriteRoutes {
		if _, ok := found[key]; !ok {
			missingContent = append(missingContent, key)
		}
	}
	sort.Strings(missingContent)
	sort.Strings(extraContent)
	sort.Strings(rewireCandidates)
	require.Emptyf(t, missingContent, "content-write route(s) not wired to a KBContentWrite guard: %v", missingContent)
	require.Emptyf(t, extraContent, "route(s) guarded by KBContentWrite but not on the design §2.2 inventory: %v", extraContent) //nolint:lll
	require.Emptyf(t, rewireCandidates,
		"route(s) still using OwnedKBOrAdmin but not on the keep-list; content writes must move to KBContentWrite: %v",
		rewireCandidates)
}

// TestKBContentWriteNotOutsideKnowledgeRoutes locks the "do not swap settings
// for the content guard" half: KBContentWrite is only for KB content routes in
// routes_knowledge.go; sharing and initialization keep the ownership matrix.
func TestKBContentWriteNotOutsideKnowledgeRoutes(t *testing.T) {
	registrations := collectRouteRegistrations(t)
	for _, reg := range registrations {
		if reg.hasGuard("KBContentWrite") && reg.file != "routes_knowledge.go" {
			t.Errorf("%s:%d %s: KBContentWrite is only for KB content routes; settings/share routes keep OwnedKBOrAdmin or existing guards", //nolint:lll
				reg.file, reg.line, reg.key())
		}
	}
}
