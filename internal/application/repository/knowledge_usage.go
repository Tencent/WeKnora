package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// knowledgeUsageRepository persists per-day document usage counters.
type knowledgeUsageRepository struct {
	db *gorm.DB
}

// NewKnowledgeUsageRepository builds the repository.
func NewKnowledgeUsageRepository(db *gorm.DB) interfaces.KnowledgeUsageRepository {
	return &knowledgeUsageRepository{db: db}
}

// BumpKnowledgeUsage adds the supplied deltas to one document-day row,
// creating the row if this is the first event of the day.
//
// One statement, not a select-then-update: the conflict target is the unique
// scope index, and the counters are incremented relative to their current value
// inside the database. Two concurrent retrievals therefore both land, and
// neither loses the other's increment. A read-modify-write in Go would lose
// updates under exactly the concurrency this table is meant to measure.
func (r *knowledgeUsageRepository) BumpKnowledgeUsage(
	ctx context.Context, row *types.KnowledgeUsageDaily,
) error {
	// There is no single spelling for a scalar two-argument comparison across
	// the two supported engines, and both directions were verified at runtime:
	// PostgreSQL has GREATEST() but no two-argument max()
	// ("function max(timestamp with time zone, timestamp with time zone) does
	// not exist"), while SQLite has max() but is built here without GREATEST
	// ("no such function: GREATEST"). The expression is therefore chosen by
	// dialect.
	//
	// NULL semantics differ and are not relied on: PostgreSQL's GREATEST/LEAST
	// ignore NULLs, SQLite's max()/min() return NULL when any argument is NULL.
	// Every caller supplies both timestamps, so the branches never meet a NULL
	// boundary; if one ever did, the row keeps its existing value instead of
	// being cleared, which is the safe direction for a timestamp.
	greatest, least := "GREATEST", "LEAST"
	if r.db.Name() == "sqlite" {
		greatest, least = "max", "min"
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "tenant_id"},
				{Name: "knowledge_base_id"},
				{Name: "knowledge_id"},
				{Name: "stat_date"},
			},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"retrieve_requests": gorm.Expr("knowledge_usage_daily.retrieve_requests + ?", row.RetrieveRequests),
				"retrieve_chunk_hits": gorm.Expr(
					"knowledge_usage_daily.retrieve_chunk_hits + ?", row.RetrieveChunkHits,
				),
				"cited_answers": gorm.Expr("knowledge_usage_daily.cited_answers + ?", row.CitedAnswers),
				"cited_chunks":  gorm.Expr("knowledge_usage_daily.cited_chunks + ?", row.CitedChunks),
				"score_sum":     gorm.Expr("knowledge_usage_daily.score_sum + ?", row.ScoreSum),
				"score_count":   gorm.Expr("knowledge_usage_daily.score_count + ?", row.ScoreCount),
				// last_used_at only moves forward; first_used_at only fills in.
				"last_used_at": gorm.Expr(
					greatest+"(knowledge_usage_daily.last_used_at, ?)", row.LastUsedAt,
				),
				// first_used_at keeps the earliest hit, not merely the first one
				// written: a backfill that replays older messages after a live
				// event must still be able to claim the earlier timestamp.
				"first_used_at": gorm.Expr(
					least+"(knowledge_usage_daily.first_used_at, ?)", row.FirstUsedAt,
				),
				// A renamed document should read as its current title.
				"knowledge_title": gorm.Expr(
					"CASE WHEN ? <> '' THEN ? ELSE knowledge_usage_daily.knowledge_title END",
					row.KnowledgeTitle, row.KnowledgeTitle,
				),
				"updated_at": gorm.Expr("CURRENT_TIMESTAMP"),
			}),
		}).
		Create(row).Error
}

// ListKnowledgeUsage returns every document-day row for one KB in a window.
func (r *knowledgeUsageRepository) ListKnowledgeUsage(
	ctx context.Context, tenantID uint64, kbID, fromDate, toDate string,
) ([]*types.KnowledgeUsageDaily, error) {
	var rows []*types.KnowledgeUsageDaily
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND stat_date >= ? AND stat_date <= ?",
			tenantID, kbID, fromDate, toDate).
		Order("stat_date ASC").
		Find(&rows).Error
	return rows, err
}

// ListZeroUsageKnowledge returns live documents in the KB that have no usage row
// in the window, plus the total count of such documents.
//
// A LEFT JOIN against knowledges rather than a NOT IN subquery: the subquery
// would have to materialise every used knowledge id per call, and the join lets
// the planner stop after `limit` rows.
//
// "Live" mirrors CountKnowledgeByKnowledgeBaseID: a document is live when it is
// not soft-deleted AND is not mid-deletion. A knowledge row in parse_status
// 'deleting' is still present in the table, but it is on its way out and
// reporting it as an unused live document would tell an operator to archive
// something that is already being archived.
func (r *knowledgeUsageRepository) ListZeroUsageKnowledge(
	ctx context.Context, tenantID uint64, kbID, fromDate, toDate string, limit int,
) ([]*types.KnowledgeUsageStat, int, error) {
	base := r.db.WithContext(ctx).
		Table("knowledges AS k").
		Joins(`LEFT JOIN knowledge_usage_daily AS u
			ON u.knowledge_id = k.id
			AND u.tenant_id = k.tenant_id
			AND u.stat_date >= ? AND u.stat_date <= ?`, fromDate, toDate).
		Where("k.knowledge_base_id = ? AND k.tenant_id = ?", kbID, tenantID).
		Where("k.deleted_at IS NULL AND k.parse_status <> ?", types.ParseStatusDeleting).
		Where("u.id IS NULL")

	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []*types.KnowledgeUsageStat
	err := base.Session(&gorm.Session{}).
		Select(`k.id AS knowledge_id,
			COALESCE(NULLIF(k.title, ''), k.file_name) AS knowledge_title,
			k.knowledge_base_id AS knowledge_base_id`).
		Order("k.created_at DESC").
		Limit(limit).
		Scan(&rows).Error
	return rows, int(total), err
}

// CountLiveKnowledge counts the documents still present in the KB.
//
// Same liveness rule as ListZeroUsageKnowledge: excluding 'deleting' here keeps
// the numerator and the denominator describing the same set, so a document that
// is mid-deletion cannot appear in zero_usage while being absent from the total.
// deleted_at needs no explicit predicate here — Model() carries the soft-delete
// scope, unlike the raw Table("knowledges AS k") the sibling method uses.
func (r *knowledgeUsageRepository) CountLiveKnowledge(
	ctx context.Context, tenantID uint64, kbID string,
) (int, error) {
	var n int64
	err := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("knowledge_base_id = ? AND tenant_id = ?", kbID, tenantID).
		Where("parse_status <> ?", types.ParseStatusDeleting).
		Count(&n).Error
	return int(n), err
}

// EarliestUsageDate returns the oldest stat_date for the KB, or "" when the
// table has no row for it.
//
// Exists so a report can say "tracking began on X" instead of silently
// presenting an empty window as proof that nothing was ever used. An upgrade
// starts this table empty, so without this a caller querying the default 30-day
// window on day one sees every document under zero_usage.
func (r *knowledgeUsageRepository) EarliestUsageDate(
	ctx context.Context, tenantID uint64, kbID string,
) (string, error) {
	var rows []string
	err := r.db.WithContext(ctx).
		Model(&types.KnowledgeUsageDaily{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Order("stat_date ASC").
		Limit(1).
		Pluck("stat_date", &rows).Error
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0], nil
}
