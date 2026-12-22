package repository

import (
	"context"
	"database/sql/driver"
	"fmt"
	"time"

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
			AND u.knowledge_base_id = k.knowledge_base_id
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

// ListKnowledgeUsageOverview aggregates live knowledge bases for the platform
// admin report. Three small queries (KB/tenant catalog, live document counts,
// usage sums) are merged in Go so both PostgreSQL and SQLite keep identical
// semantics without dialect-specific FILTER or FULL JOIN syntax.
func (r *knowledgeUsageRepository) ListKnowledgeUsageOverview(
	ctx context.Context, fromDate, toDate string,
) ([]*types.KnowledgeUsageKBOverview, []*types.KnowledgeUsageWorkspaceOption, error) {
	type kbRow struct {
		TenantID          uint64
		TenantName        string
		KnowledgeBaseID   string
		KnowledgeBaseName string
	}
	var kbRows []kbRow
	if err := r.db.WithContext(ctx).
		Table("knowledge_bases AS kb").
		Select("kb.tenant_id AS tenant_id, kb.id AS knowledge_base_id, kb.name AS knowledge_base_name, COALESCE(t.name, '') AS tenant_name").
		Joins("LEFT JOIN tenants AS t ON t.id = kb.tenant_id").
		Where("kb.deleted_at IS NULL AND kb.is_temporary = ?", false).
		Order("kb.tenant_id ASC, kb.name ASC, kb.id ASC").
		Scan(&kbRows).Error; err != nil {
		return nil, nil, err
	}

	type docRow struct {
		TenantID        uint64
		KnowledgeBaseID string
		DocumentTotal   int64
		ZeroUsageTotal  int64
	}
	var docRows []docRow
	if err := r.db.WithContext(ctx).
		Table("knowledges AS k").
		Select("k.tenant_id AS tenant_id, k.knowledge_base_id AS knowledge_base_id, COUNT(*) AS document_total, " +
			"SUM(CASE WHEN u.knowledge_id IS NULL THEN 1 ELSE 0 END) AS zero_usage_total").
		Joins(`LEFT JOIN (
			SELECT DISTINCT tenant_id, knowledge_base_id, knowledge_id
			FROM knowledge_usage_daily
			WHERE stat_date >= ? AND stat_date <= ?
		) AS u ON u.tenant_id = k.tenant_id
			AND u.knowledge_base_id = k.knowledge_base_id
			AND u.knowledge_id = k.id`, fromDate, toDate).
		Where("k.deleted_at IS NULL AND k.parse_status <> ?", types.ParseStatusDeleting).
		Group("k.tenant_id, k.knowledge_base_id").
		Scan(&docRows).Error; err != nil {
		return nil, nil, err
	}

	type usageRow struct {
		TenantID          uint64
		KnowledgeBaseID   string
		RetrieveRequests  int64
		RetrieveChunkHits int64
		CitedAnswers      int64
		CitedChunks       int64
		LastUsedAt        scannedUsageTime
	}
	var usageRows []usageRow
	if err := r.db.WithContext(ctx).
		Table("knowledge_usage_daily").
		Select("tenant_id, knowledge_base_id, " +
			"COALESCE(SUM(retrieve_requests), 0) AS retrieve_requests, " +
			"COALESCE(SUM(retrieve_chunk_hits), 0) AS retrieve_chunk_hits, " +
			"COALESCE(SUM(cited_answers), 0) AS cited_answers, " +
			"COALESCE(SUM(cited_chunks), 0) AS cited_chunks, " +
			"MAX(last_used_at) AS last_used_at").
		Where("stat_date >= ? AND stat_date <= ?", fromDate, toDate).
		Group("tenant_id, knowledge_base_id").
		Scan(&usageRows).Error; err != nil {
		return nil, nil, err
	}

	type kbKey struct {
		TenantID uint64
		KBID     string
	}
	docs := make(map[kbKey]docRow, len(docRows))
	for _, row := range docRows {
		docs[kbKey{row.TenantID, row.KnowledgeBaseID}] = row
	}
	usage := make(map[kbKey]usageRow, len(usageRows))
	for _, row := range usageRows {
		usage[kbKey{row.TenantID, row.KnowledgeBaseID}] = row
	}

	out := make([]*types.KnowledgeUsageKBOverview, 0, len(kbRows))
	workspaces := make([]*types.KnowledgeUsageWorkspaceOption, 0)
	seenWorkspace := make(map[uint64]struct{})
	for _, kb := range kbRows {
		key := kbKey{kb.TenantID, kb.KnowledgeBaseID}
		item := &types.KnowledgeUsageKBOverview{
			TenantID:          kb.TenantID,
			TenantName:        kb.TenantName,
			KnowledgeBaseID:   kb.KnowledgeBaseID,
			KnowledgeBaseName: kb.KnowledgeBaseName,
		}
		if d, ok := docs[key]; ok {
			item.DocumentTotal = int(d.DocumentTotal)
			item.ZeroUsageTotal = int(d.ZeroUsageTotal)
		}
		if u, ok := usage[key]; ok {
			item.RetrieveRequests = int(u.RetrieveRequests)
			item.RetrieveChunkHits = int(u.RetrieveChunkHits)
			item.CitedAnswers = int(u.CitedAnswers)
			item.CitedChunks = int(u.CitedChunks)
			if u.LastUsedAt.Valid {
				at := u.LastUsedAt.Time
				item.LastUsedAt = &at
			}
		}
		if item.ZeroUsageTotal > item.DocumentTotal {
			item.ZeroUsageTotal = item.DocumentTotal
		}
		out = append(out, item)
		if _, ok := seenWorkspace[kb.TenantID]; !ok {
			seenWorkspace[kb.TenantID] = struct{}{}
			workspaces = append(workspaces, &types.KnowledgeUsageWorkspaceOption{
				TenantID: kb.TenantID, TenantName: kb.TenantName,
			})
		}
	}
	return out, workspaces, nil
}

// scannedUsageTime accepts both PostgreSQL timestamptz (time.Time) and the
// SQLite driver's string representation returned by an aggregate like
// MAX(last_used_at), which has no declared column type to infer from.
type scannedUsageTime struct {
	Time  time.Time
	Valid bool
}

func (t scannedUsageTime) Value() (driver.Value, error) {
	if !t.Valid {
		return nil, nil
	}
	return t.Time, nil
}

func (t *scannedUsageTime) Scan(value interface{}) error {
	if value == nil {
		t.Valid = false
		return nil
	}
	switch v := value.(type) {
	case time.Time:
		t.Time, t.Valid = v, true
		return nil
	case string:
		return t.parse(v)
	case []byte:
		return t.parse(string(v))
	default:
		return fmt.Errorf("knowledge usage: unsupported timestamp type %T", value)
	}
}

func (t *scannedUsageTime) parse(raw string) error {
	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			t.Time, t.Valid = parsed, true
			return nil
		}
	}
	return fmt.Errorf("knowledge usage: unsupported timestamp %q", raw)
}
