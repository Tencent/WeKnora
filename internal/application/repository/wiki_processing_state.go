package repository

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const wikiStateScope = "wiki_processing_state"

// ResolveWikiProcessingBlockIfIdle retires only stale processing metadata.
// It never settles business work or grants source/page read authority.
func ResolveWikiProcessingBlockIfIdle(
	ctx context.Context, repo interfaces.WikiPageRepository, tenant uint64, kb string,
) (bool, error) {
	r, ok := repo.(*wikiPageRepository)
	if !ok {
		return false, nil
	}
	resolved := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var anchor struct{ ID string }
		anchorQuery := tx.Table("knowledge_bases").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").Where("id=? AND tenant_id=? AND deleted_at IS NULL", kb, tenant)
		if err := anchorQuery.Take(&anchor).Error; err != nil {
			return err
		}
		block, err := ReadWikiProcessingBlock(ctx, NewWikiPageRepository(tx), kb)
		if err != nil {
			return err
		}
		if block != nil && block.Reason == "strict_table_review_required" {
			return nil
		}
		var pending int64
		pendingQuery := tx.Table("task_pending_ops").Where("scope=? AND scope_id=? AND task_type IN ?",
			types.TaskScopeKnowledgeBase, kb, []string{"wiki:ingest", "wiki:finalize"})
		if err := pendingQuery.Count(&pending).Error; err != nil {
			return err
		}
		if pending != 0 {
			return nil
		}
		if err := WriteWikiProcessingBlock(ctx, NewWikiPageRepository(tx), tenant, kb, ""); err != nil {
			return err
		}
		resolved = true
		return nil
	})
	return resolved, err
}

// WikiProcessingBlock is metadata only. Original work, payloads, claims and
// attempt identities remain in their original lanes, untouched.
type WikiProcessingBlock struct {
	StrictReview *types.WikiStrictReviewMetadata `json:"review_metadata_v1,omitempty"`

	ReviewID                 string            `json:"review_id,omitempty"`
	Reason                   string            `json:"reason"`
	CheckedAt                time.Time         `json:"checked_at"`
	RetryAfter               time.Time         `json:"retry_after"`
	DependencyFingerprint    string            `json:"dependency_fingerprint,omitempty"`
	LastRecoveryFingerprint  string            `json:"last_recovery_fingerprint,omitempty"`
	SourceProofVersion       string            `json:"source_proof_version,omitempty"`
	LastProbeAt              time.Time         `json:"last_probe_at,omitempty"`
	RecoveryGeneration       uint64            `json:"recovery_generation,omitempty"`
	RecoveryLaneFingerprints map[string]string `json:"recovery_lane_fingerprints,omitempty"`
}

// WikiBlockDependencyRecoveryEnabled reports the opt-in dependency recovery switch.
func WikiBlockDependencyRecoveryEnabled() bool {
	return os.Getenv("KNOWHUB_WIKI_BLOCK_DEPENDENCY_RECOVERY") == "1"
}

// ReadWikiProcessingBlock reads retained processing metadata without source bodies.
func ReadWikiProcessingBlock(
	ctx context.Context, repo interfaces.WikiPageRepository, kb string,
) (*WikiProcessingBlock, error) {
	r, ok := repo.(*wikiPageRepository)
	if !ok {
		return nil, nil
	}
	var row types.TaskPendingOp
	err := r.db.WithContext(ctx).
		Where("scope=? AND scope_id=? AND task_type=?", wikiStateScope, kb, "wiki:state").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var block WikiProcessingBlock
	if err := json.Unmarshal(row.Payload, &block); err != nil {
		return nil, err
	}
	return &block, nil
}

// WriteWikiProcessingBlock serializes on KB metadata. No source read
// authority is issued by this status update. Resolution is retained in the
// same record for audit; it never marks document work as complete.
func WriteWikiProcessingBlock(
	ctx context.Context, repo interfaces.WikiPageRepository, tenant uint64, kb, reason string,
) error {
	r, ok := repo.(*wikiPageRepository)
	if !ok {
		return nil
	}
	fingerprint := ""
	if reason != "" && WikiBlockDependencyRecoveryEnabled() {
		var err error
		fingerprint, err = WikiBlockDependencyFingerprint(ctx, r.db, tenant, kb)
		if err != nil {
			return err
		}
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var anchor struct{ ID string }
		query := tx.Table("knowledge_bases").Select("id").
			Where("id=? AND tenant_id=? AND deleted_at IS NULL", kb, tenant)
		if tx.Name() == "postgres" {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.Take(&anchor).Error; err != nil {
			return err
		}
		block := WikiProcessingBlock{Reason: reason, CheckedAt: time.Now().UTC()}
		if reason == "strict_table_review_required" {
			block.ReviewID = uuid.NewString()
		}
		if fingerprint != "" {
			block.DependencyFingerprint = fingerprint
			block.SourceProofVersion = "metadata-source-check-v1"
		}
		if reason != "" {
			block.RetryAfter = block.CheckedAt.Add(10 * time.Minute)
		}
		payload, err := json.Marshal(block)
		if err != nil {
			return err
		}
		var row types.TaskPendingOp
		err = tx.Where("scope=? AND scope_id=? AND task_type=?", wikiStateScope, kb, "wiki:state").Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if reason == "" {
				return nil
			}
			return tx.Create(&types.TaskPendingOp{
				TenantID: tenant, TaskType: "wiki:state", Scope: wikiStateScope, ScopeID: kb,
				Op: "blocked", DedupKey: kb, Payload: payload, EnqueuedAt: block.CheckedAt,
			}).Error
		}
		if err != nil {
			return err
		}
		var previous WikiProcessingBlock
		if json.Unmarshal(row.Payload, &previous) == nil {
			if previous.Reason == "strict_table_review_required" {
				if reason == previous.Reason {
					// A generic status refresh has no new evidence and must not
					// rotate the review identity or overwrite retained metadata.
					return nil
				}
				grant, _ := ctx.Value(strictTableReviewResolutionKey{}).(strictTableReviewResolution)
				if reason == "" && (grant.KB != kb || grant.ReviewID == "" || grant.ReviewID != previous.ReviewID) {
					return nil
				}
				if reason == "" {
					if err := tx.Create(&types.TaskPendingOp{
						TenantID: tenant, TaskType: "wiki:table_review",
						Scope: wikiReviewAuditScope, ScopeID: kb,
						Op: "snapshot", DedupKey: previous.ReviewID,
						EnqueuedAt: time.Now().UTC(),
						Payload:    append(json.RawMessage(nil), row.Payload...),
					}).Error; err != nil {
						return err
					}
				}
				if reason != "" && reason != "strict_table_review_required" {
					return nil
				}
			}

			block.LastRecoveryFingerprint = previous.LastRecoveryFingerprint
			block.RecoveryGeneration = previous.RecoveryGeneration
			block.LastProbeAt = previous.LastProbeAt
			block.RecoveryLaneFingerprints = previous.RecoveryLaneFingerprints
		}
		payload, err = json.Marshal(block)
		if err != nil {
			return err
		}
		op := "blocked"
		if reason == "" {
			op = "resolved"
		}
		return tx.Model(&types.TaskPendingOp{}).Where("id=?", row.ID).
			Updates(map[string]any{"op": op, "payload": payload}).Error
	})
}
