package native

import "context"

// LegacyFileScope checks whether unbound legacy files can retain inherited access for a tenant.
type LegacyFileScope interface {
	LegacyFilesUnrestricted(context.Context, int64) (bool, error)
}

// LegacyScope returns the fallback for unbound or anonymous file access.
func (a *DocumentFileAccess) LegacyScope() LegacyFileScope {
	if a == nil {
		return nil
	}
	scope, _ := a.origins.(LegacyFileScope)
	return scope
}
