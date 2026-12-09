package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ResourceCleaner owns process-lifetime cleanup callbacks (database clients,
// worker pools, etc.). It is unrelated to persisted StoredResource records.
type ResourceCleaner interface {
	Register(cleanup types.CleanupFunc)
	RegisterWithName(name string, cleanup types.CleanupFunc)
	// Promote moves callbacks registered under name so Cleanup runs them
	// first. Cleanup's order is reverse registration order.
	Promote(name string)
	Cleanup(ctx context.Context) []error
}

// ResourceRepository persists stable resource identities, ownership bindings,
// and short-lived access grants.
type ResourceRepository interface {
	Create(ctx context.Context, resource *types.StoredResource) error
	GetByID(ctx context.Context, id string) (*types.StoredResource, error)
	GetByHandle(ctx context.Context, handle string) (*types.StoredResource, error)
	GetByTenantLocation(ctx context.Context, tenantID uint64, locationHash string) (*types.StoredResource, error)
	// BindStorageBackend fills an absent binding without replacing an existing one.
	BindStorageBackend(ctx context.Context, id, backendID string) (*types.StoredResource, error)
	// GetActiveByContentHash finds a live resource holding the exact same
	// bytes. Unlike location, content is not unique: several rows may carry
	// the same hash (duplicates registered before this lookup existed), so
	// the oldest live row wins and the result is stable across calls.
	GetActiveByContentHash(ctx context.Context, tenantID uint64, contentHash string) (*types.StoredResource, error)
	MarkDeleted(ctx context.Context, id string) error
	CreateBinding(ctx context.Context, binding *types.ResourceBinding) error
	DeleteBinding(ctx context.Context, resourceID, ownerType, ownerID string) error
	CountBindings(ctx context.Context, resourceID string) (int64, error)
	ListHandlesByOwner(ctx context.Context, ownerType string, ownerIDs, relations []string) ([]string, error)
	IsReferencedByKnowledgeBase(
		ctx context.Context,
		tenantID uint64,
		kbID, resourceID string,
	) (bool, error)
	// IsReferencedByTenantKnowledgeBase requires a live knowledge binding into
	// any KB of the tenant (kbID == "" semantics of IsReferencedByKnowledgeBase
	// without naming one KB).
	IsReferencedByTenantKnowledgeBase(
		ctx context.Context,
		tenantID uint64,
		resourceID string,
	) (bool, error)
	GetMessageFileBindings(
		ctx context.Context,
		tenantID uint64,
		resourceID, messageID string,
	) (*types.MessageFileBindings, error)
	CreateGrant(ctx context.Context, grant *types.ResourceAccessGrant) error
	GetValidGrant(ctx context.Context, tokenHash string, now time.Time) (*types.ResourceAccessGrant, error)
	DeleteExpiredGrants(ctx context.Context, before time.Time) error
}

// ResourceRegistration describes one physical object at registration time.
type ResourceRegistration struct {
	StorageBackendID string
	Kind             string
	MimeType         string
	OriginalName     string
	Size             int64
	ContentHash      string
	Temporary        bool
}

// GlobalResourceRegistrar records the concrete instance used by the process-wide writer.
type GlobalResourceRegistrar interface {
	RegisterGlobal(ctx context.Context, tenantID uint64, physicalPath string, meta ResourceRegistration) (string, error)
}

// ResourceStorageBindingResolver resolves legacy, unbound resources only when
// their physical location identifies a single storage instance.
type ResourceStorageBindingResolver interface {
	ResolveStorageBinding(ctx context.Context, reference string) (*types.StoredResource, error)
}

// ResourceCatalog maps public resource references to internal storage
// locations and manages their access capabilities.
type ResourceCatalog interface {
	Register(ctx context.Context, tenantID uint64, physicalPath string, meta ResourceRegistration) (string, error)
	// ReuseByContentHash returns the reference of a live resource whose bytes
	// hash to contentHash, letting a caller holding the same payload skip
	// storing it again. ok is false when the tenant holds no such resource.
	//
	// Register only deduplicates by physical location, so bytes that arrive on
	// a new path — one image extracted from several pages — would otherwise
	// mint a second handle for a payload the tenant already has.
	ReuseByContentHash(ctx context.Context, tenantID uint64, contentHash string) (ref string, ok bool, err error)
	Resolve(ctx context.Context, reference string) (*types.StoredResource, error)
	ResolvePath(ctx context.Context, value string) (string, *types.StoredResource, error)
	Bind(ctx context.Context, reference, ownerType, ownerID, relation string) error
	// Release drops one owner's claim on a resource and reports how many
	// claims remain. Callers use the count to decide whether the bytes may be
	// deleted: a resource still referenced by another owner — the assistant
	// message an answer was saved from, a second knowledge entry — must
	// survive the owner being removed.
	//
	// remaining is -1 when the answer is unknown (the reference is not a
	// catalog handle, or the count could not be read), which callers should
	// treat as "delete as before" rather than as "keep forever".
	Release(ctx context.Context, reference, ownerType, ownerID string) (remaining int64, err error)
	// ListReferencesByOwner returns derived resource:// handles still claimed
	// by any of the given owners (extracted images and markdown attachments).
	// Source files are omitted: reparse/cleanup must keep the original
	// document, which knowledge delete removes through FilePath.
	//
	// Knowledge-delete paths union this with ImageInfo URLs so markdown-only
	// images are released even when multimodal never wrote ImageInfo. Cleanup
	// before a re-index must not: it leaves the knowledge in place, and the
	// handles it released could not be re-bound once DeleteFile marked them
	// deleted.
	ListReferencesByOwner(ctx context.Context, ownerType string, ownerIDs ...string) ([]string, error)
	MarkDeleted(ctx context.Context, reference string) error
	CreateAccessGrant(ctx context.Context, reference string, ttl time.Duration) (string, error)
	ResolveAccessGrant(ctx context.Context, token string) (*types.StoredResource, error)
}

// KBResourceLookup verifies a live document's KB binding or exact original.
// Text references and common storage tenancy never establish ownership.
type KBResourceLookup interface {
	IsReferencedByKnowledgeBase(ctx context.Context, tenantID uint64, kbID, reference string) (bool, error)
}

// TenantKBResourceLookup extends KBResourceLookup with a KB-agnostic check for
// callers that cannot enumerate the eligible KBs (an embed agent whose KB
// selection is "all"). It is a separate interface so existing KB-scoped
// callers keep the narrower contract; callers must assert it and fail closed.
type TenantKBResourceLookup interface {
	KBResourceLookup
	IsReferencedByTenantKnowledgeBase(ctx context.Context, tenantID uint64, reference string) (bool, error)
}

// KBOriginalFileLookup recognizes a document's exact, verifiable original,
// which can be outside the exports namespace used for derived KB resources.
type KBOriginalFileLookup interface {
	IsKnowledgeOriginalInKB(ctx context.Context, tenantID uint64, kbID, reference string) (bool, error)
}

// ResourceOriginKBLookup additionally recognizes aliases for access checks.
// Alternate spellings can require a member grant but cannot establish one.
type ResourceOriginKBLookup interface {
	GetResourceOriginKBIDs(ctx context.Context, tenantID uint64, reference string) ([]string, error)
}

// KnowledgeOriginalRepository reads exact persisted original-file references.
type KnowledgeOriginalRepository interface {
	FindKnowledgeOriginalKBIDs(ctx context.Context, tenantID uint64, references []string) ([]string, error)
	FindVerifiedKnowledgeOriginalKBIDs(ctx context.Context, tenantID uint64, physical string, references []string) ([]string, error)
	LocalOriginalBackendIDs(ctx context.Context, tenantID uint64) ([]string, error)
}

// MessageFileBindingLookup resolves live KB origins and exact message artifacts.
type MessageFileBindingLookup interface {
	GetMessageFileBindings(
		ctx context.Context,
		tenantID uint64,
		reference, messageID string,
	) (*types.MessageFileBindings, error)
}
