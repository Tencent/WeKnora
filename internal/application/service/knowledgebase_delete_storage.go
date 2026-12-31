package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
)

type kbDeleteFileTarget struct {
	path     string
	ownerIDs []string
	relation string
}

type cachedResolvedFileService struct {
	svc      interfaces.FileService
	provider string
}

// kbDeleteStorageCleaner resolves the exact FileService for each source file
// and extracted image belonging to a deleted knowledge base, caching per
// (tenant, backend, provider) tuple across the batch.
type kbDeleteStorageCleaner struct {
	svc        *knowledgeBaseService
	tenantID   uint64
	kbBackend  string
	kbProvider string
	baseDir    string

	tenantLoaded bool
	tenant       *types.Tenant
	tenantErr    error
	cache        map[string]cachedResolvedFileService
}

func newKBDeleteStorageCleaner(
	s *knowledgeBaseService,
	payload types.KBDeletePayload,
) *kbDeleteStorageCleaner {
	return &kbDeleteStorageCleaner{
		svc:        s,
		tenantID:   payload.TenantID,
		kbBackend:  storageBackendID(payload.StorageBackendID),
		kbProvider: strings.ToLower(strings.TrimSpace(payload.StorageProvider)),
		baseDir:    strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR")),
		cache:      make(map[string]cachedResolvedFileService),
	}
}

func (c *kbDeleteStorageCleaner) loadTenant(ctx context.Context) (*types.Tenant, error) {
	if c.tenantLoaded {
		return c.tenant, c.tenantErr
	}
	c.tenantLoaded = true
	if c.svc.tenantRepo != nil && c.tenantID != 0 {
		tenant, err := c.svc.tenantRepo.GetTenantByID(ctx, c.tenantID)
		if err != nil {
			c.tenantErr = fmt.Errorf("load tenant %d for storage cleanup: %w", c.tenantID, err)
			return nil, c.tenantErr
		}
		if tenant != nil {
			c.tenant = tenant
			return c.tenant, nil
		}
	}
	if c.tenantID != 0 {
		c.tenant = &types.Tenant{ID: c.tenantID}
	}
	return c.tenant, nil
}

func (c *kbDeleteStorageCleaner) resolveViaResolver(
	ctx context.Context,
	tenant *types.Tenant,
	backendID, provider string,
) (interfaces.FileService, string, error) {
	backendID = strings.TrimSpace(backendID)
	provider = strings.ToLower(strings.TrimSpace(provider))
	key := fmt.Sprintf("r|%d|%s|%s", tenant.ID, backendID, provider)
	if cached, ok := c.cache[key]; ok {
		return cached.svc, cached.provider, nil
	}
	resolved, resolvedProvider, err := c.svc.storageResolver.ResolveFileService(
		ctx, tenant, backendID, provider, c.baseDir,
	)
	if err != nil {
		return nil, resolvedProvider, err
	}
	resolvedProvider = strings.ToLower(strings.TrimSpace(resolvedProvider))
	// Guard against ResolveBackend falling back to a tenant default backend of
	// a different provider when resolving an explicit legacy provider path.
	if backendID == "" && provider != "" &&
		resolvedProvider != "" && resolvedProvider != provider {
		return nil, resolvedProvider, nil
	}
	if resolved != nil {
		c.cache[key] = cachedResolvedFileService{svc: resolved, provider: resolvedProvider}
	}
	return resolved, resolvedProvider, nil
}

func (c *kbDeleteStorageCleaner) resolveFromTenantConfig(
	tenant *types.Tenant,
	provider string,
) (interfaces.FileService, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if tenant == nil || !tenantHasProviderConfig(tenant.StorageEngineConfig, provider) {
		return nil, nil
	}
	key := fmt.Sprintf("cfg|%d|%s", tenant.ID, provider)
	if cached, ok := c.cache[key]; ok {
		return cached.svc, nil
	}
	inner, resolvedProvider, err := filesvc.NewFileServiceFromStorageConfig(
		provider, tenant.StorageEngineConfig, c.baseDir,
	)
	if err != nil {
		return nil, err
	}
	svc := filesvc.NewResourceCatalogFileService(inner, c.svc.resourceCatalog)
	c.cache[key] = cachedResolvedFileService{svc: svc, provider: resolvedProvider}
	return svc, nil
}

