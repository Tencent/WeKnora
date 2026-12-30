package datasource

import "strings"

// SharePointDelegatedMode identifies delegated (Microsoft account) credentials.
const SharePointDelegatedMode = "delegated"

// Delegated Microsoft Graph access scopes selectable per SharePoint data source
// (the UI "access scope" single choice).
const (
	SharePointScopeModeFiles         = "files"
	SharePointScopeModeFilesAll      = "files_all"
	SharePointScopeModeSitesAll      = "sites_all"
	SharePointScopeModeSitesSelected = "sites_selected"
)

// DefaultSharePointDelegatedScope is used when a request carries no scope mode
// (callers that predate the per-source selector).
const DefaultSharePointDelegatedScope = "https://graph.microsoft.com/Sites.Read.All offline_access"

var sharePointScopeModes = map[string]string{
	SharePointScopeModeFiles:         "https://graph.microsoft.com/Files.Read offline_access",
	SharePointScopeModeFilesAll:      "https://graph.microsoft.com/Files.Read.All offline_access",
	SharePointScopeModeSitesAll:      "https://graph.microsoft.com/Sites.Read.All offline_access",
	SharePointScopeModeSitesSelected: "https://graph.microsoft.com/Sites.Selected offline_access",
}

// SharePointScopeForMode maps a UI scope mode onto its fixed Graph scope. An
// empty mode falls back to the deployment default; unknown modes are rejected.
func SharePointScopeForMode(mode string) (string, bool) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		return DefaultSharePointDelegatedScope, true
	}
	scope, ok := sharePointScopeModes[mode]
	return scope, ok
}

// SharePointScopeModeForScope reverse-maps a stored/granted scope string to its
// UI mode. Unknown scopes return "".
func SharePointScopeModeForScope(scope string) string {
	set := map[string]bool{}
	for _, f := range strings.Fields(scope) {
		set[strings.ToLower(f)] = true
	}
	switch {
	case set["https://graph.microsoft.com/sites.read.all"]:
		return SharePointScopeModeSitesAll
	case set["https://graph.microsoft.com/sites.selected"]:
		return SharePointScopeModeSitesSelected
	case set["https://graph.microsoft.com/files.read.all"]:
		return SharePointScopeModeFilesAll
	case set["https://graph.microsoft.com/files.read"]:
		return SharePointScopeModeFiles
	}
	return ""
}

// SharePointSettingsMirror exposes non-secret display fields in the response only.
func SharePointSettingsMirror(credentials map[string]any) map[string]any {
	out := map[string]any{}
	if site, ok := credentials["site_url"].(string); ok && strings.TrimSpace(site) != "" {
		out["site_url"] = site
	}
	if scope, ok := credentials["scope"].(string); ok {
		if mode := SharePointScopeModeForScope(scope); mode != "" {
			out["scope_mode"] = mode
		}
	}
	return out
}

// NormalizeSharePointDelegatedScope validates a delegated scope string: it must
// name a Microsoft Graph scope and request offline_access (otherwise no refresh
// token is issued and the connection would expire silently). Returns the
// space-joined canonical form, or "" when invalid.
func NormalizeSharePointDelegatedScope(raw string) string {
	fields := strings.Fields(raw)
	var offline, graph bool
	for _, f := range fields {
		if strings.EqualFold(f, "offline_access") {
			offline = true
		} else if strings.HasPrefix(strings.ToLower(f), "https://graph.microsoft.com/") {
			graph = true
		}
	}
	if !offline || !graph {
		return ""
	}
	return strings.Join(fields, " ")
}
