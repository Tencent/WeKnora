package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// WikiRecoveryAudit contains hashes and identifiers, never source or model text.
// Its evidence is diagnostic only: it cannot authorize publication or a retry.
type WikiRecoveryAudit struct {
	TenantID      uint64                    `json:"tenant_id"`
	KBID          string                    `json:"knowledge_base_id"`
	ObservedAt    time.Time                 `json:"observed_at"`
	ReadOnly      bool                      `json:"read_only"`
	SourceVersion map[string]string         `json:"source_versions"`
	SourceEpochs  map[string]string         `json:"source_epochs"`
	Skipped       map[string]string         `json:"skipped_sources"`
	SourceSets    map[string][]string       `json:"proof_source_sets"`
	Pages         []WikiRecoveryPageAudit   `json:"pages"`
	Checkpoints   []WikiRecoveryResultAudit `json:"checkpoints"`
	Snapshot      string                    `json:"snapshot"`
}

// WikiRecoveryPageAudit separates generation validity from publication readiness.
type WikiRecoveryPageAudit struct {
	ID              string   `json:"id"`
	Slug            string   `json:"slug"`
	Type            string   `json:"page_type"`
	Status          string   `json:"status"`
	SourceIDs       []string `json:"source_ids"`
	ProofSourceSet  string   `json:"proof_source_set,omitempty"`
	ProofSourceSize int      `json:"proof_source_count"`
	CurrentETag     string   `json:"current_body_etag"`
	GenerationValid bool     `json:"generation_proof_valid"`
	CompletedValid  bool     `json:"completed_source_proof_valid"`
	Reason          string   `json:"reason,omitempty"`
}

// WikiRecoveryResultAudit records recovery postconditions without model output.
type WikiRecoveryResultAudit struct {
	Key                  string   `json:"checkpoint_key"`
	PageSlug             string   `json:"page_slug"`
	State                string   `json:"state"`
	SourceIDs            []string `json:"input_document_ids"`
	SourceInputsMatch    bool     `json:"source_inputs_match"`
	FullSourceFenceMatch bool     `json:"full_source_fence_matches"`
	InputPageMatch       bool     `json:"input_page_matches"`
	CommittedPageMatch   bool     `json:"committed_page_matches"`
	SavedResult          bool     `json:"saved_result"`
	ResultHashValid      bool     `json:"result_hash_valid"`
	LastError            string   `json:"last_error_class,omitempty"`
	GenerationAttempts   int      `json:"generation_attempts"`
}

