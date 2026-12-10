package datasource

import (
	"errors"
	"fmt"
	"strings"
)

// Error definitions for datasource operations
var (
	// Connector errors
	ErrConnectorNil       = errors.New("connector is nil")
	ErrConnectorTypeEmpty = errors.New("connector type is empty")
	ErrConnectorNotFound  = errors.New("connector type not found in registry")

	// DataSource errors
	ErrDataSourceNotFound  = errors.New("data source not found")
	ErrDataSourceInvalid   = errors.New("data source configuration is invalid")
	ErrDataSourceNotActive = errors.New("data source is not active")

	// Resource target resolution errors. The platform-managed Feishu app is a
	// tenant-wide identity, so its reachable wiki spaces must never be listed to
	// an ordinary user: callers name the target and the connector resolves only
	// that target.
	//
	// ErrWikiTargetRequired rejects an unscoped listing on a source bound to the
	// platform application. It is enforced in the connector, not only the UI, so
	// calling the resource API directly cannot bypass it.
	ErrWikiTargetRequired = errors.New(
		"wiki target required: list an explicit space or node instead of enumerating all spaces",
	)
	// ErrWikiTargetNotSelected rejects a child listing whose parent this source
	// never named. The platform application is tenant-wide, so accepting an
	// arbitrary parent ID would let a caller browse spaces the user did not
	// choose — the same disclosure the root listing refusal prevents.
	ErrWikiTargetNotSelected = errors.New(
		"wiki target not selected: this source may only expand the space or node targets it was given",
	)
	// ErrWikiAncestorsNotSupported rejects ancestor resolution on a source bound
	// to the platform-managed app. That picker names targets explicitly and has
	// no tree to reveal, so walking the parent chain of an arbitrary node token
	// would be an unnecessary read surface. Custom-app sources are unaffected.
	ErrWikiAncestorsNotSupported = errors.New(
		"wiki ancestor resolution is not available for platform-application sources: name explicit targets instead",
	)
	// ErrResourceTargetInvalid rejects input that is not a recognisable Feishu
	// wiki space/node link or token.
	ErrResourceTargetInvalid = errors.New("resource target is not a valid wiki space or node link")
	// ErrResourceTargetUnavailable reports a well-formed target the platform
	// application cannot read (deleted, or access not granted).
	ErrResourceTargetUnavailable = errors.New("resource target is unavailable to the platform application")
	// ErrResourceTargetModeUnsupported rejects target resolution outside the
	// Feishu system-application wiki mode.
	ErrResourceTargetModeUnsupported = errors.New(
		"resource target resolution requires a Feishu wiki source bound to the platform application",
	)
	// ErrResourceTargetQueryAmbiguous rejects a resolve request that supplies
	// both or neither of input and resource_ids.
	ErrResourceTargetQueryAmbiguous = errors.New(
		"exactly one of input or resource_ids must be provided",
	)

	// Configuration errors
	ErrInvalidConfig      = errors.New("invalid configuration")
	ErrInvalidCredentials = errors.New("invalid credentials")

	// Sync errors
	ErrSyncFailed         = errors.New("sync operation failed")
	ErrSyncCanceled       = errors.New("sync operation was canceled")
	ErrSyncAlreadyRunning = errors.New("a sync is already queued or running for this data source")
	ErrFetchFailed        = errors.New("failed to fetch items from source")
	ErrResourceNotFound   = errors.New("resource not found in source system")

	// Knowledge base errors
	ErrKnowledgeBaseNotFound = errors.New("knowledge base not found")

	// Sync log errors
	ErrSyncLogNotFound = errors.New("sync log not found")
)

// ResourceTargetError carries a machine-readable reason alongside a resolution
// failure so HTTP callers can distinguish an invalid link from an inaccessible
// one without parsing provider messages.
type ResourceTargetError struct {
	// Reason is one of "invalid", "not_found", "forbidden", "unknown".
	Reason string
	Err    error
}

func (e *ResourceTargetError) Error() string {
	if e == nil || e.Err == nil {
		return "resource target resolution failed"
	}
	return e.Err.Error()
}

func (e *ResourceTargetError) Unwrap() error { return e.Err }

// TargetReason returns the stable reason code, defaulting to "unknown".
func (e *ResourceTargetError) TargetReason() string {
	if e == nil || e.Reason == "" {
		return "unknown"
	}
	return e.Reason
}

// ResourceTargetReason extracts the reason code from a resolution error.
func ResourceTargetReason(err error) string {
	var target *ResourceTargetError
	if errors.As(err, &target) {
		return target.TargetReason()
	}
	return ""
}

// PartialFetchError indicates that some resources were fetched successfully but
// others failed. The caller should process Items (if any), persist an updated
// cursor when provided, and surface Details to the user as a partial sync.
type PartialFetchError struct {
	Details []string
}

func (e *PartialFetchError) Error() string {
	if e == nil || len(e.Details) == 0 {
		return "partial fetch: some resources failed"
	}
	return fmt.Sprintf("partial fetch: %s", strings.Join(e.Details, "; "))
}
