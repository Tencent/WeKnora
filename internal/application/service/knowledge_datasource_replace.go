package service

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// errInvalidJSONContent marks a synchronous JSON validation rejection during
// datasource replacement so sync treats it as a permanent per-item rejection
// without changing the HTTP upload API's error code.
var errInvalidJSONContent = errors.New("invalid JSON content")

var errNotionCreateOutcomeUnknown = errors.New("notion attachment create outcome is unknown")

// knowledgeReplacement is local to a single creation pipeline; a successful
// persist switches the live rows before that pipeline can enqueue a worker.
type knowledgeReplacement struct {
	previous  *types.Knowledge
	metadata  map[string]string
	tagIDs    []string
	committed bool
	keepFile  bool // a failed commit/read may still have published the new path
}

func (s *knowledgeService) checkKnowledgeForCreation(ctx context.Context, tenantID uint64, kbID string,
	replacement *knowledgeReplacement, params *types.KnowledgeCheckParams,
) (bool, *types.Knowledge, error) {
	if replacement != nil {
		params.ExcludeKnowledgeID = replacement.previous.ID
	}
	return s.repo.CheckKnowledgeExists(ctx, tenantID, kbID, params)
}

func (s *knowledgeService) persistKnowledgeForCreation(ctx context.Context, knowledge *types.Knowledge,
	replacement *knowledgeReplacement,
) error {
	if replacement == nil {
		err := s.repo.CreateKnowledge(ctx, knowledge)
		if err == nil || !canonicalNotionKnowledge(knowledge) {
			return err
		}
		// This UUID belongs only to this attempt. A failed read is not proof
		// that COMMIT rolled back, so the staged file must stay available.
		current, readErr := s.repo.GetKnowledgeByID(context.WithoutCancel(ctx), knowledge.TenantID, knowledge.ID)
		if current == nil && (readErr == nil || errors.Is(readErr, repository.ErrKnowledgeNotFound)) {
			return err
		}
		if readErr != nil || current.ID != knowledge.ID || current.TenantID != knowledge.TenantID ||
			current.KnowledgeBaseID != knowledge.KnowledgeBaseID || current.FilePath != knowledge.FilePath ||
			current.GetMetadata()["datasource_id"] != knowledge.GetMetadata()["datasource_id"] ||
			current.GetMetadata()["external_id"] != knowledge.GetMetadata()["external_id"] {
			return errors.Join(errNotionCreateOutcomeUnknown, err, readErr)
		}
		logger.Warnf(ctx, "Notion attachment %s committed despite reported error: %v", knowledge.ID, err)
		return nil
	}
	// URL creation normally has no datasource metadata. Include it in the same
	// INSERT so a committed replacement is immediately discoverable on retry.
	metadata, err := mergeKnowledgeMetadata(knowledge.Metadata, replacement.metadata)
	if err != nil {
		return err
	}
	knowledge.Metadata = metadata
	if err := s.repo.ReplaceKnowledge(ctx, replacement.previous, knowledge, replacement.tagIDs); err != nil {
		// A commit can succeed while its acknowledgement is lost. Only discard
		// the staged file when a read confirms the previous row is still live.
		cleanupCtx := context.WithoutCancel(ctx)
		old, oldErr := s.repo.GetKnowledgeByID(cleanupCtx, replacement.previous.TenantID, replacement.previous.ID)
		if oldErr == nil && old != nil {
			return err
		}
		current, readErr := s.repo.GetKnowledgeByID(cleanupCtx, knowledge.TenantID, knowledge.ID)
		if readErr != nil || current == nil {
			replacement.keepFile = true
			return err
		}
		logger.Warnf(ctx, "Knowledge replacement %s committed despite reported error: %v", knowledge.ID, err)
	}
	replacement.committed = true
	return nil
}

