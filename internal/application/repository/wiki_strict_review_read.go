package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

func strictReviewCursor(group, review string, id int64) string {
	raw := group + ":" + review + ":" + strconv.FormatInt(id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func parseStrictReviewCursor(cursor, group, review string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	if len(cursor) > 256 {
		return 0, ErrWikiPageConflict
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	parts := strings.Split(string(raw), ":")
	if err != nil || len(parts) != 3 || parts[0] != group || parts[1] != review {
		return 0, ErrWikiPageConflict
	}
	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrWikiPageConflict
	}
	return id, nil
}

func strictReviewSourceAccess(tx *gorm.DB, input *WikiCheckpointInput) error {
	for _, id := range input.DocumentIDs {
		if err := types.CheckPrivateKBRead(tx, id, input.KnowledgeBaseID); err != nil {
			return err
		}
		if err := types.CheckLegacySourceRead(tx, id, input.KnowledgeBaseID); err != nil {
			return err
		}
	}
	return nil
}

// ReadStrictWikiTableReview never opens generation/reuse sessions or changes claims/ledger.
// Published-page authority does not certify private checkpoint history.
func ReadStrictWikiTableReview(
	ctx context.Context, repo interfaces.WikiPageRepository, kb string,
	expected time.Time, reviewID, cursor string,
) (*types.WikiStrictReviewView, error) {
	r, ok := repo.(*wikiPageRepository)
	tenant, hasTenant := types.TenantIDFromContext(ctx)
	if !ok || !hasTenant || tenant == 0 {
		return nil, ErrWikiCheckpointUnavailable
	}
	view := &types.WikiStrictReviewView{Status: "unavailable", Entries: []types.WikiStrictReviewEntry{}}
	err := privateWikiCheckpointDB(r.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) (readErr error) {
		var anchor struct{ ID string }
		err := tx.Table("knowledge_bases").Select("id").
			Where("id=? AND tenant_id=? AND deleted_at IS NULL", kb, tenant).Take(&anchor).Error
		if err != nil {
			return err
		}
		block, err := ReadWikiProcessingBlock(ctx, NewWikiPageRepository(tx), kb)
		if err != nil {
			return err
		}
		if block == nil || block.Reason != "strict_table_review_required" ||
			block.ReviewID != reviewID || expected.IsZero() || !block.CheckedAt.Equal(expected) {
			return ErrWikiPageConflict
		}
		view.ReviewID, view.CheckedAt = block.ReviewID, block.CheckedAt
		meta := block.StrictReview
		// READ COMMITTED queries can observe a resumed or replaced review midway
		// through this read. Fence every successful exit, including unavailable
		// and source-unverified responses, without taking a generation/write lock.
		defer func() {
			if readErr != nil {
				return
			}
			current, err := ReadWikiProcessingBlock(ctx, NewWikiPageRepository(tx), kb)
			if err != nil {
				readErr = err
				return
			}
			if !sameStrictReviewIdentity(block, current) {
				readErr = ErrWikiPageConflict
			}
		}()
		if meta == nil || meta.Version != 1 || meta.GroupID == "" {
			view.Unassociated = true
			return nil
		}
		view.Total, view.Unassociated = meta.ReferenceCount, meta.UnassociatedRefusals
		after, err := parseStrictReviewCursor(cursor, meta.GroupID, reviewID)
		if err != nil {
			return err
		}
		if types.CheckPrivateKBRead(tx, "", kb) != nil || types.CheckLegacySourceRead(tx, "", kb) != nil {
			view.Status = "source_unverified"
			return nil
		}
		_, proof, err := selectWikiDocumentInputs(tx, kb, tenant)
		if err != nil || proof == nil || proof.Tenant != tenant {
			view.Status = "source_unverified"
			return nil
		}
		fullRevision, fullInput, proofOK := wikiPhysicalProofFingerprints(proof, nil)
		if !proofOK {
			view.Status = "source_unverified"
			return nil
		}
		var rows []types.TaskPendingOp
		if err := tx.Where(
			"tenant_id=? AND task_type=? AND scope=? AND scope_id=? AND "+
				"op='evidence' AND id>? AND dedup_key LIKE ?",
			tenant, "wiki:table_review", wikiReviewAuditScope, kb, after, meta.GroupID+":%",
		).Order("id").Limit(wikiReviewInlineLimit + 1).Find(&rows).Error; err != nil {
			return err
		}
		view.Status, view.GroupID = "metadata_only", meta.GroupID
		if len(rows) > wikiReviewInlineLimit {
			view.NextCursor = strictReviewCursor(meta.GroupID, reviewID, rows[wikiReviewInlineLimit-1].ID)
			rows = rows[:wikiReviewInlineLimit]
		}
		verifiedInputs := []*WikiCheckpointInput{}
		for _, row := range rows {
			entry := types.WikiStrictReviewEntry{Status: "unavailable"}
			var ref types.WikiStrictReviewReference
			if json.Unmarshal(row.Payload, &ref) != nil || ref.TenantID != tenant ||
				ref.KnowledgeBaseID != kb ||
				row.DedupKey != meta.GroupID+":"+strictReviewReferenceKey(ref) {
				view.Entries = append(view.Entries, entry)
				continue
			}
			input, retained := strictReviewCheckpointInput(tx, ref)
			if !retained || strictReviewSourceAccess(tx, input) != nil {
				view.Entries = append(view.Entries, entry)
				continue
			}
			revision, content, valid := wikiPhysicalProofFingerprints(proof, input.DocumentIDs)
			if !valid || revision != input.SourceRevision || content != input.SourceContentHash ||
				wikiDigest([]string{fullRevision, fullInput}) != input.SourceSetFingerprint {
				entry.Status = "source_changed_or_unverified"
				view.Entries = append(view.Entries, entry)
				continue
			}
			verifiedInputs = append(verifiedInputs, input)
			entry.Status, entry.Reference = "retained_protected_page_unverified", &ref
			var page types.WikiPage
			if err := tx.Where("id=? AND tenant_id=? AND knowledge_base_id=?",
				ref.ProtectedPageID, tenant, kb).Take(&page).Error; err == nil {
				unchanged := page.Version == ref.ProtectedVersion &&
					page.BodyDependencyETag() == ref.ProtectedBodyETag
				if unchanged {
					entry.Status = "retained_protected_page_unchanged"
				} else {
					entry.Status = "retained_protected_page_changed"
				}
			}
			view.Entries = append(view.Entries, entry)
		}
		// Recheck before release, without creating any generation/read grant.
		_, fresh, err := selectWikiDocumentInputs(tx, kb, tenant)
		if err != nil || fresh == nil {
			return ErrWikiMCPInputsChanged
		}
		latestRevision, latestInput, valid := wikiPhysicalProofFingerprints(fresh, nil)
		if !valid || fullRevision != latestRevision || fullInput != latestInput {
			return ErrWikiMCPInputsChanged
		}
		for _, input := range verifiedInputs {
			if strictReviewSourceAccess(tx, input) != nil {
				return ErrWikiMCPInputsChanged
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return view, nil
}

func sameStrictReviewIdentity(observed, current *WikiProcessingBlock) bool {
	if observed == nil || current == nil || observed.Reason != current.Reason ||
		observed.ReviewID != current.ReviewID || !observed.CheckedAt.Equal(current.CheckedAt) {
		return false
	}
	if observed.StrictReview == nil || current.StrictReview == nil {
		return observed.StrictReview == nil && current.StrictReview == nil
	}
	return observed.StrictReview.Version == current.StrictReview.Version &&
		observed.StrictReview.GroupID == current.StrictReview.GroupID
}
