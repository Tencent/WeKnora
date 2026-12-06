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
	return wikiDigest([]any{
		wikiManualProofKey, wikiPageDigest(page), page.Version, page.LastEditSource, page.LastEditorID,
	})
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

// A new authenticated human-authored page starts a manual lineage. Later
// writes extend its exact previous seal or attest a complete legacy human
// history inside the page lock. Generated origins cannot be relabeled.
func sealWikiManualMutation(
	ctx context.Context, db *gorm.DB, before, page *types.WikiPage, prior ...*WikiMCPProvenance,
) error {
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
		var err error
		if len(prior) == 1 && prior[0] != nil {
			seal = *prior[0]
		} else {
			err = db.Where("page_id=?", before.ID).Take(&seal).Error
		}
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				trusted, err := attestLegacyManualOrigin(db, before)
				if err != nil || !trusted {
					return err
				}
			} else {
				return err
			}
		} else if verifyWikiManualSeal(before, &seal) != nil {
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
	seal := WikiMCPProvenance{
		PageID: page.ID, TenantID: page.TenantID, KnowledgeBaseID: page.KnowledgeBaseID,
		PageSHA256: wikiPageDigest(page), DependencySHA256: wikiDigest(values), SourceVersions: string(encoded),
	}
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "page_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"tenant_id", "knowledge_base_id", "page_sha256", "dependency_sha256", "source_versions",
		}),
	}).Create(&seal).Error
}

func readWikiManualSeal(db *gorm.DB, page *types.WikiPage) (*WikiMCPProvenance, error) {
	if page.LastEditorID == "" || len(page.SourceRefs) != 0 || len(page.ChunkRefs) != 0 ||
		(page.LastEditSource != types.WikiEditSourceUser && page.LastEditSource != types.WikiEditSourceRevert) {
		return nil, nil
	}
	var seal WikiMCPProvenance
	err := db.Where("page_id=?", page.ID).Take(&seal).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if verifyWikiManualSeal(page, &seal) != nil {
		return nil, nil
	}
	return &seal, nil
}

// Incoming links are derived metadata outside the signed body. Restore only
// the exact proof captured under the row lock, after confirming that none of
// its content, identity, authorship or version dependencies changed.
func restoreWikiManualBacklinkSeal(db *gorm.DB, page *types.WikiPage, seal *WikiMCPProvenance) error {
	if seal == nil {
		return nil
	}
	if err := verifyWikiManualSeal(page, seal); err != nil {
		return err
	}
	return db.Create(seal).Error
}

// An authenticated save may attest an old human-authored lineage only when
// its complete server-recorded history survives back to version one. A human
// edit of generated content has a pipeline revision and fails this check;
// missing/pruned history cannot be inferred. Reads never run this operation.
func attestLegacyManualOrigin(db *gorm.DB, page *types.WikiPage) (bool, error) {
	if page.Version < 1 || page.Version > 5000 || page.LastEditorID == "" ||
		page.LastEditSource != types.WikiEditSourceUser || len(page.SourceRefs) != 0 || len(page.ChunkRefs) != 0 {
		return false, nil
	}
	var history struct{ Total, Trusted int64 }
	err := db.Table("wiki_page_revisions").Select("count(*) AS total, "+
		"COALESCE(sum(CASE WHEN edit_source IN (?,?) AND editor_id<>'' THEN 1 ELSE 0 END),0) AS trusted",
		types.WikiEditSourceUser, types.WikiEditSourceRevert).
		Where("page_id=? AND tenant_id=? AND knowledge_base_id=? AND version>=1 AND version<?",
			page.ID, page.TenantID, page.KnowledgeBaseID, page.Version).
		Scan(&history).Error
	return err == nil && history.Total == int64(page.Version-1) && history.Trusted == history.Total, err
}

func wikiManualReadProof(db *gorm.DB, page *types.WikiPage) (*wikiGenerationProof, error) {
	if err := access.CheckPortalWikiReadBinding(db.Statement.Context, page.TenantID, page.KnowledgeBaseID); err != nil {
		return nil, err
	}
	if err := types.CheckPrivateKBRead(db, "", page.KnowledgeBaseID); err != nil {
		return nil, err
	}
	var count int64
	err := db.Table("knowledge_bases kb").
		Joins("JOIN tenants t ON t.id=kb.tenant_id AND t.deleted_at IS NULL AND t.status='active'").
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