// ReplaceKnowledgeFromDataSource preserves the previous row and its resources
// until validation, file storage and the replacement INSERT succeed. The DB
// transaction covers both knowledge rows and new tag relations; parsing remains asynchronous
// and cleanup of the retired row's external resources is best-effort after commit.
func (s *knowledgeService) ReplaceKnowledgeFromDataSource(ctx context.Context, knowledgeID string,
	item *types.FetchedItem, metadata map[string]string, tagIDs []string, channel string,
) (*types.Knowledge, error) {
	if item == nil || (len(item.Content) == 0 && item.URL == "") {
		return nil, fmt.Errorf("item has neither content nor URL")
	}
	plan, err := s.planKnowledgeDelete(ctx, []string{knowledgeID})
	if err != nil {
		return nil, err
	}
	if len(plan.knowledge) != 1 {
		return nil, fmt.Errorf("datasource replacement snapshot is missing")
	}
	previous := plan.knowledge[0]
	stored := previous.GetMetadata()
	if item.IdentityMigration != nil {
		if !validNotionIdentityMigration(previous, item, metadata, channel) {
			return nil, fmt.Errorf("invalid Notion attachment migration snapshot")
		}
	} else if metadata["datasource_id"] == "" || metadata["external_id"] == "" ||
		stored["datasource_id"] != metadata["datasource_id"] || stored["external_id"] != metadata["external_id"] {
		return nil, fmt.Errorf("datasource knowledge identity changed")
	}
	if err := s.validateKnowledgeTagIDs(plan.ctx, previous.TenantID, previous.KnowledgeBaseID, tagIDs); err != nil {
		return nil, err
	}
	replacement := &knowledgeReplacement{previous: previous, metadata: metadata, tagIDs: tagIDs}
	var created *types.Knowledge
	if len(item.Content) > 0 {
		file, buildErr := bytesToFileHeader(item.Content, item.FileName)
		if buildErr != nil {
			return nil, fmt.Errorf("build file header: %w", buildErr)
		}
		if err := ValidateJSONUploadContent(item.FileName, file); err != nil {
			var appErr *werrors.AppError
			if errors.As(err, &appErr) {
				return nil, fmt.Errorf("%w: %w", errInvalidJSONContent, appErr)
			}
			return nil, err
		}
		created, err = s.createKnowledgeFromFile(plan.ctx, previous.KnowledgeBaseID, file, metadata,
			nil, item.FileName, tagIDs, channel, nil, replacement)
	} else {
		created, err = s.createKnowledgeFromURL(plan.ctx, previous.KnowledgeBaseID, item.URL, item.FileName,
			"", nil, item.Title, tagIDs, channel, nil, replacement)
	}
	if !replacement.committed {
		return created, err
	}

	// Never run the delete cascade before the INSERT commits: rollback cannot
	// restore an object-store file, vector index, graph or wiki contribution.
	// The old row is already soft-deleted, so do not mark/save it again (which
	// could resurrect it). Keep the tombstone if external cleanup fails.
	plan.rowsDeleted = true
	plan.ctx = context.WithoutCancel(plan.ctx)
	if cleanupErr := s.executeKnowledgeDelete(plan, true); cleanupErr != nil {
		logger.Warnf(plan.ctx, "Replacement committed; failed to clean retired knowledge %s: %v",
			knowledgeID, cleanupErr)
	} else if cleanupErr := s.repo.HardDeleteKnowledge(plan.ctx, previous.TenantID, knowledgeID); cleanupErr != nil {
		logger.Warnf(plan.ctx, "Replacement committed; failed to remove retired knowledge %s: %v",
			knowledgeID, cleanupErr)
	}
	return created, err
}

func canonicalNotionKnowledge(knowledge *types.Knowledge) bool {
	metadata := knowledge.GetMetadata()
	page, block := metadata[types.MetaKeyNotionPageID], metadata[types.MetaKeyNotionBlockID]
	return knowledge.Channel == types.ChannelNotion && knowledge.Type == "file" && page != "" && block != "" &&
		metadata["datasource_id"] != "" && metadata["channel"] == types.ChannelNotion &&
		metadata["object_type"] == "attachment" && metadata["source_resource_id"] == page &&
		metadata["external_id"] == types.SubtreeChildID(page, "file", block)
}

func matchesNotionLegacySnapshot(knowledge *types.Knowledge, kbID, dataSourceID, pageID string,
	previous *types.DataSourceIdentityMigration,
) bool {
	if previous == nil || knowledge == nil {
		return false
	}
	metadata := knowledge.GetMetadata()
	return knowledge.ID == previous.PreviousKnowledgeID && knowledge.KnowledgeBaseID == kbID &&
		!previous.PreviousUpdatedAt.IsZero() && knowledge.UpdatedAt.Equal(previous.PreviousUpdatedAt) &&
		knowledge.Type == "file" && knowledge.Channel == types.ChannelNotion && dataSourceID != "" && pageID != "" &&
		metadata["channel"] == types.ChannelNotion && metadata["object_type"] == "attachment" &&
		metadata["datasource_id"] == dataSourceID && metadata["source_resource_id"] == pageID &&
		metadata["external_id"] == previous.PreviousExternalID &&
		strings.HasPrefix(previous.PreviousExternalID, pageID+":") &&
		len(previous.PreviousExternalID) > len(pageID)+1 &&
		metadata[types.MetaKeyNotionBlockID] == "" &&
		(metadata[types.MetaKeyNotionPageID] == "" || metadata[types.MetaKeyNotionPageID] == pageID)
}

