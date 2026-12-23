package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/database/dialect"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// KnowledgeSpanRepository persists the per-attempt span tree used by the
// processing pipeline. Operations are deliberately narrow:
//
//   - Upsert covers Begin/End/Fail/Skip — every state transition routes
//     through the same write so the row stays internally consistent.
//   - CreateRoot allocates a new attempt for re-parses without touching
//     historical rows. Old attempts stay queryable for post-mortem.
//   - ListByAttempt is the only read path; the handler builds the tree
//     in memory rather than recursing through the DB.
type KnowledgeSpanRepository interface {
	Upsert(ctx context.Context, row *types.KnowledgeProcessingSpan) error
	CreateRoot(ctx context.Context, root *types.KnowledgeProcessingSpan, expected *types.Knowledge) error
	NextAttempt(ctx context.Context, knowledgeID string) (int, error)
	LatestAttempt(ctx context.Context, knowledgeID string) (int, error)
	ListByAttempt(ctx context.Context, knowledgeID string, attempt int) ([]types.KnowledgeProcessingSpan, error)
	GetSpan(ctx context.Context, knowledgeID string, attempt int, spanID string) (*types.KnowledgeProcessingSpan, error)
	// CancelDescendants marks every descendant of a parent span as
	// "cancelled" with the given reason. Used by the tracker to
	// cascade an upstream failure across a stage's downstream subtree
	// without iterating in Go memory.
	CancelDescendants(ctx context.Context, knowledgeID string, attempt int, parentSpanID, reason string) (int64, error)
	// CancelAllOpenSpans flips every non-terminal (pending/running) span
	// for (knowledgeID, attempt) to "cancelled" in one statement,
	// regardless of tree position. Used by the user-cancel path where
	// fan-out stages (e.g. "多模态识别") flip themselves to done as soon
	// as they finish dispatching, while their async children are still
	// running — a tree walk that stops at terminal parents would miss
	// those orphan leaves.
	CancelAllOpenSpans(ctx context.Context, knowledgeID string, attempt int, errorCode, reason string) (int64, error)
	// CancelOpenSpansBeforeAttempt flips every pending/running span belonging to
	// an attempt strictly older than `attempt` to cancelled. Reparse calls it so a
	// superseded attempt cannot leave a "running" root behind.
	CancelOpenSpansBeforeAttempt(
		ctx context.Context, knowledgeID string, attempt int, errorCode, reason string,
	) (int64, error)
	// CancelOpenSpansByName flips pending/running rows with the given span
	// name for (knowledgeID, attempt). Used before re-opening a subspan
	// after asynq retry or server restart so the trace tree does not
	// accumulate duplicate postprocess.summary / question rows.
	CancelOpenSpansByName(ctx context.Context, knowledgeID string, attempt int, name, errorCode, reason string) (int64, error)
	// LastActivity returns each knowledge's most recent span write, across
	// attempts. Knowledge without spans is absent from the map.
	LastActivity(ctx context.Context, knowledgeIDs []string) (map[string]time.Time, error)
}

type knowledgeSpanRepository struct {
	db *gorm.DB
}

// NewKnowledgeSpanRepository wires the GORM-backed implementation.
func NewKnowledgeSpanRepository(db *gorm.DB) KnowledgeSpanRepository {
	return &knowledgeSpanRepository{db: db}
}

