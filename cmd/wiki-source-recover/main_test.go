package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/database"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestWikiSourceRecoveryPrivateBackupDoesNotOverwrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-backups")
	require.NoError(t, writePrivate(dir, "original.json", map[string]any{"source": "retained", "counter": 1}))
	before, err := os.ReadFile(filepath.Join(dir, "original.json"))
	require.NoError(t, err)
	require.Error(t, writePrivate(dir, "original.json", map[string]any{"source": "changed"}))
	after, err := os.ReadFile(filepath.Join(dir, "original.json"))
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Error(t, writePrivate("relative-directory", "unsafe.json", nil))
}

func TestWikiSourceRecoveryStageIgnoresReadMetadataAndTracksRealProgress(t *testing.T) {
	p := types.WikiPage{ID: "page", Content: "committed facts", Status: "published", Version: 1}
	encode := func() []json.RawMessage {
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		return []json.RawMessage{raw}
	}
	before, err := sourceStage(encode(), nil, "source-version")
	require.NoError(t, err)
	p.UpdatedAt = time.Now()
	p.InLinks = types.StringArray{"incoming-link"}
	after, err := sourceStage(encode(), nil, "source-version")
	require.NoError(t, err)
	require.Equal(t, before, after)
	p.Content = "new committed facts"
	after, err = sourceStage(encode(), nil, "source-version")
	require.NoError(t, err)
	require.NotEqual(t, before, after)
}