func validNotionIdentityMigration(previous *types.Knowledge, item *types.FetchedItem,
	metadata map[string]string, channel string,
) bool {
	page, block := metadata[types.MetaKeyNotionPageID], metadata[types.MetaKeyNotionBlockID]
	if channel != types.ChannelNotion || page == "" || block == "" || strings.Contains(page+block, "#") ||
		!matchesNotionLegacySnapshot(previous, previous.KnowledgeBaseID, metadata["datasource_id"], page,
			item.IdentityMigration) || metadata["channel"] != types.ChannelNotion ||
		metadata["object_type"] != "attachment" ||
		metadata["source_resource_id"] != page || item.SourceResourceID != page ||
		metadata["external_id"] != types.SubtreeChildID(page, "file", block) ||
		item.ExternalID != metadata["external_id"] ||
		metadata[types.MetaKeyNotionAttachmentSnapshotComplete] != "true" ||
		metadata[types.MetaKeyLegacyExternalID] != item.IdentityMigration.PreviousExternalID || len(item.Content) == 0 {
		return false
	}
	switch metadata[types.MetaKeyNotionIdentityAssignment] {
	case "filename_fallback":
		return item.IdentityMigration.PreviousExternalID == page+":"+item.FileName
	case "payload_match":
		return previous.FileHash != "" &&
			strings.EqualFold(previous.FileHash, fmt.Sprintf("%x", md5.Sum(item.Content))) &&
			strings.EqualFold(previous.FileType, getFileType(item.FileName))
	default:
		return false
	}
}

// RetireNotionAttachment retires only the exact legacy row pinned by the batch
// plan. The CAS must confirm success before any non-transactional cleanup runs.
func (s *knowledgeService) RetireNotionAttachment(ctx context.Context, kbID, dataSourceID, pageID string,
	previous *types.DataSourceIdentityMigration,
) error {
	if previous == nil || previous.PreviousKnowledgeID == "" {
		return fmt.Errorf("missing Notion attachment retirement snapshot")
	}
	plan, err := s.planKnowledgeDelete(ctx, []string{previous.PreviousKnowledgeID})
	if err != nil {
		return err
	}
	if len(plan.knowledge) != 1 {
		return fmt.Errorf("notion attachment retirement snapshot is missing")
	}
	knowledge := plan.knowledge[0]
	if !matchesNotionLegacySnapshot(knowledge, kbID, dataSourceID, pageID, previous) {
		return fmt.Errorf("notion attachment retirement snapshot changed")
	}
	if err := s.repo.RetireNotionAttachment(plan.ctx, knowledge); err != nil {
		// With no newly inserted UUID, absence cannot prove that THIS attempt
		// committed (another worker may have retired and cleaned it already).
		return fmt.Errorf("retire Notion attachment: %w", err)
	}
	plan.rowsDeleted = true
	plan.ctx = context.WithoutCancel(plan.ctx)
	if cleanupErr := s.executeKnowledgeDelete(plan, true); cleanupErr != nil {
		logger.Warnf(plan.ctx, "Notion attachment retired; resource cleanup failed for %s: %v",
			knowledge.ID, cleanupErr)
	} else if cleanupErr := s.repo.HardDeleteKnowledge(plan.ctx, knowledge.TenantID, knowledge.ID); cleanupErr != nil {
		logger.Warnf(plan.ctx, "Notion attachment retired; tombstone cleanup failed for %s: %v",
			knowledge.ID, cleanupErr)
	}
	return nil
}

// Replacement tags were inserted with the row transaction. Normal uploads keep
// their existing validation/persistence behavior.
func (s *knowledgeService) attachCreationTags(ctx context.Context, knowledge *types.Knowledge,
	tagIDs []string, replacement *knowledgeReplacement,
) error {
	if replacement == nil {
		return s.setAndAttachKnowledgeTags(ctx, knowledge.TenantID, knowledge.KnowledgeBaseID, knowledge, tagIDs)
	}
	s.attachTagsToKnowledge(ctx, knowledge)
	return nil
}

// Retirement used to free this storage before creation checked quota. Preserve
// that allowance without changing the shared tenant snapshot before commit.
func knowledgeCreationStorageUsed(tenant *types.Tenant, replacement *knowledgeReplacement) int64 {
	used := tenant.StorageUsed
	if replacement != nil {
		used -= replacement.previous.StorageSize
	}
	return used
}
