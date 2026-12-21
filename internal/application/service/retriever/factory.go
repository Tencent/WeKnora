package retriever

import (
	"context"
	"errors"
	"slices"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Sentinel errors returned by factory functions. Callers may use errors.Is to
// classify. User-facing responses MUST wrap or replace these with generic
// messages — the sentinels intentionally omit store UUIDs to avoid enumeration
// leaks. Structured logs inside the factory record the tenant/store IDs.
var (
	// ErrTenantInfoMissing is returned when the factory needs a tenant from
	// context (synchronous, unbound KB path) and none is present.
	ErrTenantInfoMissing = errors.New("tenant info not found in context")

	// ErrVectorStoreNotFound is returned when the store does not exist for the
	// tenant. Async workers should treat this as non-retryable: no amount of
	// waiting brings back a store that is not in the database.
	ErrVectorStoreNotFound = errors.New("vector store not available")

	// ErrVectorStoreUnavailable is returned when the store exists but its
	// engine could not be produced right now — the metadata database was
	// unreachable, or building the engine failed against a backend that may
	// simply be down. Async workers should retry rather than discard the task,
	// which is why this is a separate sentinel: reporting it as not-found
	// would turn a passing outage into permanently dropped work. It carries no
	// detail because the underlying errors embed endpoints and credentials;
	// the cause is logged where it happens.
	ErrVectorStoreUnavailable = errors.New("vector store engine unavailable")

	// ErrVectorStoreForbidden is returned when the resolved store is not
	// owned by the given tenant. This guards against cross-tenant access
	// in case the upstream validation layer has a gap. Async workers should
	// treat this as non-retryable.
	ErrVectorStoreForbidden = errors.New("vector store access denied")

	// ErrWorkspaceStoreIndexMissing means a tenant bound a dedicated workspace
	// store but that store has no retrieval index (embeddings) table, and the
	// KB has no explicit vector store binding. This is a configuration error,
	// not a transient outage: retrying cannot create the schema.
	ErrWorkspaceStoreIndexMissing = errors.New("workspace store retrieval index is missing")
)

// TenantStoreOwnership abstracts the lookup used by factory functions to
// verify that a given vector store ID is owned by the given tenant ID.
//
// Production implementations wrap the VectorStoreRepository; tests inject
// in-memory fakes so they can cover the ownership branches without touching
// a database.
type TenantStoreOwnership interface {
	// StoreOwnedBy reports whether the store with the given ID is owned
	// by the given tenant. When the store does not exist, it returns
	// (false, nil). Errors are reserved for infrastructure failures such as
	// database connectivity issues.
	StoreOwnedBy(ctx context.Context, storeID string, tenantID uint64) (bool, error)
}

// VerifyBinding asserts that a non-empty storeID is owned by tenantID and
// registered in the in-memory engine registry. It encapsulates the two
// checks that gate every store-bound resolution so that callers outside
// the retriever package (notably the KB create-validation path) can reuse
// the same sentinel hierarchy instead of duplicating the logic.
//
// Resolution rules:
//
//   - ownership.StoreOwnedBy returns an infrastructure error → that error
//     is returned verbatim so callers can decide retry/abort.
//   - ownership returns (false, nil) → ErrVectorStoreForbidden.
//   - ownership returns (true, nil) + registry.GetByStoreID fails →
//     ErrVectorStoreNotFound.
//   - all checks succeed → nil.
//
// VerifyBinding itself never echoes the store UUID; callers MUST wrap the
// sentinels into user-facing errors at the boundary (and log the
// tenant/store pair via structured fields when appropriate).
//
// resolveBoundEngine (below) intentionally does NOT delegate to VerifyBinding
// because it also needs the resolved engine service; sharing would require
// either a second registry lookup or returning the service from VerifyBinding,
// both of which dilute the helper's single purpose. The two paths are kept
// in lockstep by the factory_test.go matrix.
func VerifyBinding(
	ctx context.Context,
	registry interfaces.RetrieveEngineRegistry,
	ownership TenantStoreOwnership,
	tenantID uint64,
	storeID string,
) error {
	owned, err := ownership.StoreOwnedBy(ctx, storeID, tenantID)
	if err != nil {
		return err
	}
	if !owned {
		return ErrVectorStoreForbidden
	}
	if _, err := registry.GetOrLoadByStoreID(ctx, tenantID, storeID); err != nil {
		return classifyLookupError(err)
	}
	return nil
}

// classifyLookupError narrows an engine-lookup failure to what the caller is
// allowed to see, while preserving the distinction that decides whether work
// gets retried or discarded. Context errors and the store sentinels pass
// through; anything unexpected is reported as retryable, because treating an
// unknown failure as permanent is what silently drops work.
func classifyLookupError(err error) error {
	switch {
	case isContextError(err),
		errors.Is(err, ErrVectorStoreNotFound),
		errors.Is(err, ErrVectorStoreUnavailable),
		errors.Is(err, ErrVectorStoreForbidden):
		return err
	default:
		return ErrVectorStoreUnavailable
	}
}

// isContextError reports whether err is the caller giving up rather than a
// verdict about the store. The distinction matters because async workers treat
// the store sentinels as permanent and stop retrying, so a cancelled or
// timed-out request must not be reported as one.
func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// CreateRetrieveEngineForKB returns a CompositeRetrieveEngine resolved from
// a KB's VectorStore binding.
//
// Resolution rules:
//
//   - vectorStoreID == nil || *vectorStoreID == "" →
//     falls back to the tenant's effective engines (env-store flow driven
//     by RETRIEVE_DRIVER). TenantInfo is read from ctx.
//   - otherwise →
//     1) ownership.StoreOwnedBy(*storeID, tenantID) must return true;
//     cross-tenant attempts yield ErrVectorStoreForbidden.
//     2) registry.GetByStoreID(*storeID) must succeed;
//     unregistered stores yield ErrVectorStoreNotFound.
//     3) the single engine is wrapped by NewCompositeRetrieveEngine so
//     that its Support()-based retriever-type matching is preserved.
//
// Use this for 23 synchronous call sites across the application services.
// Async task handlers that cannot rely on ctx-based TenantInfo (currently:
// ProcessKBDeleteTask, ProcessIndexDelete) must use
// CreateRetrieveEngineFromPayload instead.
func CreateRetrieveEngineForKB(
	ctx context.Context,
	registry interfaces.RetrieveEngineRegistry,
	ownership TenantStoreOwnership,
	tenantID uint64,
	vectorStoreID *string,
) (*CompositeRetrieveEngine, error) {
	// Normalize nil and empty-string pointer to "unbound" so that callers
	// cannot accidentally route an empty UUID into GetByStoreID.
	if vectorStoreID == nil || *vectorStoreID == "" {
		// Rule 2: an unbound KB of a tenant with a dedicated workspace store uses
		// the index hosted in that store. tenantID is the KB's owning tenant,
		// so shared KBs route to the source tenant's store.
		svc, ok, err := ResolveWorkspaceStoreEngine(ctx, registry, tenantID)
		if err != nil {
			if errors.Is(err, ErrWorkspaceStoreIndexMissing) || isContextError(err) {
				return nil, err
			}
			return nil, ErrVectorStoreUnavailable
		}
		if ok {
			return singleEngineComposite(svc), nil
		}
		// Rule 3: tenant default (env) engines.
		tenantInfo, found := types.TenantInfoFromContext(ctx)
		if !found {
			return nil, ErrTenantInfoMissing
		}
		return NewCompositeRetrieveEngine(registry, tenantInfo.GetEffectiveEngines())
	}

	return resolveBoundEngine(ctx, registry, ownership, tenantID, *vectorStoreID)
}

// CreateRetrieveEngineFromPayload is the async-task variant. It does not
// read TenantInfo from ctx because async handlers do not populate it.
// Instead, tenantID is passed explicitly from the deserialized payload and
// is verified against the store's tenant when vectorStoreID is non-empty.
//
// Tasks enqueued before vectorStoreID was added to the payload decode it as
// nil and transparently fall back to the pre-serialized effectiveEngines
// path — no in-flight task is lost across upgrades.
func CreateRetrieveEngineFromPayload(
	ctx context.Context,
	registry interfaces.RetrieveEngineRegistry,
	ownership TenantStoreOwnership,
	tenantID uint64,
	effectiveEngines []types.RetrieverEngineParams,
	vectorStoreID *string,
) (*CompositeRetrieveEngine, error) {
	if vectorStoreID == nil || *vectorStoreID == "" {
		// Old payloads also go through rule 2, so no upgrade-time guard is
		// needed for tasks enqueued before vectorStoreID was added.
		svc, ok, err := ResolveWorkspaceStoreEngine(ctx, registry, tenantID)
		if err != nil {
			if errors.Is(err, ErrWorkspaceStoreIndexMissing) || isContextError(err) {
				return nil, err
			}
			return nil, ErrVectorStoreUnavailable
		}
		if ok {
			return singleEngineComposite(svc), nil
		}
		return NewCompositeRetrieveEngine(registry, effectiveEngines)
	}

	return resolveBoundEngine(ctx, registry, ownership, tenantID, *vectorStoreID)
}

// resolveBoundEngine is the shared ownership-verified lookup path used by
// both CreateRetrieveEngineForKB and CreateRetrieveEngineFromPayload. It
// returns sentinel errors so that handlers can classify them (for example,
// async workers convert Forbidden/NotFound into asynq.SkipRetry).
func resolveBoundEngine(
	ctx context.Context,
	registry interfaces.RetrieveEngineRegistry,
	ownership TenantStoreOwnership,
	tenantID uint64,
	storeID string,
) (*CompositeRetrieveEngine, error) {
	owned, err := ownership.StoreOwnedBy(ctx, storeID, tenantID)
	if err != nil {
		// This lookup queries the database with the caller's context, so it is
		// where a shutdown or a disconnect is usually noticed first. Reporting
		// that as a store verdict would let async workers discard work that
		// only needs running again.
		if isContextError(err) {
			return nil, err
		}
		// Infrastructure failure — record the raw error for operators but
		// do not leak internals to the caller. The store itself may be fine,
		// so this is retryable rather than not-found.
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"tenant_id": tenantID,
			"store_id":  storeID,
			"reason":    "ownership lookup failed",
		})
		return nil, ErrVectorStoreUnavailable
	}
	if !owned {
		// Cross-tenant attempt (or the store has been deleted in the
		// meantime). Log with WARN so that audits can surface probing.
		logger.Warnf(ctx,
			"[retriever.factory] cross-tenant store access attempted: tenant=%d store=%s",
			tenantID, storeID)
		return nil, ErrVectorStoreForbidden
	}

	svc, err := registry.GetOrLoadByStoreID(ctx, tenantID, storeID)
	if err != nil {
		if isContextError(err) {
			return nil, err
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"tenant_id": tenantID,
			"store_id":  storeID,
			"reason":    "store engine could not be resolved",
		})
		return nil, classifyLookupError(err)
	}

	// Build the composite directly from the resolved service.
	//
	// We cannot delegate to NewCompositeRetrieveEngine here because that
	// function resolves engines through registry.GetRetrieveEngineService,
	// which reads from the byEngineType map (env stores). DB stores live
	// in the byStoreID map and are not reachable via engine type alone —
	// multiple stores can share the same engine type.
	//
	// Semantics: a KB bound to a DB store uses every retriever type that
	// store supports. This intentionally overrides the tenant-level
	// effective-engines filter, because binding a KB to a specific store
	// is an explicit opt-out of tenant-default routing.
	return singleEngineComposite(svc), nil
}

// singleEngineComposite wraps one resolved engine, preserving its Support()
// based retriever-type matching. Used for both store-bound KBs and the
// workspace-store-hosted engine; multi-driver env configurations still go
// through NewCompositeRetrieveEngine, where Composite reads the first
// Support() match and broadcasts writes.
func singleEngineComposite(svc interfaces.RetrieveEngineService) *CompositeRetrieveEngine {
	return &CompositeRetrieveEngine{
		engineInfos: []*engineInfo{{
			retrieveEngine: svc,
			retrieverType:  slices.Clone(svc.Support()),
		}},
	}
}
