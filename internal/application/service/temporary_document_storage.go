package service

import (
	"context"
	"fmt"
	"os"
	"strings"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Storage resolution for chat attachments.
//
// temporaryDocumentService used to touch every attachment byte through the
// process-global FileService built from STORAGE_TYPE at startup. That breaks
// two deployments: workspaces whose default storage backend is S3/MinIO never
// receive their attachment bytes (uploads land on the global backend), and
// references that resolve to a non-global location — content-deduplicated
// images registered by a workspace backend, storage://-scoped paths, legacy
// provider-scheme physical paths — fail with "no such file or directory"
// because the global local driver mounts provider paths under its base dir.
//
// The helpers below mirror the resolution contract used by knowledge_util.go
// and the session image-upload handler:
//   - writes (new attachments, extracted images) go to the workspace's
//     default storage instance, falling back to the global service when no
//     resolver is wired (lite mode, unit tests) or resolution fails;
//   - reads and deletes resolve the exact instance named by the reference
//     (catalog binding first, then storage:// scope, then provider scheme)
//     and fail loudly instead of pretending the global driver can serve the
//     bytes when a concrete location exists but cannot be resolved.

// storageRefResolution carries the collaborators a service needs to resolve a
// stored reference to the FileService instance that physically holds its
// bytes. temporaryDocumentService and agentService both hold this set; the
// sandbox staging reader (agentService) reuses the chat-attachment resolution
// contract through it so both surfaces resolve references identically.
type storageRefResolution struct {
	fileService     interfaces.FileService
	storageResolver interfaces.StorageBackendResolver
	resourceCatalog interfaces.ResourceCatalog
	tenantService   interfaces.TenantService
}

// storageResolutionTenant returns the tenant used for storage resolution. The resolver
// re-hydrates persisted storage config from the workspace row, so a bare
// Tenant{ID} is a valid last resort for tenants a stale cache no longer has.
func storageResolutionTenant(
	ctx context.Context, tenantService interfaces.TenantService, tenantID uint64,
) *types.Tenant {
	if ctxTenant, ok := ctx.Value(types.TenantInfoContextKey).(*types.Tenant); ok && ctxTenant != nil &&
		ctxTenant.ID == tenantID {
		return ctxTenant
	}
	if tenantService != nil && tenantID != 0 {
		if tenant, err := tenantService.GetTenantByID(ctx, tenantID); err == nil && tenant != nil {
			return tenant
		}
	}
	return &types.Tenant{ID: tenantID}
}

func (s *temporaryDocumentService) storageTenant(ctx context.Context, tenantID uint64) *types.Tenant {
	return storageResolutionTenant(ctx, s.tenantService, tenantID)
}

// resolveTenantDefaultFileService returns the FileService new attachment bytes
// and extracted images should be written to: the workspace's default storage
// backend when one can be resolved, otherwise the process-global service.
func (s *temporaryDocumentService) resolveTenantDefaultFileService(
	ctx context.Context, tenantID uint64,
) interfaces.FileService {
	if s.storageResolver == nil || tenantID == 0 {
		return s.fileService
	}
	baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	svc, resolvedProvider, err := s.storageResolver.ResolveFileService(
		ctx, s.storageTenant(ctx, tenantID), "", "", baseDir,
	)
	if err != nil || svc == nil {
		logger.Warnf(ctx, "[chat-attachment] default storage unavailable for tenant %d, using global backend:"+
			" provider=%s err=%v", tenantID, resolvedProvider, err)
		return s.fileService
	}
	logger.Infof(ctx, "[chat-attachment] using workspace storage provider=%s for tenant %d", resolvedProvider, tenantID)
	return svc
}

// refResolution is this service's view of the shared resolution collaborators.
func (s *temporaryDocumentService) refResolution() storageRefResolution {
	return storageRefResolution{
		fileService:     s.fileService,
		storageResolver: s.storageResolver,
		resourceCatalog: s.resourceCatalog,
		tenantService:   s.tenantService,
	}
}

// resolveFileServiceForRef returns the FileService that can physically access
// ref. Catalog-registered attachments resolve to their owning backend — an
// attachment may share a content-deduplicated resource that lives on another
// instance; storage:// and provider-scheme paths resolve to the named backend
// or provider; anything else stays on the process-global service.
func (s *temporaryDocumentService) resolveFileServiceForRef(
	ctx context.Context, tenantID uint64, ref string,
) interfaces.FileService {
	return resolveStorageRefFileService(ctx, s.refResolution(), tenantID, ref)
}

// resolveStorageRefFileService is the shared read-side resolver behind
// resolveFileServiceForRef. It carries the same contract whether the caller is
// the chat-attachment service or the sandbox staging reader: a concrete
// location is always served by its owning instance, and one that cannot be
// resolved fails loudly instead of aliasing onto the global driver.
func resolveStorageRefFileService(
	ctx context.Context, deps storageRefResolution, tenantID uint64, ref string,
) interfaces.FileService {
	if deps.storageResolver == nil {
		return deps.fileService
	}
	if _, ok := types.ParseResourcePath(ref); ok && deps.resourceCatalog != nil {
		resource, err := resolveStorageRefResource(ctx, deps.resourceCatalog, ref)
		if err != nil {
			return errorFileService{err: fmt.Errorf("resolve attachment resource %s: %w", ref, err)}
		}
		if resource == nil {
			return deps.fileService
		}
		if resource.TenantID != 0 && tenantID != 0 && resource.TenantID != tenantID {
			logger.Warnf(ctx, "[chat-attachment] blocked cross-tenant resource access: resource=%s"+
				" resource_tenant=%d tenant=%d", ref, resource.TenantID, tenantID)
			return errorFileService{err: fmt.Errorf("resource belongs to another tenant")}
		}
		backendID := strings.TrimSpace(resource.StorageBackendID)
		provider := strings.ToLower(strings.TrimSpace(resource.Provider))
		if backendID == "" {
			if parsedID, inner, scoped := types.ParseStorageBackendPath(resource.PhysicalPath); scoped {
				backendID = parsedID
				if provider == "" {
					provider = types.ParseProviderScheme(inner)
				}
			}
		}
		if backendID != "" {
			svc, _, resolveErr := resolveStorageRefBackend(
				ctx, deps, storageResolutionTenant(ctx, deps.tenantService, resource.TenantID), backendID, provider,
			)
			if resolveErr != nil {
				return errorFileService{err: resolveErr}
			}
			return svc
		}
		if provider != "" {
			if svc := resolveStorageRefProvider(
				ctx, deps, storageResolutionTenant(ctx, deps.tenantService, resource.TenantID), provider,
			); svc != nil {
				return svc
			}
			return errorFileService{err: fmt.Errorf(
				"no storage backend available for attachment resource %s (provider=%s)", ref, provider,
			)}
		}
		return deps.fileService
	}
	if backendID, inner, ok := types.ParseStorageBackendPath(ref); ok {
		tenant := storageResolutionTenant(ctx, deps.tenantService, tenantID)
		svc, _, err := resolveStorageRefBackend(ctx, deps, tenant, backendID, types.ParseProviderScheme(inner))
		if err != nil {
			return errorFileService{err: err}
		}
		return svc
	}
	if provider := types.InferStorageFromFilePath(ref); provider != "" && tenantID != 0 {
		if svc := resolveStorageRefProvider(
			ctx, deps, storageResolutionTenant(ctx, deps.tenantService, tenantID), provider,
		); svc != nil {
			return svc
		}
		return errorFileService{err: fmt.Errorf(
			"no storage backend available for attachment file %s (provider=%s)", ref, provider,
		)}
	}
	return deps.fileService
}

// resolveStorageRefResource reads the catalog row behind a resource:// handle,
// preferring the binding resolver so unscoped legacy resources get backfilled
// to a concrete instance where their physical location identifies one.
func resolveStorageRefResource(
	ctx context.Context, catalog interfaces.ResourceCatalog, ref string,
) (*types.StoredResource, error) {
	if binder, ok := catalog.(interfaces.ResourceStorageBindingResolver); ok {
		return binder.ResolveStorageBinding(ctx, ref)
	}
	return catalog.Resolve(ctx, ref)
}

// resolveStorageRefBackend resolves an explicit backend-scoped FileService. An
// explicit backend has no silent fallback: serving the bytes from another
// instance would corrupt the attachment lifecycle (reads succeed against
// missing files, deletes hit the wrong bucket).
func resolveStorageRefBackend(
	ctx context.Context, deps storageRefResolution, tenant *types.Tenant, backendID, provider string,
) (interfaces.FileService, string, error) {
	baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	svc, resolvedProvider, err := deps.storageResolver.ResolveFileService(ctx, tenant, backendID, provider, baseDir)
	if err != nil {
		return nil, resolvedProvider, fmt.Errorf("resolve storage backend %s: %w", backendID, err)
	}
	if svc == nil {
		return nil, resolvedProvider, fmt.Errorf("storage backend %s unavailable", backendID)
	}
	return svc, resolvedProvider, nil
}

// resolveStorageRefProvider resolves a legacy unscoped resource by provider: the
// provider alias first, then the workspace's own storage config, then the
// global backend when it matches. Returns nil when no instance can serve
// the provider so the caller decides whether to fail loudly.
func resolveStorageRefProvider(
	ctx context.Context, deps storageRefResolution, tenant *types.Tenant, provider string,
) interfaces.FileService {
	if tenant == nil {
		return nil
	}
	baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	resolved, resolvedProvider, err := deps.storageResolver.ResolveFileService(ctx, tenant, "", provider, baseDir)
	if err == nil && resolved != nil &&
		(resolvedProvider == "" || strings.EqualFold(strings.TrimSpace(resolvedProvider), provider)) {
		return resolved
	}
	if tenantHasProviderConfig(tenant.StorageEngineConfig, provider) {
		inner, _, cfgErr := filesvc.NewFileServiceFromStorageConfig(provider, tenant.StorageEngineConfig, baseDir)
		if cfgErr == nil && inner != nil {
			return filesvc.NewResourceCatalogFileService(inner, deps.resourceCatalog)
		}
	}
	if globalStorageProviderMatches(provider) {
		return deps.fileService
	}
	return nil
}