func (r *knowledgeSpanRepository) Upsert(ctx context.Context, row *types.KnowledgeProcessingSpan) error {
	if row == nil || row.KnowledgeID == "" || row.SpanID == "" {
		return errors.New("knowledgeSpanRepository.Upsert: knowledge_id and span_id required")
	}
	if row.Attempt == 0 {
		row.Attempt = 1
	}
	// Error fields may originate from third-party parser/model responses.
	// Normalize them at the persistence boundary so SQLite/PostgreSQL and the
	// tracing API never receive malformed UTF-8.
	row.ErrorCode = common.CleanInvalidUTF8(row.ErrorCode)
	row.ErrorMessage = common.CleanInvalidUTF8(row.ErrorMessage)
	row.ErrorDetail = common.CleanInvalidUTF8(row.ErrorDetail)
	if row.StartedAt != nil {
		t := row.StartedAt.UTC()
		row.StartedAt = &t
	}
	if row.FinishedAt != nil {
		t := row.FinishedAt.UTC()
		row.FinishedAt = &t
	}
	// We let GORM populate created_at/updated_at via the autoCreate /
	// autoUpdate tags. ON CONFLICT updates only the fields that may
	// transition between calls — name/kind/parent are immutable once
	// set so we don't list them in DoUpdates (saves a few bytes per
	// write, and any mismatch indicates a programming error).
	//
	// CRITICAL: input / output / metadata are CONTENT fields that
	// individual call sites only fill when they have something to set.
	// EndSpan e.g. only sets `output`; if we always listed `input` in
	// DoUpdates, the End call would clobber the input set by Begin with
	// NULL. Same for metadata. Build the DoUpdates list dynamically and
	// skip these three columns when the incoming row has nothing to
	// write — so "no value" preserves the existing column instead of
	// nuking it.
	cols := []string{
		"status",
		"error_code",
		"error_message",
		"error_detail",
		"started_at",
		"finished_at",
		"duration_ms",
		"updated_at",
	}
	if row.Input != nil {
		cols = append(cols, "input")
	}
	if row.Output != nil {
		cols = append(cols, "output")
	}
	if row.Metadata != nil {
		cols = append(cols, "metadata")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "knowledge_id"},
			{Name: "attempt"},
			{Name: "span_id"},
		},
		DoUpdates: clause.AssignmentColumns(cols),
	}).Create(row).Error
}

