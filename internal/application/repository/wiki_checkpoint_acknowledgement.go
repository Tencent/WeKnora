package repository

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// WikiCheckpointApplicationKey binds the actual contribution context. The
// existing epoch fences remain part of admission and cached-output restoration.
func WikiCheckpointApplicationKey(input WikiCheckpointInput, contextData map[string]string) string {
	return wikiDigest([]any{
		"wiki-page-application-v2", input.TenantID, input.KnowledgeBaseID,
		input.DocumentIDs, input.SourceRevision, input.SourceContentHash, input.SourceSetFingerprint,
		input.PageSlug, input.ModelID, input.ModelConfigFingerprint, input.PromptVersion, contextData,
	})
}

// WikiCheckpointAcknowledgeCurrent checks an already committed postcondition;
// it never returns saved model text, updates a page/proof, or authorizes a
// generated/generating receipt. Unrelated generation-fence changes must not
// charge again for a contribution whose complete live proof, exact committed
// body, actual source inputs and current model/instructions/context still match.
func WikiCheckpointAcknowledgeCurrent(ctx context.Context, repo interfaces.WikiPageRepository,
	input WikiCheckpointInput, contextData map[string]string,
) (bool, error) {
	r, ok := repo.(*wikiPageRepository)
	proof, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || r.db.Name() != "postgres" || proof == nil || input.PageID == "" ||
		input.PageEditSource != types.WikiEditSourcePipeline || !wikiCheckpointSourceReady(ctx, repo, input) {
		return false, nil
	}
	var rows []wikiCheckpointRow
	if err := privateWikiCheckpointDB(r.db.WithContext(ctx)).Table("wiki_generation_checkpoints").
		Select("checkpoint_key,application_key,input_fingerprints,persisted_page_id,persisted_page_etag").
		Where("tenant_id=? AND knowledge_base_id=? AND page_slug=? AND state='persisted' "+
			"AND persisted_page_id=? AND persisted_page_etag=?",
			input.TenantID, input.KnowledgeBaseID, input.PageSlug, input.PageID, input.PageETag).
		Order("updated_at DESC,checkpoint_key").Limit(16).Find(&rows).Error; err != nil {
		return false, ErrWikiCheckpointUnavailable
	}
	for _, row := range rows {
		var prior WikiCheckpointInput
		if json.Unmarshal(row.InputFingerprints, &prior) != nil || prior.SourceContentHash != input.SourceContentHash ||
			wikiDigest(prior.DocumentIDs) != wikiDigest(input.DocumentIDs) {
			continue
		}
		candidate := input
		candidate.SourceRevision = prior.SourceRevision
		candidate.SourceSetFingerprint = prior.SourceSetFingerprint
		if row.ApplicationKey != WikiCheckpointApplicationKey(candidate, contextData) {
			continue
		}
		acked := false
		err := privateWikiCheckpointDB(r.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
			var current types.WikiPage
			if err := tx.Session(&gorm.Session{SkipHooks: true}).Table("wiki_pages AS acknowledgement_inputs").
				Where("id=? AND tenant_id=? AND knowledge_base_id=? AND deleted_at IS NULL",
					input.PageID, input.TenantID, input.KnowledgeBaseID).
				Take(&current).Error; err != nil {
				return err
			}
			if current.BodyDependencyETag() != input.PageETag ||
				current.LastEditSource != types.WikiEditSourcePipeline {
				return ErrWikiCheckpointConflict
			}
			var seal WikiMCPProvenance
			if err := tx.Where("page_id=? AND tenant_id=? AND knowledge_base_id=?",
				current.ID, input.TenantID, input.KnowledgeBaseID).Take(&seal).Error; err != nil {
				return err
			}
			if isWikiManualSeal(&seal) {
				return ErrWikiMCPUnverified
			}
			var sources map[string]string
			if json.Unmarshal([]byte(seal.SourceVersions), &sources) != nil {
				return ErrWikiMCPUnverified
			}
			for _, id := range input.DocumentIDs {
				if sources[id] == "" {
					return ErrWikiMCPUnverified
				}
			}
			fresh, err := wikiDependencies(tx, input.KnowledgeBaseID, proof)
			if err != nil {
				return err
			}
			if err = verifyWikiProof(tx, &current, fresh, false, nil); err != nil {
				return err
			}
			// This verifies the complete stored producer closure, including
			// shared-page inputs; direct citations cannot authorize the ack.
			res := tx.Table("wiki_generation_checkpoints").
				Where("checkpoint_key=? AND state='persisted' AND persisted_page_etag=?",
					row.CheckpointKey, input.PageETag).
				UpdateColumn("completed_acknowledgements", gorm.Expr("completed_acknowledgements+1"))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrWikiCheckpointConflict
			}
			acked = true
			return nil
		})
		if errors.Is(err, ErrWikiMCPUnverified) || errors.Is(err, ErrWikiMCPInputsChanged) ||
			errors.Is(err, ErrWikiCheckpointConflict) ||
			errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if acked {
			return true, nil
		}
	}
	return false, nil
}
