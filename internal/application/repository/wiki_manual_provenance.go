package repository

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// This domain cannot be issued by generation: its input keys are actual
// knowledge IDs. Legacy unsealed pages never acquire authority by being read.
const wikiManualProofKey = "knowhub:manual-page:v1"

func wikiManualVersion(page *types.WikiPage) string {
	return wikiDigest([]any{wikiManualProofKey, wikiPageDigest(page), page.Version, page.LastEditSource, page.LastEditorID})
}

func isWikiManualSeal(seal *WikiMCPProvenance) bool {
	if seal == nil {
		return false
	}
	var values map[string]string
	return json.Unmarshal([]byte(seal.SourceVersions), &values) == nil && values[wikiManualProofKey] != ""
}

func verifyWikiManualSeal(page *types.WikiPage, seal *WikiMCPProvenance) error {
	var values map[string]string
	if page == nil || seal == nil || page.DeletedAt.Valid || page.Version < 1 ||
		page.LastEditorID == "" || len(page.SourceRefs) != 0 || len(page.ChunkRefs) != 0 ||
		(page.LastEditSource != types.WikiEditSourceUser && page.LastEditSource != types.WikiEditSourceRevert) ||
		seal.PageID != page.ID || seal.TenantID != page.TenantID || seal.KnowledgeBaseID != page.KnowledgeBaseID ||
		seal.PageSHA256 != wikiPageDigest(page) || json.Unmarshal([]byte(seal.SourceVersions), &values) != nil ||
		len(values) != 1 || values[wikiManualProofKey] != wikiManualVersion(page) ||
		wikiDigest(values) != seal.DependencySHA256 {
		return ErrWikiMCPUnverified
	}
	return nil
}

// Only a new authenticated human-authored page starts a manual lineage. Later
// writes must extend its exact previous sealed version inside the page lock.
// Editing a generated/unsealed page cannot retroactively bless its origins.
func sealWikiManualMutation(db *gorm.DB, ctx context.Context, before, page *types.WikiPage) error {
	if types.WikiEditSourceFromContext(ctx) != types.WikiEditSourceUser &&
		types.WikiEditSourceFromContext(ctx) != types.WikiEditSourceRevert {
		return nil
	}
	user, ok := types.UserIDFromContext(ctx)
	if !ok || user == "" || user != page.LastEditorID || len(page.SourceRefs) != 0 || len(page.ChunkRefs) != 0 {
		return nil
	}
	if _, generated := WikiMCPGenerationTenant(ctx); generated {
		return ErrWikiMCPUnverified
	}
	if before != nil {
		var seal WikiMCPProvenance
		if err := db.Where("page_id=?", before.ID).Take(&seal).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if verifyWikiManualSeal(before, &seal) != nil {
			return nil
		}
	} else if page.Version != 1 || types.WikiEditSourceFromContext(ctx) != types.WikiEditSourceUser {
		return nil
	}
	values := map[string]string{wikiManualProofKey: wikiManualVersion(page)}
	encoded, err := json.Marshal(values)
	if err != nil {
		return err
	}
	seal := WikiMCPProvenance{PageID: page.ID, TenantID: page.TenantID, KnowledgeBaseID: page.KnowledgeBaseID,
		PageSHA256: wikiPageDigest(page), DependencySHA256: wikiDigest(values), SourceVersions: string(encoded)}
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "page_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"tenant_id", "knowledge_base_id", "page_sha256", "dependency_sha256", "source_versions"})}).Create(&seal).Error
}

func wikiManualReadProof(db *gorm.DB, page *types.WikiPage) (*wikiGenerationProof, error) {
	if err := access.CheckPortalWikiAuthority(db.Statement.Context, page.TenantID, page.KnowledgeBaseID); err != nil {
		return nil, err
	}
	if err := types.CheckPrivateKBRead(db, "", page.KnowledgeBaseID); err != nil {
		return nil, err
	}
	var count int64
	err := db.Table("knowledge_bases kb").Joins("JOIN tenants t ON t.id=kb.tenant_id AND t.deleted_at IS NULL AND t.status='active'").
		Where("kb.id=? AND kb.tenant_id=? AND kb.deleted_at IS NULL AND kb.type='document' AND kb.is_temporary=false",
			page.KnowledgeBaseID, page.TenantID).Count(&count).Error
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, ErrWikiMCPUnverified
	}
	return &wikiGenerationProof{Tenant: page.TenantID, KB: page.KnowledgeBaseID}, nil
}