func tenantHasProviderConfig(sec *types.StorageEngineConfig, provider string) bool {
	if sec == nil || provider == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "local":
		return sec.Local != nil
	case "minio":
		return sec.MinIO != nil
	case "cos":
		return sec.COS != nil
	case "tos":
		return sec.TOS != nil
	case "s3":
		return sec.S3 != nil
	case "oss":
		return sec.OSS != nil
	case "ks3":
		return sec.KS3 != nil
	case "obs":
		return sec.OBS != nil
	default:
		return false
	}
}

func globalStorageProviderMatches(expectedProvider string) bool {
	expectedProvider = strings.ToLower(strings.TrimSpace(expectedProvider))
	if expectedProvider == "" {
		return true
	}
	globalProvider := strings.ToLower(strings.TrimSpace(os.Getenv("STORAGE_TYPE")))
	if globalProvider == "" {
		globalProvider = "local"
	}
	return globalProvider == expectedProvider
}

func (c *kbDeleteStorageCleaner) resolveCatalogResource(
	ctx context.Context,
	filePath string,
) (*types.StoredResource, error) {
	if binder, ok := c.svc.resourceCatalog.(interfaces.ResourceStorageBindingResolver); ok {
		return binder.ResolveStorageBinding(ctx, filePath)
	}
	return c.svc.resourceCatalog.Resolve(ctx, filePath)
}