func TestWikiSourceRecoveryPostgresPreviewIsScopedAndIdempotent(t *testing.T) {
	dsn := os.Getenv("WIKI_HISTORY_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"/physical_call_test", "/wiki_regression"}, parsed.Path)
	require.Equal(t, "127.0.0.1", parsed.Hostname())
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	adminPool, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = adminPool.Close() })
	name := "wiki_source_operator_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE DATABASE "+name).Error)
	t.Cleanup(func() { require.NoError(t, admin.Exec("DROP DATABASE "+name+" WITH (FORCE)").Error) })
	parsed.Path = "/" + name
	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	t.Chdir(root)
	require.NoError(t, database.RunMigrations(parsed.String()))
	db, err := gorm.Open(postgres.Open(parsed.String()), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	// Concurrent ledger indexes must work through the real migration runner,
	// in both directions, rather than inside a synthetic SQL transaction.
	migrator, err := migrate.New("file://migrations/versioned", parsed.String())
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = migrator.Close() })
	require.NoError(t, migrator.Migrate(3062))
	require.NoError(t, migrator.Up())
	for _, index := range []string{"idx_physical_model_calls_recovery_plan", "idx_physical_model_calls_wiki_inputs"} {
		var valid bool
		require.NoError(
			t,
			db.Raw(`SELECT i.indisvalid FROM pg_index i
 JOIN pg_class c ON c.oid=i.indexrelid WHERE c.relname=?`, index).
				Scan(&valid).
				Error,
		)
		require.True(t, valid, index)
	}
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Exec("SET LOCAL enable_seqscan=off").Error)
		for index, query := range map[string]string{
			"idx_physical_model_calls_recovery_plan": `SELECT count(*) FROM physical_model_calls
 WHERE tenant_id=1 AND metadata->>'recovery_plan_id'='plan'`,
			"idx_physical_model_calls_wiki_inputs": `SELECT physical_call_id FROM physical_model_calls
 WHERE tenant_id=1 AND model_id='m' AND metadata->>'knowledge_base_id'='kb'
 AND metadata->>'context_hash'='context' AND metadata->>'prompt_hash'='prompt'`,
		} {
			var plan string
			require.NoError(t, tx.Raw("EXPLAIN (FORMAT JSON) "+query).Row().Scan(&plan))
			require.Contains(t, plan, index)
			require.NotContains(t, plan, `"Node Type": "Seq Scan"`)
		}
		return nil
	}))
	f := fixture.Seed(t, db)
	f.PreparePublished(t)
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "true")
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	repo := repository.NewWikiPageRepository(db)
	ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	trace, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	require.NoError(
		t,
		repo.Create(
			trace,
			&types.WikiPage{
				ID:              "preview-page",
				TenantID:        1,
				KnowledgeBaseID: "public-two",
				Slug:            "concept/preview-page",
				Content:         "verified facts",
				Status:          "published",
				PageType:        "concept",
				Version:         1,
				LastEditSource:  types.WikiEditSourcePipeline,
				SourceRefs:      types.StringArray{"public-two-doc"},
			},
		),
	)
	op := &types.TaskPendingOp{
		TenantID:   1,
		TaskType:   "wiki:ingest",
		Scope:      "knowledge_base",
		ScopeID:    "public-two",
		Op:         "ingest",
		DedupKey:   "public-two-doc",
		Payload:    json.RawMessage(`{"op":"ingest","knowledge_id":"public-two-doc","attempt":1}`),
		EnqueuedAt: time.Now(),
	}
	require.NoError(t, db.Create(op).Error)
	audit, err := repository.AuditWikiRecovery(context.Background(), db, 1, "public-two")
	require.NoError(t, err)
	var first, second *sourcePreview
	read := func(callBudget int) (*sourcePreview, error) {
		var p *sourcePreview
		err := db.Transaction(func(tx *gorm.DB) error {
			var e error
			p, e = preview(tx, audit, "public-two-doc", 1, callBudget)
			return e
		}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		return p, err
	}
	first, err = read(0)
	require.NoError(t, err)
	second, err = read(0)
	require.NoError(t, err)
	require.Equal(t, first.Snapshot, second.Snapshot)
	require.Equal(t, op.ID, first.Plan.OperationID)
	require.NotEmpty(t, first.Pages)
	require.Len(t, first.Proofs, len(first.Pages))
	// Legacy empty source refs may be SQL NULL or JSON null. They do not
	// reference this source and must not make an otherwise read-only preview
	// fail on jsonb_array_elements_text(null).
	require.NoError(
		t,
		db.Create(
			&types.WikiPage{
				ID:              "legacy-empty-refs",
				TenantID:        1,
				KnowledgeBaseID: "public-two",
				Slug:            "concept/legacy-empty-refs",
				Content:         "unattributed legacy page",
				Status:          "published",
				PageType:        "concept",
				Version:         1,
			},
		).Error,
	)
	for _, value := range []string{"null", "[]"} {
		require.NoError(
			t,
			db.Exec("UPDATE wiki_pages SET source_refs=CAST(? AS jsonb) WHERE id='legacy-empty-refs'", value).Error,
		)
		empty, readErr := read(0)
		require.NoError(t, readErr)
		require.Equal(t, first.Snapshot, empty.Snapshot, "unattributed pages do not alter the selected source snapshot")
	}
	second, err = read(4)
	require.NoError(t, err)
	require.Equal(t, first.Plan.PlanID, second.Plan.PlanID, "budget changes cannot create another admission pool")
	require.NotEqual(t, first.Snapshot, second.Snapshot)
	// The same reviewed stage has one durable budget pool. Increasing its
	// cap keeps the original operation and prior spent admissions intact.
	backupDir := filepath.Join(t.TempDir(), "before-apply")
	require.NoError(t, writePrivate(backupDir, "preview.json", first))
	require.NoError(t, persistPlan(context.Background(), db, audit, first))
	t.Run("zero_budget_archived_trigger", func(t *testing.T) {
		zero, readErr := read(0)
		require.NoError(t, readErr)
		testZeroBudgetArchiveRearm(t, db, audit, zero)
	})
	require.Error(
		t,
		persistPlan(context.Background(), db, audit, first),
		"a changed snapshot must be reviewed before replay",
	)
	updated, err := read(4)
	require.NoError(t, err)
	require.Equal(t, first.Plan.PlanID, updated.Plan.PlanID)
	require.NoError(t, writePrivate(backupDir, "budget-increase.json", updated))
	require.NoError(t, persistPlan(context.Background(), db, audit, updated))
	var planRows int64
	require.NoError(
		t,
		db.Model(&types.TaskPendingOp{}).Where("scope='wiki_source_recovery_plan'").Count(&planRows).Error,
	)
	require.EqualValues(t, 1, planRows)
	t.Run("missing_trigger_keeps_positive_budget", func(t *testing.T) {
		reviewed, readErr := read(4)
		require.NoError(t, readErr)
		testMissingSourceTrigger(t, db, audit, reviewed)
	})
	t.Run("known_result_rebuild_binds_paid_evidence", func(t *testing.T) {
		testKnownResultRebuildPreview(t, db, audit)
	})
	var original types.TaskPendingOp
	require.NoError(t, db.Where("id=?", op.ID).Take(&original).Error)
	require.JSONEq(t, string(op.Payload), string(original.Payload))
	require.Equal(t, op.FailCount, original.FailCount)
	require.Nil(t, original.ClaimedAt)
	_, err = preview(db, audit, "public-two-doc", 2, 4)
	require.Error(t, err)
	other := *audit
	other.TenantID = 2
	_, err = preview(db, &other, "public-two-doc", 1, 4)
	require.Error(t, err)
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Where("id=?", op.ID).Update("claimed_at", time.Now()).Error)
	_, err = read(4)
	require.Error(t, err, "a live original claim must never be stolen")
}
