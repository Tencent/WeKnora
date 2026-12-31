package securitycheck

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
	"strings"
	"testing"
)

// TestNoUncheckedCanAccessAllTenantsReads ensures new code checks cross-tenant
// superuser privileges exclusively through access.IsCrossTenantSuperuser(ctx, cfg)
// rather than reading User.CanAccessAllTenants directly (which can bypass
// cfg.Tenant.EnableCrossTenantAccess=false).
func TestNoUncheckedCanAccessAllTenantsReads(t *testing.T) {
	files := parseGoTree(t, "internal")
	hits := map[string][]string{}

	for _, gf := range files {
		if strings.HasPrefix(gf.relPath, "internal/application/access/") ||
			strings.HasPrefix(gf.relPath, "internal/types/") ||
			gf.relPath == "internal/middleware/access.go" {
			continue
		}
		assignedLHS := map[*ast.SelectorExpr]bool{}
		ast.Inspect(gf.file, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range assign.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok {
					assignedLHS[sel] = true
				}
			}
			return true
		})
		ast.Inspect(gf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "CanAccessAllTenants" || assignedLHS[sel] {
				return true
			}
			line := gf.fset.Position(sel.Pos()).Line
			hits[gf.relPath] = append(hits[gf.relPath], fmt.Sprintf("line %d: .CanAccessAllTenants", line))
			return true
		})
	}

	assertRatchetedViolations(
		t,
		"centralized-cross-tenant-superuser",
		"use access.IsCrossTenantSuperuser(ctx, cfg) instead of reading .CanAccessAllTenants directly",
		hits,
		map[string]int{},
	)
}

// TestNoScatteredSecretEnvReads prevents new packages from reading JWT_SECRET or
// SYSTEM_AES_KEY directly via os.Getenv, which caused placeholder validation drift
// (e.g. oidc_state.go accepting placeholders that user.go rejects).
func TestNoScatteredSecretEnvReads(t *testing.T) {
	files := parseGoTree(t, "internal")
	hits := map[string][]string{}

	for _, gf := range files {
		if strings.HasPrefix(gf.relPath, "internal/utils/") ||
			strings.HasPrefix(gf.relPath, "internal/runtime/") {
			continue
		}
		osPkgs := importAliases(gf.file, "os")
		ast.Inspect(gf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Getenv" {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || !osPkgs[ident.Name] {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			envName := strings.Trim(lit.Value, `"`)
			if envName == "JWT_SECRET" || envName == "SYSTEM_AES_KEY" {
				line := gf.fset.Position(call.Pos()).Line
				hits[gf.relPath] = append(hits[gf.relPath], fmt.Sprintf("line %d: os.Getenv(%q)", line, envName))
			}
			return true
		})
	}

	assertRatchetedViolations(
		t,
		"centralized-secret-env-loading",
		"read JWT_SECRET / SYSTEM_AES_KEY through a single validated helper in internal/utils",
		hits,
		map[string]int{
			"internal/application/service/user.go": 1,
			"internal/router/task_auth.go":         1,
		},
	)
}

// TestNoAuthAPIManifestLocked fails whenever a route is added to or removed from
// middleware.noAuthAPI without explicitly updating this reviewed security manifest.
// Adding an unauthenticated endpoint requires deliberate security review.
func TestNoAuthAPIManifestLocked(t *testing.T) {
	files := parseGoTree(t, "internal/middleware")
	var authFile *parsedGoFile
	for i := range files {
		if files[i].relPath == "internal/middleware/auth.go" {
			authFile = &files[i]
			break
		}
	}
	if authFile == nil {
		t.Fatal("internal/middleware/auth.go not found")
	}

	found := map[string][]string{}
	ast.Inspect(authFile.file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Names) == 0 || spec.Names[0].Name != "noAuthAPI" || len(spec.Values) == 0 {
			return true
		}
		comp, ok := spec.Values[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, elt := range comp.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			keyLit, ok := kv.Key.(*ast.BasicLit)
			if !ok {
				continue
			}
			route := strings.Trim(keyLit.Value, `"`)
			var methods []string
			if valComp, ok := kv.Value.(*ast.CompositeLit); ok {
				for _, m := range valComp.Elts {
					if mLit, ok := m.(*ast.BasicLit); ok {
						methods = append(methods, strings.Trim(mLit.Value, `"`))
					}
				}
			}
			sort.Strings(methods)
			found[route] = methods
		}
		return false
	})

	if len(found) == 0 {
		t.Fatal("failed to parse noAuthAPI map from internal/middleware/auth.go")
	}

	// Reviewed inventory of unauthenticated API routes. Any change here must be
	// accompanied by rate-limiting / cryptographic verification review.
	expected := map[string][]string{
		"/health":                         {"GET"},
		"/api/v1/auth/register":           {"POST"},
		"/api/v1/auth/login":              {"POST"},
		"/api/v1/auth/auto-setup":         {"POST"},
		"/api/v1/auth/invitations/lookup": {"POST"},
		"/api/v1/auth/register-by-invite": {"POST"},
		"/api/v1/auth/config":             {"GET"},
		"/api/v1/auth/oidc/config":        {"GET"},
		"/api/v1/auth/oidc/url":           {"GET"},
		"/api/v1/auth/oidc/start":         {"GET"},
		"/api/v1/auth/oidc/callback":      {"GET"},
		"/api/v1/mcp-oauth/callback":      {"GET"},
		"/api/v1/mcp-oauth/pair":          {"GET", "POST"},
		"/api/v1/auth/refresh":            {"POST"},
		"/api/v1/files/presigned":         {"GET", "HEAD"},
	}

	for route, gotMethods := range found {
		wantMethods, ok := expected[route]
		if !ok {
			t.Errorf("unreviewed unauthenticated route %q (%v) added to middleware.noAuthAPI; "+
				"review rate limiting / auth proof and update TestNoAuthAPIManifestLocked", route, gotMethods)
			continue
		}
		if strings.Join(gotMethods, ",") != strings.Join(wantMethods, ",") {
			t.Errorf("methods changed for noAuthAPI route %q: got %v, want %v", route, gotMethods, wantMethods)
		}
	}
	for route := range expected {
		if _, ok := found[route]; !ok {
			t.Errorf("route %q removed from middleware.noAuthAPI; remove it from TestNoAuthAPIManifestLocked", route)
		}
	}
}
