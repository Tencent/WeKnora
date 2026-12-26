package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newUsageTestDB builds an in-memory SQLite database with the two tables the
// repository touches. The DDL mirrors migrations/sqlite/000056 rather than
// calling AutoMigrate, so a mismatch between the migration and the struct
// shows up here instead of in production.
func newUsageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })

	require.NoError(t, db.Exec(`
		CREATE TABLE knowledge_usage_daily (
			id VARCHAR(36) PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			knowledge_base_id VARCHAR(36) NOT NULL,
			knowledge_id VARCHAR(36) NOT NULL,
			stat_date VARCHAR(10) NOT NULL,
			knowledge_title VARCHAR(512) NOT NULL DEFAULT '',
			retrieve_requests INTEGER NOT NULL DEFAULT 0,
			retrieve_chunk_hits INTEGER NOT NULL DEFAULT 0,
			cited_answers INTEGER NOT NULL DEFAULT 0,
			cited_chunks INTEGER NOT NULL DEFAULT 0,
			score_sum REAL NOT NULL DEFAULT 0,
			score_count INTEGER NOT NULL DEFAULT 0,
			first_used_at DATETIME,
			last_used_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE UNIQUE INDEX uq_usage_scope
			ON knowledge_usage_daily (tenant_id, knowledge_base_id, knowledge_id, stat_date);
		CREATE TABLE knowledges (
			id VARCHAR(36) PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			knowledge_base_id VARCHAR(36) NOT NULL,
			title VARCHAR(255) NOT NULL DEFAULT '',
			file_name VARCHAR(255) NOT NULL DEFAULT '',
			parse_status VARCHAR(32) NOT NULL DEFAULT 'completed',
			created_at DATETIME,
			deleted_at DATETIME
		);
	`).Error)
	return db
}

func usageRow(tenantID uint64, kbID, knowledgeID, date string) *types.KnowledgeUsageDaily {
	day, _ := time.Parse(types.UsageStatDateLayout, date)
	row := types.NewKnowledgeUsageDaily(tenantID, kbID, knowledgeID, "Doc "+knowledgeID, day)
	point := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	row.RetrieveRequests = 1
	row.RetrieveChunkHits = 3
	row.ScoreSum = 1.5
	row.ScoreCount = 3
	row.FirstUsedAt = &point
	row.LastUsedAt = &point
	return row
}

// TestBumpKnowledgeUsageAccumulatesAcrossCalls is the core contract: a second
// hit on the same document-day adds to the existing row instead of replacing
// it or failing on the unique index. It also pins the SQLite dialect behaviour
// that bit us once: GREATEST() does not exist at runtime, so last_used_at must
// be advanced with max(), which both engines accept.
func TestBumpKnowledgeUsageAccumulatesAcrossCalls(t *testing.T) {
	db := newUsageTestDB(t)
	repo := NewKnowledgeUsageRepository(db)
	ctx := context.Background()

	require.NoError(t, repo.BumpKnowledgeUsage(ctx, usageRow(1, "kb", "docA", "2026-12-01")))
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, usageRow(1, "kb", "docA", "2026-12-01")))

	rows, err := repo.ListKnowledgeUsage(ctx, 1, "kb", "2026-12-01", "2026-12-01")
	require.NoError(t, err)
	require.Len(t, rows, 1, "a second bump must not create a second row")
	require.Equal(t, 2, rows[0].RetrieveRequests)
	require.Equal(t, 6, rows[0].RetrieveChunkHits)
	require.InDelta(t, 3.0, rows[0].ScoreSum, 1e-9)
	require.Equal(t, 6, rows[0].ScoreCount)
}

// TestBumpKnowledgeUsageAdvancesLastUsedOnly pins that a later hit moves
// last_used_at forward while an earlier one cannot drag it back, and that
// first_used_at keeps the earliest value.
func TestBumpKnowledgeUsageAdvancesLastUsedOnly(t *testing.T) {
	db := newUsageTestDB(t)
	repo := NewKnowledgeUsageRepository(db)
	ctx := context.Background()

	early := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	late := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)

	first := usageRow(1, "kb", "docA", "2026-12-01")
	first.FirstUsedAt, first.LastUsedAt = &late, &late
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, first))

	second := usageRow(1, "kb", "docA", "2026-12-01")
	second.FirstUsedAt, second.LastUsedAt = &early, &early
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, second))

	rows, err := repo.ListKnowledgeUsage(ctx, 1, "kb", "2026-12-01", "2026-12-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, early, rows[0].FirstUsedAt.UTC(), "first_used_at keeps the earliest hit")
	require.Equal(t, late, rows[0].LastUsedAt.UTC(), "last_used_at never moves backwards")
}