// lockParseAttempt serializes allocation and publication. Use the same key
// as migration 140's span insertion fence. On SQLite take the writer lock
// before reading MAX, even when the first attempt has no row yet.
func lockParseAttempt(tx *gorm.DB, id string) error {
	if dialect.IsSQLite(tx) {
		return tx.Exec("UPDATE knowledge_processing_spans SET attempt = attempt WHERE 1 = 0").Error
	}
	return tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended(
        ? || 'knowledge_processing_spans'::regclass::oid::text || ':' || ?, 0))`,
		wikiSourceAttemptFenceNamespace, id).Error
}

// A manual edit commits its content before enqueue. A worker holding the
// previous revision must stop even if the new root has not been opened yet.
func sameParseSource(expected, current *types.Knowledge) (bool, error) {
	if current.FilePath != expected.FilePath || current.Source != expected.Source ||
		current.IsManual() != expected.IsManual() {
		return false, nil
	}
	if !expected.IsManual() {
		return true, nil
	}
	a, err := expected.ManualMetadata()
	if err != nil {
		return false, err
	}
	b, err := current.ManualMetadata()
	if err != nil {
		return false, err
	}
	// An old, empty manual document still needs to record a parsing
	// failure. It must not match a newly persisted revision.
	if a == nil || b == nil {
		return a == nil && b == nil, nil
	}
	return *a == *b, nil
}

// CreateRoot allocates the attempt and inserts its root in the same transaction.
func (r *knowledgeSpanRepository) CreateRoot(
	ctx context.Context,
	root *types.KnowledgeProcessingSpan,
	expected *types.Knowledge,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockParseAttempt(tx, root.KnowledgeID); err != nil {
			return err
		}
		// A producer may have been paused between saving a revision and
		// scheduling it. Never let that stale producer supersede a newer edit.
		if expected != nil {
			if root.Metadata == nil {
				root.Metadata = types.JSONMap{}
			}
			root.Metadata["versioned_handoff"] = true
			var current types.Knowledge
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
				"id = ? AND tenant_id = ? AND knowledge_base_id = ?",
				root.KnowledgeID, expected.TenantID, expected.KnowledgeBaseID).
				Take(&current).Error; err != nil {
				return err
			}
			matches, err := sameParseSource(expected, &current)
			if err != nil {
				return err
			}
			if expected.IsManual() && (!matches || len(expected.Metadata) == 0) {
				return errors.New("manual revision changed before enqueue")
			}
			if !matches || current.ParseStatus == types.ParseStatusDeleting ||
				(current.ParseStatus == types.ParseStatusCancelled && expected.ParseStatus != current.ParseStatus) {
				return errors.New("knowledge source changed before enqueue")
			}
		}
		spans := knowledgeSpanRepository{db: tx}
		n, err := spans.NextAttempt(ctx, root.KnowledgeID)
		if err != nil {
			return err
		}
		root.Attempt = n
		return spans.Upsert(ctx, root)
	})
}

func (r *knowledgeSpanRepository) NextAttempt(ctx context.Context, knowledgeID string) (int, error) {
	var max int
	err := r.db.WithContext(ctx).Model(&types.KnowledgeProcessingSpan{}).
		Where("knowledge_id = ?", knowledgeID).
		Select("COALESCE(MAX(attempt), 0)").
		Row().Scan(&max)
	if err != nil {
		return 0, err
	}
	return max + 1, nil
}

func (r *knowledgeSpanRepository) LatestAttempt(ctx context.Context, knowledgeID string) (int, error) {
	var max int
	err := r.db.WithContext(ctx).Model(&types.KnowledgeProcessingSpan{}).
		Where("knowledge_id = ?", knowledgeID).
		Select("COALESCE(MAX(attempt), 0)").
		Row().Scan(&max)
	return max, err
}

func (r *knowledgeSpanRepository) ListByAttempt(ctx context.Context, knowledgeID string, attempt int) ([]types.KnowledgeProcessingSpan, error) {
	if knowledgeID == "" {
		return nil, nil
	}
	var rows []types.KnowledgeProcessingSpan
	q := r.db.WithContext(ctx).Where("knowledge_id = ?", knowledgeID)
	if attempt > 0 {
		q = q.Where("attempt = ?", attempt)
	}
	// id ASC keeps the natural insertion order — useful for stable
	// rendering of fan-out subspans (e.g. multimodal.image[0..N] in
	// the order they were enqueued).
	err := q.Order("id ASC").Find(&rows).Error
	return rows, err
}

func (r *knowledgeSpanRepository) GetSpan(ctx context.Context, knowledgeID string, attempt int, spanID string) (*types.KnowledgeProcessingSpan, error) {
	var row types.KnowledgeProcessingSpan
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND attempt = ? AND span_id = ?", knowledgeID, attempt, spanID).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// CancelDescendants performs an iterative SQL walk: each level we update
// every row whose parent_span_id is in the previous level's span_id set,
// flipping pending/running rows to cancelled. We bail when a level adds
// zero rows (fixed point reached) or after a generous depth bound.
//
// Postgres-specific WITH RECURSIVE would be denser but harder to test on
// the SQLite Lite backend. The iterative path stays portable.
func (r *knowledgeSpanRepository) CancelDescendants(ctx context.Context, knowledgeID string, attempt int, parentSpanID, reason string) (int64, error) {
	reason = common.CleanInvalidUTF8(reason)
	frontier := []string{parentSpanID}
	var totalAffected int64
	for depth := 0; depth < 16 && len(frontier) > 0; depth++ {
		var nextFrontier []string
		// Find children of every span currently on the frontier
		// that are still in a non-terminal state — terminal rows
		// (done/failed/skipped/cancelled) are left as-is so the UI
		// can still see their original outcome.
		var children []types.KnowledgeProcessingSpan
		err := r.db.WithContext(ctx).
			Where("knowledge_id = ? AND attempt = ? AND parent_span_id IN ? AND status IN ?",
				knowledgeID, attempt, frontier,
				[]string{types.SpanStatusPending, types.SpanStatusRunning}).
			Find(&children).Error
		if err != nil {
			return totalAffected, err
		}
		if len(children) == 0 {
			break
		}
		ids := make([]string, 0, len(children))
		for _, c := range children {
			ids = append(ids, c.SpanID)
			nextFrontier = append(nextFrontier, c.SpanID)
		}
		res := r.db.WithContext(ctx).Model(&types.KnowledgeProcessingSpan{}).
			Where("knowledge_id = ? AND attempt = ? AND span_id IN ?", knowledgeID, attempt, ids).
			Updates(map[string]any{
				"status":        types.SpanStatusCancelled,
				"error_code":    "UPSTREAM_FAILED",
				"error_message": reason,
			})
		if res.Error != nil {
			return totalAffected, res.Error
		}
		totalAffected += res.RowsAffected
		frontier = nextFrontier
	}
	return totalAffected, nil
}

// CancelAllOpenSpans is the "abort the attempt" counterpart to
// CancelDescendants. It avoids the BFS entirely so spans whose parent
// is already terminal (typical for stage fan-outs that EndSpan as soon
// as they finish dispatching async work) still get flipped to cancelled.
// We deliberately do NOT touch finished_at / duration_ms here — the
// span row remains observable in the trace tree with its original
// start time and gets a cancelled status + reason, which is enough
// for the UI to drop the running-bar styling.
func (r *knowledgeSpanRepository) CancelAllOpenSpans(
	ctx context.Context, knowledgeID string, attempt int, errorCode, reason string,
) (int64, error) {
	errorCode = common.CleanInvalidUTF8(errorCode)
	reason = common.CleanInvalidUTF8(reason)
	now := time.Now().UTC()
	updates := map[string]any{
		"status":        types.SpanStatusCancelled,
		"error_code":    errorCode,
		"error_message": reason,
		"finished_at":   now,
		"updated_at":    now,
	}
	res := r.db.WithContext(ctx).Model(&types.KnowledgeProcessingSpan{}).
		Where("knowledge_id = ? AND attempt = ? AND status IN ?",
			knowledgeID, attempt,
			[]string{types.SpanStatusPending, types.SpanStatusRunning}).
		Updates(updates)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// CancelOpenSpansBeforeAttempt is CancelAllOpenSpans widened to every attempt
// older than `attempt`. A reparse allocates attempt N+1 while attempt N may
// still hold open spans (its worker died, or the row was failed without
// finalizing); those would otherwise live forever.
func (r *knowledgeSpanRepository) CancelOpenSpansBeforeAttempt(
	ctx context.Context, knowledgeID string, attempt int, errorCode, reason string,
) (int64, error) {
	errorCode = common.CleanInvalidUTF8(errorCode)
	reason = common.CleanInvalidUTF8(reason)
	now := time.Now().UTC()
	res := r.db.WithContext(ctx).Model(&types.KnowledgeProcessingSpan{}).
		Where("knowledge_id = ? AND attempt < ? AND status IN ?",
			knowledgeID, attempt,
			[]string{types.SpanStatusPending, types.SpanStatusRunning}).
		Updates(map[string]any{
			"status":        types.SpanStatusCancelled,
			"error_code":    errorCode,
			"error_message": reason,
			"finished_at":   now,
			"updated_at":    now,
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *knowledgeSpanRepository) CancelOpenSpansByName(
	ctx context.Context, knowledgeID string, attempt int, name, errorCode, reason string,
) (int64, error) {
	if knowledgeID == "" || attempt <= 0 || name == "" {
		return 0, nil
	}
	errorCode = common.CleanInvalidUTF8(errorCode)
	reason = common.CleanInvalidUTF8(reason)
	now := time.Now().UTC()
	res := r.db.WithContext(ctx).Model(&types.KnowledgeProcessingSpan{}).
		Where("knowledge_id = ? AND attempt = ? AND name = ? AND status IN ?",
			knowledgeID, attempt, name,
			[]string{types.SpanStatusPending, types.SpanStatusRunning}).
		Updates(map[string]any{
			"status":        types.SpanStatusCancelled,
			"error_code":    errorCode,
			"error_message": reason,
			"finished_at":   now,
			"updated_at":    now,
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *knowledgeSpanRepository) LastActivity(
	ctx context.Context, knowledgeIDs []string,
) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(knowledgeIDs))
	if len(knowledgeIDs) == 0 {
		return out, nil
	}
	// MAX() comes back as a string on SQLite, so scan text and parse.
	var rows []struct {
		KnowledgeID string `gorm:"column:knowledge_id"`
		LastSeen    string `gorm:"column:last_seen"`
	}
	if err := r.db.WithContext(ctx).
		Model(&types.KnowledgeProcessingSpan{}).
		Select("knowledge_id, MAX(updated_at) AS last_seen").
		Where("knowledge_id IN ?", knowledgeIDs).
		Group("knowledge_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if t, ok := ParseAggregateTime(row.LastSeen); ok {
			out[row.KnowledgeID] = t
		}
	}
	return out, nil
}

// ParseAggregateTime parses a timestamp read back through an SQL aggregate,
// in the formats Postgres and SQLite emit.
func ParseAggregateTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
