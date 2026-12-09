package repository

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"gorm.io/gorm"
)

var ErrKBMemberUnboundFile = errors.New("knowledge base contains files without verified resource bindings")

// rejectUnboundKBFiles runs under the KB lock before its first mode change.
// Current catalog bindings and verifiable originals are accepted. Media
// mentioned by content must already be backed by one of these origins.
func rejectUnboundKBFiles(tx *gorm.DB, kbID string, tenantID uint64) error {
	var resources []struct {
		Handle       string
		PhysicalPath string
		LocationHash string
	}
	err := liveKnowledgeResourceBindings(tx).
		Joins("JOIN resources AS r ON r.id = b.resource_id AND r.tenant_id = b.tenant_id").
		Where("k.knowledge_base_id = ? AND b.tenant_id = ? AND r.deleted_at IS NULL AND r.state = ?",
			kbID, tenantID, types.ResourceStateActive).
		Distinct("r.handle", "r.physical_path", "r.location_hash").Scan(&resources).Error
	if err != nil {
		return err
	}
	verified := make(map[string]bool, len(resources)*2)
	for _, resource := range resources {
		physical := strings.TrimSpace(resource.PhysicalPath)
		if physical == "" || hashKBFilePath(physical) != resource.LocationHash {
			continue
		}
		verified[physical] = true
		reference := types.BuildResourcePath(resource.Handle)
		if _, ok := types.ParseResourcePath(reference); ok {
			verified[reference] = true
		}
	}

	if err := addHistoricalOriginalReferences(tx, kbID, tenantID, verified); err != nil {
		return err
	}

	rows, err := tx.Raw(kbMemberFileReferences,
		sql.Named("kb", kbID), sql.Named("tenant", tenantID)).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, text, metadata, images, video sql.NullString
		if err := rows.Scan(&path, &text, &metadata, &images, &video); err != nil {
			return err
		}
		if (path.String != "" && !verified[path.String]) || !verifiedKBFileText(text.String, verified) {
			return ErrKBMemberUnboundFile
		}
		if metadata.String != "" {
			var value any
			if json.Unmarshal([]byte(metadata.String), &value) != nil || !verifiedKBFileMetadata(value, verified) {
				return ErrKBMemberUnboundFile
			}
		}
		if images.String != "" {
			var values []types.ImageInfo
			if json.Unmarshal([]byte(images.String), &values) != nil {
				return ErrKBMemberUnboundFile
			}
			for _, image := range values {
				if !verifiedKBFilePath(image.URL, verified) || !verifiedKBFilePath(image.OriginalURL, verified) {
					return ErrKBMemberUnboundFile
				}
			}
		}
		if video.String != "" {
			var value types.VideoInfo
			if json.Unmarshal([]byte(video.String), &value) != nil || !verifiedKBFilePath(value.URL, verified) {
				return ErrKBMemberUnboundFile
			}
		}
	}
	return rows.Err()
}

