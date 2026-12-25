package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openMigratedSQLiteForServiceUTCTests(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "service_utc.db")
	require.NoError(t, database.RunMigrationsWithOptions("sqlite3://unused", database.MigrationOptions{
		SQLiteDBPath: dbPath,
	}))
	db, err := database.OpenSQLite(dbPath, &gorm.Config{
		NowFunc: func() time.Time { return time.Now().UTC() },
		Logger:  gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.CloseDB(db) })
	return db
}

func envWithTZ(tz string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TZ=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "TZ="+tz)
}

func TestServicesSQLiteUTCConsistencyUnderAsiaShanghai(t *testing.T) {
	// On UTC CI runners, re-exec this test binary with TZ=Asia/Shanghai so
	// process-local time.Local initializes to +08:00 without racing background
	// goroutines that call time.Now() under -race.
	if _, offset := time.Now().Zone(); offset == 0 {
		exe, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.Command(exe, "-test.v", "-test.run=^TestServicesSQLiteUTCConsistencyUnderAsiaShanghai$")
		cmd.Env = envWithTZ("Asia/Shanghai")
		out, err := cmd.CombinedOutput()
		require.NoErrorf(t, err, "re-exec under TZ=Asia/Shanghai failed:\n%s", string(out))
		return
	}

	ctx := context.Background()
	db := openMigratedSQLiteForServiceUTCTests(t)

	require.NoError(t, db.Exec(
		`INSERT INTO tenants (id, name, business) VALUES (1, 'svc-utc-tenant', 'test')`,
	).Error)

	t.Run("DocumentProgressService sees freshly claimed UTC wiki op as processing", func(t *testing.T) {
		kb := &types.KnowledgeBase{
			ID:               "kb-svc-utc",
			Name:             "Service UTC KB",
			TenantID:         1,
			EmbeddingModelID: "emb-1",
			SummaryModelID:   "sum-1",
		}
		kb.IndexingStrategy.WikiEnabled = true
		require.NoError(t, db.Create(kb).Error)

		doc := &types.Knowledge{
			ID:               "doc-svc-utc",
			TenantID:         1,
			KnowledgeBaseID:  kb.ID,
			Type:             "file",
			Title:            "Active Wiki Doc",
			FileName:         "active.md",
			ParseStatus:      types.ParseStatusCompleted,
			SummaryStatus:    types.SummaryStatusCompleted,
			EnableStatus:     "enabled",
			EmbeddingModelID: "emb-1",
		}
		require.NoError(t, db.Create(doc).Error)

		pendingRepo := repository.NewTaskPendingOpsRepository(db)
		require.NoError(t, pendingRepo.Enqueue(ctx, &types.TaskPendingOp{
			TenantID: 1,
			TaskType: types.TypeWikiIngest,
			Scope:    types.TaskScopeKnowledgeBase,
			ScopeID:  kb.ID,
			Op:       WikiOpIngest,
			DedupKey: doc.ID,
			Payload:  []byte(`{"op":"ingest","knowledge_id":"doc-svc-utc"}`),
		}))
		claimed, err := pendingRepo.ClaimBatch(
			ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, kb.ID, 5,
			time.Now().Add(-wikiClaimStaleAfter),
		)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		queue := &progressTestQueue{}
		svc := NewDocumentProgressService(db, queue, nil, nil)
		page, err := svc.List(ctx, DocumentProgressFilter{
			KnowledgeBaseID: kb.ID,
			Status:          "all",
			Page:            1,
			PageSize:        20,
		})
		require.NoError(t, err)
		require.Len(t, page.Documents, 1)
		require.Equal(t, "processing", page.Documents[0].WikiStatus)
		require.False(t, page.Documents[0].CanStart)

		started, err := svc.StartWiki(ctx, DocumentWikiStartRequest{
			KnowledgeBaseID: kb.ID,
			Count:           5,
		})
		require.NoError(t, err)
		require.Zero(t, started.Started)
		require.Empty(t, queue.tasks)
	})

	t.Run("NotificationService returns unexpired UTC automation prompt under +08:00", func(t *testing.T) {
		userID := "user-notif-utc"
		auto := &types.Automation{
			ID:                     "auto-svc-utc",
			TenantID:               1,
			OwnerUserID:            userID,
			Name:                   "UTC Automation",
			Instruction:            "run",
			Enabled:                true,
			ApprovalTimeoutMinutes: 60,
		}
		require.NoError(t, db.Create(auto).Error)

		expiresAt := time.Now().Add(30 * time.Minute)
		promptRepo := repository.NewAgentPromptRepository(db)
		prompt := &types.AgentPrompt{
			ID:                 "prompt-svc-utc",
			TenantID:           1,
			SessionID:          "sess-notif-utc",
			UserID:             automationGrantUser(userID),
			AssistantMessageID: "msg-notif-utc",
			Kind:               types.AgentPromptKindToolApproval,
			Status:             types.AgentPromptSuspended,
			ExpiresAt:          &expiresAt,
			Request:            types.JSON(`{}`),
		}
		require.NoError(t, promptRepo.Create(ctx, prompt))

		run := &types.AutomationRun{
			ID:              "run-svc-utc",
			AutomationID:    auto.ID,
			TenantID:        1,
			SessionID:       prompt.SessionID,
			PendingPromptID: prompt.ID,
			Status:          types.AutomationRunAwaitingApproval,
			ScheduledAt:     time.Now().UTC(),
		}
		require.NoError(t, db.Create(run).Error)

		callerCtx := types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: userID})
		notifSvc := NewNotificationService(db)
		page, err := notifSvc.List(callerCtx, 20, false, "")
		require.NoError(t, err)
		require.Len(t, page.Pending, 1, "unexpired UTC prompt must stay visible in Asia/Shanghai")
		require.Equal(t, prompt.ID, page.Pending[0].ID)
	})

	t.Run("HousekeepingService does not prematurely fail fresh UTC summary in +08:00", func(t *testing.T) {
		doc := &types.Knowledge{
			ID:               "doc-hk-utc",
			TenantID:         1,
			KnowledgeBaseID:  "kb-svc-utc",
			Type:             "file",
			Title:            "Fresh Summary Doc",
			FileName:         "summary.md",
			ParseStatus:      types.ParseStatusCompleted,
			SummaryStatus:    types.SummaryStatusProcessing,
			EnableStatus:     "enabled",
			EmbeddingModelID: "emb-1",
		}
		require.NoError(t, db.Create(doc).Error)

		hk := NewHousekeepingService(db, nil, nil, nil)
		hk.runSweep(ctx)

		var got types.Knowledge
		require.NoError(t, db.Where("id = ?", doc.ID).First(&got).Error)
		require.Equal(
			t,
			types.SummaryStatusProcessing,
			got.SummaryStatus,
			"fresh UTC summary must not be marked failed by Sweep B in Asia/Shanghai",
		)
	})
}