// resolveFileService resolves the FileService responsible for filePath.
// Returns (nil, true, nil) when a catalog resource is already deleted or
// belongs to another tenant (must not be deleted by this KB).
func (c *kbDeleteStorageCleaner) resolveFileService(
	ctx context.Context,
	filePath string,
) (svc interfaces.FileService, skip bool, err error) {
	if _, ok := types.ParseResourcePath(filePath); ok && c.svc.resourceCatalog != nil {
		resource, resErr := c.resolveCatalogResource(ctx, filePath)
		if resErr != nil {
			if isResourceNotFoundError(resErr) {
				return nil, true, nil
			}
			return nil, false, fmt.Errorf("resolve catalog resource %s: %w", filePath, resErr)
		}
		if resource == nil {
			return nil, true, nil
		}
		if resource.TenantID != 0 && c.tenantID != 0 && resource.TenantID != c.tenantID {
			logger.Warnf(ctx,
				"Skipping cross-tenant resource %s during KB delete (resource_tenant=%d, kb_tenant=%d)",
				filePath, resource.TenantID, c.tenantID,
			)
			return nil, true, nil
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
		if c.svc.storageResolver != nil {
			tenant, tenantErr := c.loadTenant(ctx)
			if tenantErr != nil {
				return nil, false, tenantErr
			}
			if backendID != "" {
				resolved, _, resolveErr := c.resolveViaResolver(ctx, tenant, backendID, provider)
				if resolveErr != nil {
					return nil, false, fmt.Errorf(
						"resolve storage backend for resource %s (backend=%s): %w",
						filePath, backendID, resolveErr,
					)
				}
				if resolved != nil {
					return resolved, false, nil
				}
				return nil, false, fmt.Errorf(
					"storage backend %s unavailable for resource %s", backendID, filePath,
				)
			}
			// Unscoped legacy resource: try provider alias, KB backend (when
			// matching provider), tenant StorageEngineConfig, then global env.
			if provider != "" {
				resolved, _, resolveErr := c.resolveViaResolver(ctx, tenant, "", provider)
				if resolveErr == nil && resolved != nil {
					return resolved, false, nil
				}
				if c.kbBackend != "" && (c.kbProvider == "" || c.kbProvider == provider) {
					kbSvc, kbProv, kbErr := c.resolveViaResolver(ctx, tenant, c.kbBackend, c.kbProvider)
					if kbErr != nil {
						return nil, false, fmt.Errorf(
							"resolve KB backend %s for resource %s: %w", c.kbBackend, filePath, kbErr,
						)
					}
					if kbSvc != nil && (kbProv == "" || kbProv == provider) {
						return kbSvc, false, nil
					}
				}
				if cfgSvc, cfgErr := c.resolveFromTenantConfig(tenant, provider); cfgErr != nil {
					return nil, false, cfgErr
				} else if cfgSvc != nil {
					return cfgSvc, false, nil
				}
				if globalStorageProviderMatches(provider) {
					return c.svc.fileSvc, false, nil
				}
				return nil, false, fmt.Errorf(
					"no storage backend available for legacy resource %s (provider=%s)", filePath, provider,
				)
			}
		}
		return c.svc.fileSvc, false, nil
	}

	if backendID, inner, ok := types.ParseStorageBackendPath(filePath); ok {
		if c.svc.storageResolver != nil {
			tenant, tenantErr := c.loadTenant(ctx)
			if tenantErr != nil {
				return nil, false, tenantErr
			}
			resolved, _, resolveErr := c.resolveViaResolver(
				ctx, tenant, backendID, types.ParseProviderScheme(inner),
			)
			if resolveErr != nil {
				return nil, false, fmt.Errorf(
					"resolve storage backend %s for %s: %w", backendID, filePath, resolveErr,
				)
			}
			if resolved != nil {
				return resolved, false, nil
			}
			return nil, false, fmt.Errorf("storage backend %s unavailable for %s", backendID, filePath)
		}
		return c.svc.fileSvc, false, nil
	}

	inferred := types.InferStorageFromFilePath(filePath)
	tenant, tenantErr := c.loadTenant(ctx)
	if tenantErr != nil {
		return nil, false, tenantErr
	}

	if c.svc.storageResolver != nil && tenant != nil {
		if c.kbBackend != "" && (inferred == "" || c.kbProvider == "" || c.kbProvider == inferred) {
			resolved, resolvedProv, resolveErr := c.resolveViaResolver(ctx, tenant, c.kbBackend, c.kbProvider)
			if resolveErr != nil {
				return nil, false, fmt.Errorf(
					"resolve KB storage backend %s for %s: %w", c.kbBackend, filePath, resolveErr,
				)
			}
			if resolved != nil && (inferred == "" || resolvedProv == "" || resolvedProv == inferred) {
				return resolved, false, nil
			}
		}
		if inferred != "" {
			resolved, _, resolveErr := c.resolveViaResolver(ctx, tenant, "", inferred)
			if resolveErr == nil && resolved != nil {
				return resolved, false, nil
			}
			if cfgSvc, cfgErr := c.resolveFromTenantConfig(tenant, inferred); cfgErr != nil {
				return nil, false, fmt.Errorf("create %s file service for %s: %w", inferred, filePath, cfgErr)
			} else if cfgSvc != nil {
				return cfgSvc, false, nil
			}
			if globalStorageProviderMatches(inferred) {
				return c.svc.fileSvc, false, nil
			}
			if resolveErr != nil {
				return nil, false, fmt.Errorf(
					"resolve storage provider %s for %s: %w", inferred, filePath, resolveErr,
				)
			}
			return nil, false, fmt.Errorf("no storage backend available for %s (provider=%s)", filePath, inferred)
		}
		if c.kbProvider != "" {
			resolved, _, resolveErr := c.resolveViaResolver(ctx, tenant, "", c.kbProvider)
			if resolveErr == nil && resolved != nil {
				return resolved, false, nil
			}
			if cfgSvc, cfgErr := c.resolveFromTenantConfig(tenant, c.kbProvider); cfgErr != nil {
				return nil, false, fmt.Errorf("create %s file service for %s: %w", c.kbProvider, filePath, cfgErr)
			} else if cfgSvc != nil {
				return cfgSvc, false, nil
			}
			if globalStorageProviderMatches(c.kbProvider) {
				return c.svc.fileSvc, false, nil
			}
			if resolveErr != nil {
				return nil, false, fmt.Errorf(
					"resolve KB storage provider %s for %s: %w", c.kbProvider, filePath, resolveErr,
				)
			}
		}
		if resolved, _, resolveErr := c.resolveViaResolver(ctx, tenant, "", ""); resolveErr == nil && resolved != nil {
			return resolved, false, nil
		}
	}

	provider := c.kbProvider
	if inferred != "" && (provider == "" || provider != inferred) {
		provider = inferred
	}
	if provider == "" && tenant != nil && tenant.StorageEngineConfig != nil {
		provider = storageEngineDefaultProvider(tenant.StorageEngineConfig)
	}
	if cfgSvc, cfgErr := c.resolveFromTenantConfig(tenant, provider); cfgErr != nil {
		return nil, false, fmt.Errorf("create %s file service for %s: %w", provider, filePath, cfgErr)
	} else if cfgSvc != nil {
		return cfgSvc, false, nil
	}

	return c.svc.fileSvc, false, nil
}

// deleteKnowledgeBaseFiles deletes every physical source file and extracted
// image belonging to a deleted KB from its resolved storage backend(s).
//
// Shared catalog resources still claimed by owners outside this KB are
// preserved. Already-absent objects succeed idempotently for retries. Any real
// storage or backend-resolution failure is returned so Asynq retries before
// chunks, knowledge rows, or tenant storage accounting are dropped.
func (s *knowledgeBaseService) deleteKnowledgeBaseFiles(
	ctx context.Context,
	payload types.KBDeletePayload,
	targets []kbDeleteFileTarget,
) error {
	if len(targets) == 0 {
		return nil
	}

	cleaner := newKBDeleteStorageCleaner(s, payload)

	var errs error
	for _, target := range targets {
		fSvc, skip, resolveErr := cleaner.resolveFileService(ctx, target.path)
		if skip {
			continue
		}
		if resolveErr != nil {
			errs = errors.Join(errs, resolveErr)
			continue
		}
		if fSvc == nil {
			continue
		}

		isCatalogRef := false
		var releasedOwners []string
		if _, ok := types.ParseResourcePath(target.path); ok && s.resourceCatalog != nil && len(target.ownerIDs) > 0 {
			isCatalogRef = true
			releaser := knowledgeResourceOwners(s.resourceCatalog, target.ownerIDs...)
			deletable, released, relErr := releaser.releaseForRetryableDelete(ctx, target.path, target.relation)
			releasedOwners = released
			if relErr != nil {
				errs = errors.Join(errs, fmt.Errorf("release resource %s: %w", target.path, relErr))
				continue
			}
			if !deletable {
				logger.Infof(ctx,
					"Keeping resource %s during KB delete: another owner still references it", target.path)
				continue
			}
		}

		delErr := fSvc.DeleteFile(ctx, target.path)
		if delErr == nil {
			continue
		}
		if isStorageObjectNotFound(delErr) {
			if isCatalogRef && s.resourceCatalog != nil {
				if markErr := s.resourceCatalog.MarkDeleted(ctx, target.path); markErr != nil &&
					!isResourceNotFoundError(markErr) {
					logger.Warnf(ctx, "Failed to mark already-absent resource %s deleted: %v", target.path, markErr)
				}
			}
			continue
		}

		// Restore released owner bindings when DeleteFile fails so the next
		// Asynq retry still discovers markdown-only catalog references.
		if isCatalogRef && s.resourceCatalog != nil {
			restoreReleasedBindings(ctx, s.resourceCatalog, target.path, target.relation, releasedOwners)
		}
		errs = errors.Join(errs, fmt.Errorf("delete file %s: %w", target.path, delErr))
	}
	return errs
}

// collectKBDeleteFileTargets builds the deduplicated physical file/image target
// list together with each path's exact owning knowledge IDs (keeping catalog
// Release work O(targets) instead of O(targets * documents)). External http(s)
// URLs (whitelisted remote images) are excluded so they are never sent to
// object storage DeleteFile.
func (s *knowledgeBaseService) collectKBDeleteFileTargets(
	ctx context.Context,
	knowledgeList []*types.Knowledge,
	chunkImageInfos []interfaces.ChunkImageInfo,
) ([]kbDeleteFileTarget, error) {
	indexByPath := make(map[string]int, len(knowledgeList)+len(chunkImageInfos))
	ownerSeen := make(map[string]map[string]struct{})
	targets := make([]kbDeleteFileTarget, 0, len(knowledgeList)+len(chunkImageInfos))

	add := func(rawPath, ownerID, relation string) {
		p := strings.TrimSpace(rawPath)
		if p == "" || isExternalHTTPURL(p) {
			return
		}
		idx, exists := indexByPath[p]
		if !exists {
			idx = len(targets)
			indexByPath[p] = idx
			targets = append(targets, kbDeleteFileTarget{path: p, relation: relation})
		}
		if ownerID == "" {
			return
		}
		seen := ownerSeen[p]
		if seen == nil {
			seen = make(map[string]struct{}, 1)
			ownerSeen[p] = seen
		}
		if _, dup := seen[ownerID]; !dup {
			seen[ownerID] = struct{}{}
			targets[idx].ownerIDs = append(targets[idx].ownerIDs, ownerID)
		}
	}

	for _, knowledge := range knowledgeList {
		if knowledge == nil {
			continue
		}
		add(knowledge.FilePath, knowledge.ID, types.ResourceRelationSourceFile)
	}

	// Catalog handles come from the verified binding list below. Untrusted
	// legacy ImageInfo can identify exports but cannot select source files.
	tenantID, _ := types.TenantIDFromContext(ctx)
	for _, ci := range chunkImageInfos {
		for _, url := range collectImageURLs(ctx, []string{ci.ImageInfo}) {
			if utils.ValidateKBScopedStoragePath(url, tenantID) == nil {
				add(url, ci.KnowledgeID, types.ResourceRelationExtractedImage)
			}
		}
	}

	if s.resourceCatalog != nil {
		for _, knowledge := range knowledgeList {
			if knowledge == nil || knowledge.ID == "" {
				continue
			}
			refs, err := s.resourceCatalog.ListReferencesByOwner(ctx, types.ResourceOwnerKnowledge, knowledge.ID)
			if err != nil {
				return nil, fmt.Errorf("list resource bindings for knowledge %s: %w", knowledge.ID, err)
			}
			for _, ref := range refs {
				add(ref, knowledge.ID, types.ResourceRelationAttachment)
			}
		}
	}

	return targets, nil
}

// isExternalHTTPURL reports whether p is a third-party HTTP(S) URL (such as a
// whitelisted KeepOriginalURL remote image) rather than a WeKnora-managed
// storage object. Legacy COS URLs are recognized by InferStorageFromFilePath
// and return false so they continue to be cleaned up.
func isExternalHTTPURL(p string) bool {
	lower := strings.ToLower(strings.TrimSpace(p))
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return false
	}
	return types.InferStorageFromFilePath(p) == ""
}