// TestListZeroUsageKnowledge returns live documents with no counters in the
// window while excluding documents that were used, documents in another KB,
// and soft-deleted rows.
func TestListZeroUsageKnowledge(t *testing.T) {
	db := newUsageTestDB(t)
	repo := NewKnowledgeUsageRepository(db)
	ctx := context.Background()

	require.NoError(t, db.Exec(`INSERT INTO knowledges
		(id, tenant_id, knowledge_base_id, title, file_name, parse_status, created_at, deleted_at) VALUES
		('used','1',?,'Used','used.pdf','completed',CURRENT_TIMESTAMP,NULL),
		('idle','1',?,'Idle','idle.pdf','completed',CURRENT_TIMESTAMP,NULL),
		('other','1','kb2','Other','other.pdf','completed',CURRENT_TIMESTAMP,NULL),
		('gone','1',?,'Gone','gone.pdf','completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		"kb", "kb", "kb").Error)
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, usageRow(1, "kb", "used", "2026-12-01")))
	// A stale row carrying the same document id under another KB must not mark
	// the live document in kb as used.
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, usageRow(1, "kb2", "idle", "2026-12-01")))

	rows, total, err := repo.ListZeroUsageKnowledge(ctx, 1, "kb", "2026-12-01", "2026-12-01", 10)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, rows, 1)
	require.Equal(t, "idle", rows[0].KnowledgeID)
	require.Equal(t, "Idle", rows[0].KnowledgeTitle)
}

// TestUsageCountsAgreeOnSoftDelete pins the invariant Stats relies on:
// document_total - zero_usage_total == active, which only holds if
// CountLiveKnowledge and ListZeroUsageKnowledge use the same notion of "live".
func TestUsageCountsAgreeOnSoftDelete(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	conn, _ := db.DB()
	conn.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`
		CREATE TABLE knowledges (
			id TEXT PRIMARY KEY, tenant_id INTEGER, knowledge_base_id TEXT,
			title TEXT, file_name TEXT DEFAULT '', parse_status TEXT DEFAULT 'completed',
			created_at DATETIME, deleted_at DATETIME
		);
		CREATE TABLE knowledge_usage_daily (
			id TEXT PRIMARY KEY, tenant_id INTEGER, knowledge_base_id TEXT,
			knowledge_id TEXT, stat_date TEXT, knowledge_title TEXT,
			retrieve_requests INTEGER DEFAULT 0,
			retrieve_chunk_hits INTEGER DEFAULT 0,
			cited_answers INTEGER DEFAULT 0, cited_chunks INTEGER DEFAULT 0,
			score_sum REAL DEFAULT 0, score_count INTEGER DEFAULT 0,
			first_used_at DATETIME, last_used_at DATETIME,
			created_at DATETIME, updated_at DATETIME
		);
		-- live and used
		INSERT INTO knowledges VALUES ('a',1,'kb','A','a.pdf','completed',CURRENT_TIMESTAMP,NULL);
		-- live and unused
		INSERT INTO knowledges VALUES ('b',1,'kb','B','b.pdf','completed',CURRENT_TIMESTAMP,NULL);
		-- soft-deleted but HAS a usage row (must not count toward either total)
		INSERT INTO knowledges VALUES ('c',1,'kb','C','c.pdf','completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
		-- another KB
		INSERT INTO knowledges VALUES ('d',1,'kb2','D','d.pdf','completed',CURRENT_TIMESTAMP,NULL);
		-- mid-deletion: still present in the table, but not live
		INSERT INTO knowledges VALUES ('e',1,'kb','E','e.pdf','deleting',CURRENT_TIMESTAMP,NULL);
		INSERT INTO knowledge_usage_daily (id,tenant_id,knowledge_base_id,knowledge_id,stat_date) VALUES
			('r1',1,'kb','a','2026-12-01'),
			('r2',1,'kb','c','2026-12-01');
	`).Error)

	repo := NewKnowledgeUsageRepository(db)
	ctx := context.Background()

	docTotal, err := repo.CountLiveKnowledge(ctx, 1, "kb")
	require.NoError(t, err)
	require.Equal(t, 2, docTotal,
		"live documents in kb: a and b (c soft-deleted, d other KB, e mid-deletion)")

	_, zeroTotal, err := repo.ListZeroUsageKnowledge(ctx, 1, "kb", "2026-12-01", "2026-12-01", 100)
	require.NoError(t, err)
	require.Equal(t, 1, zeroTotal, "only b has no usage row in window")

	require.Equal(t, 1, docTotal-zeroTotal, "active = total - zero")
}

func newUsageOverviewDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newUsageTestDB(t)
	require.NoError(t, db.Exec(`
		CREATE TABLE tenants (id INTEGER PRIMARY KEY, name TEXT NOT NULL, deleted_at DATETIME);
		CREATE TABLE knowledge_bases (
			id TEXT PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			is_temporary BOOLEAN NOT NULL DEFAULT 0,
			deleted_at DATETIME
		);
	`).Error)
	return db
}

func TestListKnowledgeUsageOverviewAggregatesLiveKBs(t *testing.T) {
	db := newUsageOverviewDB(t)
	ctx := context.Background()
	require.NoError(t, db.Exec(`
		INSERT INTO tenants (id, name) VALUES (1, 'Alpha'), (2, 'Beta');
		INSERT INTO knowledge_bases (id, tenant_id, name, is_temporary, deleted_at) VALUES
			('kb1', 1, 'Ops', 0, NULL),
			('kb2', 2, 'Sales', 0, NULL),
			('kb-gone', 1, 'Gone', 0, CURRENT_TIMESTAMP),
			('kb-temp', 1, 'Temp', 1, NULL),
			('kb-empty', 2, 'Empty', 0, NULL);
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title, file_name, parse_status,
			created_at, deleted_at) VALUES
			('a', 1, 'kb1', 'Doc A', 'a.pdf', 'completed', CURRENT_TIMESTAMP, NULL),
			('b', 1, 'kb1', 'Doc B', 'b.pdf', 'completed', CURRENT_TIMESTAMP, NULL),
			('c', 1, 'kb1', 'Doc C', 'c.pdf', 'completed', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('d', 2, 'kb2', 'Doc D', 'd.pdf', 'completed', CURRENT_TIMESTAMP, NULL);
	`).Error)

	repo := NewKnowledgeUsageRepository(db)
	mkRow := func(tenantID uint64, kbID, docID, date string, requests, cited int) *types.KnowledgeUsageDaily {
		day, err := time.Parse(types.UsageStatDateLayout, date)
		require.NoError(t, err)
		row := types.NewKnowledgeUsageDaily(tenantID, kbID, docID, "Doc "+docID, day)
		row.RetrieveRequests = requests
		row.RetrieveChunkHits = requests * 2
		row.CitedAnswers = cited
		row.CitedChunks = cited
		point := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		row.FirstUsedAt, row.LastUsedAt = &point, &point
		return row
	}
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, mkRow(1, "kb1", "a", "2026-12-01", 2, 1)))
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, mkRow(1, "kb1", "c", "2026-12-01", 5, 2)))
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, mkRow(2, "kb2", "d", "2026-12-02", 1, 0)))
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, mkRow(1, "kb1", "a", "2026-11-30", 99, 99)))

	rows, workspaces, err := repo.ListKnowledgeUsageOverview(ctx, "2026-12-01", "2026-12-02")
	require.NoError(t, err)
	byKB := map[string]*types.KnowledgeUsageKBOverview{}
	for _, row := range rows {
		byKB[row.KnowledgeBaseID] = row
	}
	require.Len(t, byKB, 3, "deleted and temporary KBs are excluded; empty live KB remains")
	require.NotContains(t, byKB, "kb-gone")
	require.NotContains(t, byKB, "kb-temp")

	kb1 := byKB["kb1"]
	require.Equal(t, uint64(1), kb1.TenantID)
	require.Equal(t, "Alpha", kb1.TenantName)
	require.Equal(t, "Ops", kb1.KnowledgeBaseName)
	require.Equal(t, 2, kb1.DocumentTotal, "live docs a and b; deleted c excluded")
	require.Equal(t, 1, kb1.ZeroUsageTotal, "b is unused")
	require.Equal(t, 7, kb1.RetrieveRequests, "a + c in window; out-of-window excluded")
	require.Equal(t, 14, kb1.RetrieveChunkHits)
	require.Equal(t, 3, kb1.CitedAnswers)
	require.Equal(t, 3, kb1.CitedChunks)
	require.NotNil(t, kb1.LastUsedAt)

	kb2 := byKB["kb2"]
	require.Equal(t, 1, kb2.DocumentTotal)
	require.Equal(t, 0, kb2.ZeroUsageTotal)
	require.Equal(t, 1, kb2.RetrieveRequests)
	require.Equal(t, "Beta", kb2.TenantName)

	empty := byKB["kb-empty"]
	require.Equal(t, 0, empty.DocumentTotal)
	require.Equal(t, 0, empty.RetrieveRequests)

	require.Len(t, workspaces, 2)
	require.Equal(t, "Alpha", workspaces[0].TenantName)
	require.Equal(t, uint64(1), workspaces[0].TenantID)
}