// Both storage spellings of a registered original may appear in the KB, but
// only an exact original in a live document can establish their ownership.
func addHistoricalOriginalReferences(tx *gorm.DB, kbID string, tenantID uint64, verified map[string]bool) error {
	var originals []string
	if err := liveKnowledgeOriginals(tx).
		Where("k.knowledge_base_id = ? AND k.tenant_id = ?", kbID, tenantID).
		Distinct("k.file_path").Pluck("k.file_path", &originals).Error; err != nil {
		return err
	}

	var handles []string
	byHash := make(map[string]string)
	for _, original := range originals {
		if handle, ok := types.ParseResourcePath(original); ok && original == types.BuildResourcePath(handle) {
			handles = append(handles, handle)
		} else if secutils.IsLocalKnowledgeOriginal(original, tenantID) {
			verified[original] = true
			byHash[hashKBFilePath(original)] = original
		} else if backendID, _ := types.WrappedLocalOriginal(original, tenantID); backendID != "" {
			byHash[hashKBFilePath(original)] = original
		}
	}
	if len(handles) == 0 && len(byHash) == 0 {
		return nil
	}
	hashes := make([]string, 0, len(byHash))
	for hash := range byHash {
		hashes = append(hashes, hash)
	}
	var resources []struct {
		Handle, PhysicalPath, LocationHash, StorageBackendID string
	}
	err := tx.Table("resources").Select("handle", "physical_path", "location_hash", "storage_backend_id").
		Where("tenant_id = ? AND deleted_at IS NULL AND state = ?", tenantID, types.ResourceStateActive).
		Where("(handle IN ? OR location_hash IN ?)", handles, hashes).Scan(&resources).Error
	if err != nil {
		return err
	}
	for _, resource := range resources {
		ref := types.BuildResourcePath(resource.Handle)
		if _, ok := types.ParseResourcePath(ref); !ok || hashKBFilePath(resource.PhysicalPath) != resource.LocationHash {
			continue
		}
		if resource.PhysicalPath != byHash[resource.LocationHash] && !slices.Contains(handles, resource.Handle) {
			continue
		}
		if backendID, _ := types.WrappedLocalOriginal(resource.PhysicalPath, tenantID); backendID != "" &&
			resource.StorageBackendID != "" && resource.StorageBackendID != backendID {
			continue
		}
		ids, err := findVerifiedKnowledgeOriginalKBIDs(tx, tenantID, resource.PhysicalPath, []string{resource.PhysicalPath, ref})
		if err != nil {
			return err
		}
		if slices.Contains(ids, kbID) {
			verified[resource.PhysicalPath], verified[ref] = true, true
		}
	}
	for _, physical := range byHash {
		if verified[physical] {
			continue
		}
		ids, err := findVerifiedKnowledgeOriginalKBIDs(tx, tenantID, physical, []string{physical})
		if err != nil {
			return err
		}
		if slices.Contains(ids, kbID) {
			verified[physical] = true
		}
	}
	return nil
}

func hashKBFilePath(path string) string {
	digest := sha256.Sum256([]byte(path))
	return hex.EncodeToString(digest[:])
}

func verifiedKBFilePath(path string, verified map[string]bool) bool {
	path = strings.TrimSpace(path)
	return path == "" || verified[path]
}

func verifiedKBFileText(text string, verified map[string]bool) bool {
	for _, path := range types.StorageReferencePattern.FindAllString(text, -1) {
		if !verified[path] {
			return false
		}
	}
	return true
}

func verifiedKBFileMetadata(value any, verified map[string]bool) bool {
	switch value := value.(type) {
	case string:
		return verifiedKBFileText(value, verified)
	case []any:
		for _, item := range value {
			if !verifiedKBFileMetadata(item, verified) {
				return false
			}
		}
	case map[string]any:
		for _, item := range value {
			if !verifiedKBFileMetadata(item, verified) {
				return false
			}
		}
	}
	return true
}

// Only live content and revisions of live parents can be served. The file
// columns have exact locator semantics; embedded content uses the same token
// grammar as existing reference checks.
const kbMemberFileReferences = `
SELECT file_path, description, CAST(metadata AS TEXT), NULL, NULL
FROM knowledges WHERE knowledge_base_id = @kb AND tenant_id = @tenant AND deleted_at IS NULL
UNION ALL
SELECT NULL, COALESCE(content, '') || ' ' || COALESCE(source_content, ''), CAST(metadata AS TEXT), image_info, video_info
FROM chunks WHERE knowledge_base_id = @kb AND tenant_id = @tenant AND deleted_at IS NULL
UNION ALL
SELECT NULL, COALESCE(content, '') || ' ' || COALESCE(summary, ''), CAST(page_metadata AS TEXT), NULL, NULL
FROM wiki_pages WHERE knowledge_base_id = @kb AND tenant_id = @tenant AND deleted_at IS NULL
UNION ALL
SELECT NULL, rev.content, NULL, NULL, NULL
FROM chunk_revisions AS rev JOIN chunks AS c ON c.id = rev.chunk_id
	AND c.knowledge_base_id = rev.knowledge_base_id AND c.tenant_id = rev.tenant_id AND c.deleted_at IS NULL
WHERE rev.knowledge_base_id = @kb AND rev.tenant_id = @tenant
UNION ALL
SELECT NULL, COALESCE(rev.content, '') || ' ' || COALESCE(rev.summary, ''), NULL, NULL, NULL
FROM wiki_page_revisions AS rev JOIN wiki_pages AS p ON p.id = rev.page_id
	AND p.knowledge_base_id = rev.knowledge_base_id AND p.tenant_id = rev.tenant_id AND p.deleted_at IS NULL
WHERE rev.knowledge_base_id = @kb AND rev.tenant_id = @tenant
`