// AuditWikiRecovery uses the same complete source closure and page seals as
// generation, inside a database-enforced READ ONLY repeatable-read transaction.
// completed_source_proof_valid adds readiness only; it is NOT a caller grant.
func AuditWikiRecovery(ctx context.Context, db *gorm.DB, tenant uint64, kb string) (*WikiRecoveryAudit, error) {
	if tenant == 0 || kb == "" {
		return nil, errors.New("exact tenant and knowledge base required")
	}
	out := &WikiRecoveryAudit{
		TenantID: tenant, KBID: kb, ObservedAt: time.Now().UTC(), ReadOnly: true,
		Pages: []WikiRecoveryPageAudit{}, Checkpoints: []WikiRecoveryResultAudit{},
		SourceSets: map[string][]string{},
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var anchor struct{ TenantID uint64 }
		if err := tx.Table("knowledge_bases kb").Select("kb.tenant_id").
			Joins("JOIN tenants t ON t.id=kb.tenant_id AND t.status='active' AND t.deleted_at IS NULL").
			Where("kb.id=? AND kb.tenant_id=? AND kb.deleted_at IS NULL AND kb.type='document' AND "+
				"kb.is_temporary=false", kb, tenant).Take(&anchor).Error; err != nil {
			return err
		}
		if err := types.CheckPrivateKBRead(tx, "", kb); err != nil {
			return err
		}
		if err := checkWikiMCPEpochCoverage(tx); err != nil {
			return err
		}
		selection, proof, err := selectWikiDocumentInputs(tx, kb, tenant)
		if err != nil {
			return err
		}
		out.SourceVersion, out.SourceEpochs, out.Skipped = proof.Sources, proof.Epochs, selection.Skipped
		var ready []string
		if err := tx.Table("knowledges").Where("tenant_id=? AND knowledge_base_id=? AND "+
			"deleted_at IS NULL AND parse_status='completed' AND enable_status='enabled'", tenant, kb).
			Pluck("id", &ready).Error; err != nil {
			return err
		}
		completed := map[string]bool{}
		for _, id := range ready {
			completed[id] = true
		}
		var pages []*types.WikiPage
		if err := tx.Session(&gorm.Session{SkipHooks: true}).Table("wiki_pages AS recovery_audit_inputs").
			Where("tenant_id=? AND knowledge_base_id=? AND deleted_at IS NULL", tenant, kb).
			Order("id").Limit(wikiMCPMaxPages + 1).Find(&pages).Error; err != nil {
			return err
		}
		if len(pages) > wikiMCPMaxPages {
			return errors.New("recovery audit page bound exceeded")
		}
		var seals []WikiMCPProvenance
		if err := tx.Where("tenant_id=? AND knowledge_base_id=?", tenant, kb).
			Order("page_id").Limit(wikiMCPMaxPages + 1).Find(&seals).Error; err != nil {
			return err
		}
		if len(seals) > wikiMCPMaxPages {
			return errors.New("recovery audit proof bound exceeded")
		}
		byID := map[string]*types.WikiPage{}
		bySlug := map[string]*types.WikiPage{}
		bySeal := map[string]*WikiMCPProvenance{}
		for i := range seals {
			bySeal[seals[i].PageID] = &seals[i]
		}
		for _, page := range pages {
			byID[page.ID], bySlug[page.Slug] = page, page
			row := WikiRecoveryPageAudit{
				ID: page.ID, Slug: page.Slug, Type: page.PageType, Status: page.Status,
				SourceIDs: page.SourceKnowledgeIDs(), CurrentETag: page.BodyDependencyETag(),
			}
			seal := bySeal[page.ID]
			if seal == nil {
				row.Reason = "missing_provenance"
			} else {
				var sources map[string]string
				if json.Unmarshal([]byte(seal.SourceVersions), &sources) == nil {
					ids := make([]string, 0, len(sources))
					for id := range sources {
						ids = append(ids, id)
					}
					sort.Strings(ids)
					row.ProofSourceSet, row.ProofSourceSize = wikiDigest(ids), len(ids)
					out.SourceSets[row.ProofSourceSet] = ids
				}
				var check error
				if isWikiManualSeal(seal) {
					check = verifyWikiProof(tx, page, proof, false, nil)
				} else {
					check = verifyWikiSeal(page, proof, seal, nil, true)
				}
				if check != nil && !errors.Is(check, ErrWikiMCPUnverified) &&
					!errors.Is(check, types.ErrLegacySourceRestricted) {
					return check
				}
				row.GenerationValid = check == nil && page.Status != types.WikiPageStatusArchived
				row.CompletedValid = row.GenerationValid && page.Status == types.WikiPageStatusPublished
				if !row.GenerationValid {
					row.Reason = "verification_required"
				} else if page.Status != types.WikiPageStatusPublished {
					row.Reason = "page_not_published"
				} else if !isWikiManualSeal(seal) {
					for id := range sources {
						if !completed[id] {
							row.CompletedValid, row.Reason = false, "source_not_completed"
						}
					}
				}
			}
			out.Pages = append(out.Pages, row)
		}
		// One committed receipt per page is enough for exact postcondition
		// comparison. Keep EVERY uncommitted result, even for a shared page.
		var checkpoints []wikiCheckpointRow
		query := `SELECT checkpoint_key,application_key,page_slug,input_fingerprints,state,result_json,
 result_sha256,persisted_page_id,persisted_page_etag,generation_attempts,last_error_class,updated_at
 FROM (SELECT *,ROW_NUMBER() OVER(PARTITION BY CASE WHEN state='persisted' THEN persisted_page_id
 ELSE checkpoint_key END ORDER BY updated_at DESC,checkpoint_key) AS recovery_rank
 FROM wiki_generation_checkpoints WHERE tenant_id=? AND knowledge_base_id=? AND
 (state<>'persisted' OR persisted_page_id IN (SELECT id FROM wiki_pages WHERE tenant_id=?
 AND knowledge_base_id=? AND deleted_at IS NULL))) AS audit_receipts
 WHERE recovery_rank=1 ORDER BY checkpoint_key LIMIT ?`
		if err := tx.Raw(query, tenant, kb, tenant, kb, wikiMCPMaxPages+1).Scan(&checkpoints).Error; err != nil {
			return err
		}
		if len(checkpoints) > wikiMCPMaxPages {
			return errors.New("recovery audit checkpoint bound exceeded")
		}
		fullRevision, fullContent, fullOK := wikiPhysicalProofFingerprints(proof, nil)
		for _, c := range checkpoints {
			var input WikiCheckpointInput
			if err := json.Unmarshal(c.InputFingerprints, &input); err != nil {
				return errors.New("invalid recovery input snapshot")
			}
			row := WikiRecoveryResultAudit{
				Key: c.CheckpointKey, PageSlug: c.PageSlug, State: c.State, SourceIDs: input.DocumentIDs,
				LastError: c.LastErrorClass, GenerationAttempts: c.GenerationAttempts,
			}
			revision, content, ok := wikiPhysicalProofFingerprints(proof, input.DocumentIDs)
			row.SourceInputsMatch = ok && revision == input.SourceRevision && content == input.SourceContentHash
			row.FullSourceFenceMatch = fullOK &&
				wikiDigest([]string{fullRevision, fullContent}) == input.SourceSetFingerprint
			if page := byID[input.PageID]; page != nil {
				row.InputPageMatch = page.BodyDependencyETag() == input.PageETag && page.Slug == input.PageSlug
			} else if input.PageID == "" {
				row.InputPageMatch = bySlug[input.PageSlug] == nil
			}
			if page := byID[c.PersistedPageID]; page != nil {
				row.CommittedPageMatch = page.BodyDependencyETag() == c.PersistedPageETag
			}
			var result WikiCheckpointResult
			row.SavedResult = len(c.ResultJSON) != 0 && string(c.ResultJSON) != "null"
			row.ResultHashValid = row.SavedResult && json.Unmarshal(c.ResultJSON, &result) == nil &&
				result.Content != "" && wikiDigest(result) == c.ResultSHA256
			out.Checkpoints = append(out.Checkpoints, row)
		}
		out.Snapshot = wikiDigest(
			[]any{tenant, kb, proof.Sources, proof.Epochs, out.SourceSets, out.Pages, out.Checkpoints},
		)
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	return out, err
}
