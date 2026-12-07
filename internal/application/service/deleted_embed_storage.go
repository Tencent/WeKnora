package service

import (
	"context"
	stderrors "errors"
	"os"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/storageurl"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// DeletedEmbedStorageCleaner reclaims unreferenced files of deleted Embed
// sessions. Tombstones remain the durable retry inventory, including on restart.
type DeletedEmbedStorageCleaner struct {
	messageRepo     interfaces.MessageRepository
	messageService  interfaces.MessageService
	resourceCatalog interfaces.ResourceCatalog
	fileService     interfaces.FileService
	tenantService   interfaces.TenantService
	storageResolver interfaces.StorageBackendResolver
	afterSession    string
}

// NewDeletedEmbedStorageCleaner shares guarded reclamation between GC and the administrator API.
func NewDeletedEmbedStorageCleaner(
	repo interfaces.MessageRepository, messages interfaces.MessageService,
	catalog interfaces.ResourceCatalog, files interfaces.FileService,
	tenants interfaces.TenantService, resolver interfaces.StorageBackendResolver,
) *DeletedEmbedStorageCleaner {
	return &DeletedEmbedStorageCleaner{
		messageRepo: repo, messageService: messages,
		resourceCatalog: catalog, fileService: files, tenantService: tenants, storageResolver: resolver,
	}
}

// Sweep bounds the number of sessions per tick. The cursor wraps so failed or
// previously shared objects are reconsidered after other owners disappear.
// The process-lifetime runner calls it serially.
func (h *DeletedEmbedStorageCleaner) Sweep(ctx context.Context) error {
	const batchSize = 50
	sessions, err := h.messageRepo.ListDeletedEmbedSessions(ctx, h.afterSession, batchSize)
	if err != nil {
		return err
	}
	var failures []error
	for _, session := range sessions {
		if err := ctx.Err(); err != nil {
			return stderrors.Join(append(failures, err)...)
		}
		scoped := types.WithExecutionTenant(ctx, session.TenantID)
		if err := h.cleanupSession(scoped, session.ID); err != nil {
			failures = append(failures, err)
		}
		h.afterSession = session.ID
	}
	if len(sessions) < batchSize {
		h.afterSession = ""
	}
	return stderrors.Join(failures...)
}

func (h *DeletedEmbedStorageCleaner) cleanupSession(ctx context.Context, id string) error {
	var after types.ArtifactPurgeCursor
	failed := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := h.messageService.PrepareDeletedEmbedArtifacts(ctx, id, after)
		if err != nil {
			return err
		}
		for _, candidate := range page.Candidates {
			if h.PurgeArtifactBlob(ctx, types.MustTenantIDFromContext(ctx), candidate) == "failed" {
				failed = true
			}
		}
		// Retry the session from the beginning on the next sweep. The persisted
		// URLs survive partial success, and failures cannot starve later sessions.
		if page.Next == nil {
			if failed {
				return stderrors.New("deleted embed session storage cleanup failed")
			}
			return nil
		}
		after = *page.Next
	}
}

func (h *DeletedEmbedStorageCleaner) resolveArtifactFileService(
	ctx context.Context, ownerTenantID uint64, path, storageBackendID, label string,
) (interfaces.FileService, context.Context, bool) {
	ctx = types.WithExecutionTenant(ctx, ownerTenantID)
	if h.fileService == nil {
		return nil, ctx, false
	}
	if h.tenantService == nil {
		return h.fileService, ctx, true
	}
	tenant, err := h.tenantService.GetTenantByID(ctx, ownerTenantID)
	if err != nil || tenant == nil {
		return nil, ctx, false
	}
	backendID, providerPath, scoped := types.ParseStorageBackendPath(path)
	if !scoped {
		providerPath = path
	}
	if storageBackendID != "" {
		backendID = storageBackendID
	}
	fileService, _, ok := filesvc.ResolveTenantFileServiceWithFallback(
		ctx,
		label,
		tenant,
		backendID,
		types.ParseProviderScheme(providerPath),
		storageurl.LocalStorageBaseDir(),
		h.storageResolver,
		h.fileService,
	)
	if !ok {
		return nil, ctx, false
	}
	return fileService, ctx, true
}

// PurgeArtifactBlob keeps legacy paths and resources whose ownership cannot be
// verified. Physical reclamation requires both the artifact-row and catalog
// guards; neither alone covers forks and knowledge-base attachments.
func (h *DeletedEmbedStorageCleaner) PurgeArtifactBlob(
	ctx context.Context, tenantID uint64, candidate types.ArtifactPurgeCandidate,
) string {
	if _, ok := types.ParseResourcePath(candidate.URL); !ok || h.resourceCatalog == nil {
		return "retained"
	}
	path, resource, err := h.resourceCatalog.ResolvePath(ctx, candidate.URL)
	if err != nil && !stderrors.Is(err, ErrResourceNotFound) {
		logger.Warnf(ctx, "artifact cleanup: catalog lookup failed: %v", err)
		return "failed"
	}
	if err != nil || resource == nil || resource.TenantID != tenantID {
		// This also covers resources a previous pass already removed. Never
		// guess a provider path or delete under an unverified tenant.
		logger.Warnf(ctx, "artifact cleanup: unresolved resource retained: %v", err)
		return "retained"
	}
	if candidate.CanDelete {
		aliases := []string{path}
		if resource.StorageBackendID != "" {
			aliases = append(aliases, types.BuildStorageBackendPath(resource.StorageBackendID, path))
		}
		if h.messageService == nil {
			return "failed"
		}
		live, err := h.messageService.HasLiveArtifactReferences(ctx, aliases...)
		if err != nil {
			logger.Warnf(ctx, "artifact cleanup: legacy reference check failed: %v", err)
			return "failed"
		}
		candidate.CanDelete = !live
	}
	remaining := int64(-1)
	for _, messageID := range candidate.MessageIDs {
		remaining, err = h.resourceCatalog.Release(ctx, candidate.URL, types.ResourceOwnerMessage, messageID)
		if err != nil {
			logger.Warnf(ctx, "artifact cleanup: binding release failed: %v", err)
			return "failed"
		}
	}
	if remaining != 0 || !candidate.CanDelete {
		return "retained"
	}
	fileService, blobCtx, ok := h.resolveArtifactFileService(
		ctx, tenantID, path, resource.StorageBackendID, "artifact cleanup",
	)
	if !ok {
		return "failed"
	}
	if err := fileService.DeleteFile(blobCtx, candidate.URL); err != nil {
		// Bytes may have been removed before a catalog/database failure.
		// Finish the tombstone instead of retrying a missing local file forever.
		if stderrors.Is(err, os.ErrNotExist) {
			if err := h.resourceCatalog.MarkDeleted(ctx, candidate.URL); err == nil {
				return "removed"
			}
		}
		logger.Warnf(ctx, "artifact cleanup: storage delete failed: %v", err)
		return "failed"
	}
	return "removed"
}