// releaseForRetryableDelete drops this releaser's exact owner claims on ref
// and reports whether the bytes are now unreferenced. If a transient catalog
// error occurs partway through releasing multiple owners, already-released
// bindings are restored best-effort so retries never lose track of ref.
func (r *resourceReleaser) releaseForRetryableDelete(
	ctx context.Context,
	ref string,
	relation string,
) (deletable bool, released []string, err error) {
	if r == nil || r.catalog == nil {
		return true, nil, nil
	}
	remaining := int64(-1)
	for _, ownerID := range r.ownerIDs {
		count, relErr := r.catalog.Release(ctx, ref, r.ownerType, ownerID)
		if relErr != nil {
			if isResourceNotFoundError(relErr) {
				// Already deleted on an earlier attempt.
				return false, released, nil
			}
			// Release runs DeleteBinding before CountBindings, so ownerID's
			// binding may already be gone when relErr occurred; restore it too.
			restoreReleasedBindings(ctx, r.catalog, ref, relation, append(released, ownerID))
			return false, nil, relErr
		}
		released = append(released, ownerID)
		if count >= 0 {
			remaining = count
		}
	}
	return remaining <= 0, released, nil
}

func restoreReleasedBindings(
	ctx context.Context,
	catalog interfaces.ResourceCatalog,
	ref, relation string,
	ownerIDs []string,
) {
	if catalog == nil || len(ownerIDs) == 0 {
		return
	}
	if relation == "" {
		relation = types.ResourceRelationAttachment
	}
	for _, ownerID := range ownerIDs {
		if bindErr := catalog.Bind(ctx, ref, types.ResourceOwnerKnowledge, ownerID, relation); bindErr != nil &&
			!isResourceNotFoundError(bindErr) {
			logger.Warnf(ctx, "Failed to restore binding for %s (owner=%s) after delete failure: %v",
				ref, ownerID, bindErr)
		}
	}
}

func isResourceNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrResourceNotFound) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "resource not found")
}

// isStorageObjectNotFound identifies explicit object-absence errors so retries
// are idempotent without masking bucket/auth/network/mismatch failures.
func isStorageObjectNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) || isResourceNotFoundError(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "nosuchkey") ||
		strings.Contains(msg, "no such file or directory") ||
		strings.Contains(msg, "object does not exist")
}
