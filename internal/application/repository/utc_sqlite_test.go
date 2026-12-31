package repository

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/migrations"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openMigratedSQLiteForUTCTests(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "utc.db")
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

func shanghaiLocation(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}

func requireRawUTCTimestamp(t *testing.T, raw string, label string) {
	t.Helper()
	require.NotEmpty(t, raw, "%s must not be empty", label)
	require.Truef(
		t,
		strings.HasSuffix(raw, "+00:00") || strings.HasSuffix(raw, "Z"),
		"%s must be persisted in UTC (+00:00 or Z), got %q",
		label,
		raw,
	)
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

func TestSQLiteUTCTimestampsUnderNonUTCTimezone(t *testing.T) {
	// On UTC CI runners, re-exec this test binary with TZ=Asia/Shanghai so
	// process-local time.Local initializes to +08:00 without mutating global
	// time.Local concurrently under -race.
	if _, offset := time.Now().Zone(); offset == 0 {
		exe, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.Command(exe, "-test.v", "-test.run=^TestSQLiteUTCTimestampsUnderNonUTCTimezone$")
		cmd.Env = envWithTZ("Asia/Shanghai")
		out, err := cmd.CombinedOutput()
		require.NoErrorf(t, err, "re-exec under TZ=Asia/Shanghai failed:\n%s", string(out))
		return
	}

	shanghai := shanghaiLocation(t)
	ctx := context.Background()
	db := openMigratedSQLiteForUTCTests(t)

	// Seed a tenant and KB for foreign-key/scope dependent repositories.
	require.NoError(t, db.Exec(
		`INSERT INTO tenants (id, name, business) VALUES (1, 'utc-tenant', 'test')`,
	).Error)
	require.NoError(t, db.Exec(
		`INSERT INTO knowledge_bases (id, name, tenant_id, embedding_model_id, summary_model_id) `+
			`VALUES ('kb-utc', 'UTC KB', 1, 'emb-1', 'sum-1')`,
	).Error)

	t.Run("task_queue claims and staleBefore comparisons stay UTC", func(t *testing.T) {
		repo := NewTaskPendingOpsRepository(db)
		op := &types.TaskPendingOp{
			TenantID:   1,
			TaskType:   types.TypeWikiIngest,
			Scope:      types.TaskScopeKnowledgeBase,
			ScopeID:    "kb-utc",
			Op:         "ingest",
			DedupKey:   "doc-utc-1",
			Payload:    []byte(`{"op":"ingest"}`),
			EnqueuedAt: time.Now().In(shanghai),
		}
		require.NoError(t, repo.Enqueue(ctx, op))

		nowShanghai := time.Now().In(shanghai)
		claimed, err := repo.ClaimBatch(
			ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, "kb-utc", 5,
			nowShanghai.Add(-5*time.Minute),
		)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		// Raw stored claimed_at must be UTC (+00:00 or Z), never +08:00.
		var rawClaimedAt string
		require.NoError(t, db.Raw(
			"SELECT CAST(claimed_at AS TEXT) FROM task_pending_ops WHERE id = ?", claimed[0].ID,
		).Scan(&rawClaimedAt).Error)
		requireRawUTCTimestamp(t, rawClaimedAt, "task_pending_ops.claimed_at")

		// A fresh claim must NOT be treated as stale when staleBefore is passed in +08:00.
		reclaimed, err := repo.ClaimBatch(
			ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, "kb-utc", 5,
			time.Now().In(shanghai).Add(-5*time.Minute),
		)
		require.NoError(t, err)
		require.Empty(t, reclaimed, "freshly claimed op must not be prematurely reclaimed under Asia/Shanghai")

		counter, ok := repo.(interfaces.TaskPendingOpsClaimableCounter)
		require.True(t, ok)
		claimable, err := counter.ClaimableCount(
			ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, "kb-utc",
			time.Now().In(shanghai).Add(-5*time.Minute),
		)
		require.NoError(t, err)
		require.Zero(t, claimable)

		// IncrFailCount uses Raw("UPDATE ... RETURNING ...") and must succeed on SQLiteRWPool.
		failCount, err := repo.IncrFailCount(ctx, claimed[0].ID)
		require.NoError(t, err)
		require.Equal(t, 1, failCount)

		// Once staleBefore moves past claimed_at, the op becomes claimable again.
		reclaimedLater, err := repo.ClaimBatch(
			ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, "kb-utc", 5,
			time.Now().In(shanghai).Add(1*time.Minute),
		)
		require.NoError(t, err)
		require.Len(t, reclaimedLater, 1)
	})

	t.Run("wiki_page_links persists UTC updated_at", func(t *testing.T) {
		repo := NewWikiPageRepository(db)
		page := &types.WikiPage{
			ID:              "wp-utc-1",
			TenantID:        1,
			KnowledgeBaseID: "kb-utc",
			Slug:            "target-page",
			Title:           "Target",
			PageType:        types.WikiPageTypeConcept,
			Content:         "body",
			Status:          types.WikiPageStatusPublished,
			Version:         1,
			InLinks:         types.StringArray{},
			OutLinks:        types.StringArray{},
		}
		require.NoError(t, db.Create(page).Error)

		require.NoError(t, repo.AddInLink(ctx, 1, "kb-utc", "target-page", "source-a"))
		var rawUpdatedAt string
		require.NoError(t, db.Raw(
			"SELECT CAST(updated_at AS TEXT) FROM wiki_pages WHERE id = ?", page.ID,
		).Scan(&rawUpdatedAt).Error)
		requireRawUTCTimestamp(t, rawUpdatedAt, "AddInLink wiki_pages.updated_at")

		prev, err := repo.GetBySlug(ctx, "kb-utc", "target-page")
		require.NoError(t, err)
		updated := *prev
		updated.OutLinks = types.StringArray{"dest-b"}
		require.NoError(t, repo.UpdateLinks(ctx, prev, &updated))
		require.NoError(t, db.Raw(
			"SELECT CAST(updated_at AS TEXT) FROM wiki_pages WHERE id = ?", page.ID,
		).Scan(&rawUpdatedAt).Error)
		requireRawUTCTimestamp(t, rawUpdatedAt, "UpdateLinks wiki_pages.updated_at")

		require.NoError(t, repo.RemoveInLink(ctx, 1, "kb-utc", "target-page", "source-a"))
		require.NoError(t, db.Raw(
			"SELECT CAST(updated_at AS TEXT) FROM wiki_pages WHERE id = ?", page.ID,
		).Scan(&rawUpdatedAt).Error)
		requireRawUTCTimestamp(t, rawUpdatedAt, "RemoveInLink wiki_pages.updated_at")
	})

	t.Run("sandbox_allocation cleanup_due_at compares accurately in +08:00", func(t *testing.T) {
		repo := NewSandboxAllocationRepository(db)
		require.NoError(t, db.Exec(
			`INSERT INTO sessions (id, tenant_id, user_id, owner_auth_source) VALUES ('sess-utc-1', 1, 'u-1', 'web')`,
		).Error)

		nowShanghai := time.Now().In(shanghai)
		assignment := &types.SessionSandboxAssignment{
			SessionID:      "sess-utc-1",
			ConfigTenantID: 1,
			ConfigID:       "cfg-utc",
			MachineDigest:  "digest-utc-1",
		}
		machine := &types.SandboxUserMachine{
			MachineDigest:  "digest-utc-1",
			ConfigTenantID: 1,
			ConfigID:       "cfg-utc",
			OwnerTenantID:  1,
			OwnerID:        "u-1",
		}
		_, err := repo.ClaimPlacement(ctx, assignment, machine, interfaces.PlacementPin{})
		require.NoError(t, err)

		_, err = repo.RetireSessions(ctx, []string{"sess-utc-1"}, nowShanghai)
		require.NoError(t, err)

		// Reschedule cleanup 1 hour into the future.
		require.NoError(t, repo.RetryWorkspaceCleanup(ctx, "sess-utc-1", nowShanghai.Add(1*time.Hour)))

		// Querying with local +08:00 "now" must NOT fire a future cleanup 7 hours early.
		dueNow, err := repo.ListDueWorkspaceCleanups(ctx, nowShanghai, 10)
		require.NoError(t, err)
		require.Empty(t, dueNow)

		// Querying 2 hours later in +08:00 must return the due cleanup.
		dueLater, err := repo.ListDueWorkspaceCleanups(ctx, nowShanghai.Add(2*time.Hour), 10)
		require.NoError(t, err)
		require.Len(t, dueLater, 1)
		require.Equal(t, "sess-utc-1", dueLater[0].SessionID)
	})

	t.Run("agent_prompt leases and expiry compare accurately in +08:00", func(t *testing.T) {
		repo := NewAgentPromptRepository(db)
		nowShanghai := time.Now().In(shanghai)
		futureLease := nowShanghai.Add(15 * time.Minute)
		futureExpiry := nowShanghai.Add(30 * time.Minute)
		prompt := &types.AgentPrompt{
			ID:                 "prompt-utc-1",
			TenantID:           1,
			SessionID:          "sess-utc-1",
			UserID:             "u-1",
			AssistantMessageID: "msg-utc-1",
			Kind:               "ask_user",
			Status:             types.AgentPromptPending,
			OwnerInstance:      "node-1",
			LeaseUntil:         &futureLease,
			ExpiresAt:          &futureExpiry,
			Request:            types.JSON(`{}`),
		}
		require.NoError(t, repo.Create(ctx, prompt))

		staleNow, err := repo.ListStaleLeases(ctx, []string{types.AgentPromptPending}, nowShanghai, 10)
		require.NoError(t, err)
		require.Empty(t, staleNow, "unexpired +08:00 lease must not be reported as stale")

		ok, err := repo.RenewLease(ctx, "prompt-utc-1", "node-1", nowShanghai.Add(20*time.Minute))
		require.NoError(t, err)
		require.True(t, ok)

		staleAfter, err := repo.ListStaleLeases(
			ctx, []string{types.AgentPromptPending}, nowShanghai.Add(25*time.Minute), 10,
		)
		require.NoError(t, err)
		require.Len(t, staleAfter, 1)
		require.Equal(t, "prompt-utc-1", staleAfter[0].ID)
	})

	t.Run("mcp_oauth refresh lease respects UTC comparison in +08:00", func(t *testing.T) {
		require.NoError(t, db.Exec(
			`INSERT INTO mcp_services (id, tenant_id, name, transport_type) VALUES ('svc-utc-1', 1, 'svc', 'http')`,
		).Error)
		repo := NewMCPOAuthRepository(db)
		principal := types.Principal{Type: types.PrincipalWebUser, ID: "u-1"}
		tok := &types.MCPOAuthToken{
			ID:            "tok-utc-1",
			TenantID:      1,
			UserID:        "u-1",
			ServiceID:     "svc-utc-1",
			PrincipalType: principal.Type,
			PrincipalID:   principal.ID,
			AccessToken:   "secret",
			ExpiresAt:     time.Now().In(shanghai).Add(time.Hour),
		}
		require.NoError(t, repo.SaveToken(ctx, tok))

		acquired, err := repo.TryAcquireTokenRefreshLease(
			ctx, 1, principal, "svc-utc-1", "lease-1", time.Now().In(shanghai).Add(10*time.Minute),
		)
		require.NoError(t, err)
		require.True(t, acquired)

		var rawLease string
		require.NoError(t, db.Raw(
			"SELECT CAST(refresh_lease_until AS TEXT) FROM mcp_oauth_tokens WHERE id = ?", tok.ID,
		).Scan(&rawLease).Error)
		requireRawUTCTimestamp(t, rawLease, "mcp_oauth_tokens.refresh_lease_until")

		// Competing refresh must be blocked while lease-1 is still valid.
		acquired2, err := repo.TryAcquireTokenRefreshLease(
			ctx, 1, principal, "svc-utc-1", "lease-2", time.Now().In(shanghai).Add(10*time.Minute),
		)
		require.NoError(t, err)
		require.False(t, acquired2, "active UTC refresh lease must block competing acquisition in Asia/Shanghai")

		// An expired +08:00 lease must be re-acquirable immediately (not stuck for 8 hours).
		tokExpired := &types.MCPOAuthToken{
			ID:            "tok-utc-expired",
			TenantID:      1,
			UserID:        "u-2",
			ServiceID:     "svc-utc-1",
			PrincipalType: principal.Type,
			PrincipalID:   "u-2",
			AccessToken:   "secret-2",
			ExpiresAt:     time.Now().In(shanghai).Add(time.Hour),
		}
		principal2 := types.Principal{Type: types.PrincipalWebUser, ID: "u-2"}
		require.NoError(t, repo.SaveToken(ctx, tokExpired))
		acquiredExpired, err := repo.TryAcquireTokenRefreshLease(
			ctx, 1, principal2, "svc-utc-1", "lease-expired", time.Now().In(shanghai).Add(-1*time.Minute),
		)
		require.NoError(t, err)
		require.True(t, acquiredExpired)
		reacquired, err := repo.TryAcquireTokenRefreshLease(
			ctx, 1, principal2, "svc-utc-1", "lease-takeover", time.Now().In(shanghai).Add(10*time.Minute),
		)
		require.NoError(t, err)
		require.True(t, reacquired, "expired +08:00 refresh lease must be re-acquirable immediately")
	})

	t.Run("auth_tokens DeleteExpiredTokens works on SQLite with UTC expiry", func(t *testing.T) {
		tokenRepo := NewAuthTokenRepository(db)
		nowShanghai := time.Now().In(shanghai)
		expired := &types.AuthToken{
			ID:        "tok-exp-1",
			UserID:    "u-1",
			Token:     "expired-token-value",
			TokenType: "access_token",
			ExpiresAt: nowShanghai.Add(-5 * time.Minute),
			CreatedAt: nowShanghai.Add(-time.Hour),
			UpdatedAt: nowShanghai.Add(-time.Hour),
		}
		valid := &types.AuthToken{
			ID:        "tok-val-1",
			UserID:    "u-1",
			Token:     "valid-token-value",
			TokenType: "access_token",
			ExpiresAt: nowShanghai.Add(30 * time.Minute),
			CreatedAt: nowShanghai,
			UpdatedAt: nowShanghai,
		}
		require.NoError(t, tokenRepo.CreateToken(ctx, expired))
		require.NoError(t, tokenRepo.CreateToken(ctx, valid))

		require.NoError(t, tokenRepo.DeleteExpiredTokens(ctx))

		_, err := tokenRepo.GetTokenByID(ctx, expired.ID)
		require.ErrorIs(t, err, ErrTokenNotFound)
		gotValid, err := tokenRepo.GetTokenByID(ctx, valid.ID)
		require.NoError(t, err)
		require.Equal(t, valid.ID, gotValid.ID)
	})

	t.Run("messages pagination respects zoned before_time against UTC created_at", func(t *testing.T) {
		msgRepo := NewMessageRepository(db)
		base := time.Now().UTC().Truncate(time.Second)
		older := &types.Message{
			ID:        "msg-utc-older",
			SessionID: "sess-utc-1",
			Role:      "user",
			Content:   "older",
			CreatedAt: base.Add(-10 * time.Minute).In(shanghai),
		}
		newer := &types.Message{
			ID:        "msg-utc-newer",
			SessionID: "sess-utc-1",
			Role:      "assistant",
			Content:   "newer",
			CreatedAt: base.Add(-1 * time.Minute).In(shanghai),
		}
		_, err := msgRepo.CreateMessage(ctx, older)
		require.NoError(t, err)
		_, err = msgRepo.CreateMessage(ctx, newer)
		require.NoError(t, err)

		// Cutoff at -5m expressed in +08:00 must return only the -10m message, not the -1m message.
		cutoffShanghai := base.Add(-5 * time.Minute).In(shanghai)
		got, err := msgRepo.GetMessagesBySessionBeforeTime(ctx, "sess-utc-1", cutoffShanghai, 10)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, older.ID, got[0].ID)
	})

	t.Run("wiki_page Create and Update normalize local updated_at to UTC", func(t *testing.T) {
		repo := NewWikiPageRepository(db)
		editAt := time.Now().In(shanghai)
		page := &types.WikiPage{
			ID:              "wp-edit-utc-1",
			TenantID:        1,
			KnowledgeBaseID: "kb-utc",
			Slug:            "edited-page",
			Title:           "Edited",
			PageType:        types.WikiPageTypeConcept,
			Content:         "v1",
			Status:          types.WikiPageStatusPublished,
			Version:         1,
			InLinks:         types.StringArray{},
			OutLinks:        types.StringArray{},
			CreatedAt:       editAt,
			UpdatedAt:       editAt,
		}
		require.NoError(t, repo.Create(ctx, page))

		var rawUpdatedAt string
		require.NoError(t, db.Raw(
			"SELECT CAST(updated_at AS TEXT) FROM wiki_pages WHERE id = ?", page.ID,
		).Scan(&rawUpdatedAt).Error)
		requireRawUTCTimestamp(t, rawUpdatedAt, "wiki_page.Create updated_at")

		page.Content = "v2"
		page.UpdatedAt = editAt.Add(time.Minute)
		require.NoError(t, repo.Update(ctx, page))
		require.NoError(t, db.Raw(
			"SELECT CAST(updated_at AS TEXT) FROM wiki_pages WHERE id = ?", page.ID,
		).Scan(&rawUpdatedAt).Error)
		requireRawUTCTimestamp(t, rawUpdatedAt, "wiki_page.Update updated_at")
	})
}

func TestSQLiteUpgradeNormalizesLegacyTimestampsForRewind(t *testing.T) {
	shanghai := shanghaiLocation(t)
	ctx := context.Background()

	// Stage SQLite migrations up to v55 (pre-UTC normalization).
	legacyDir := filepath.Join(t.TempDir(), "sqlite_v55")
	require.NoError(t, os.MkdirAll(legacyDir, 0o755))
	entries, err := fs.ReadDir(migrations.SQLiteFS, "sqlite")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			continue
		}
		ver, convErr := strconv.Atoi(prefix)
		if convErr != nil || ver > 55 {
			continue
		}
		data, readErr := fs.ReadFile(migrations.SQLiteFS, "sqlite/"+entry.Name())
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(legacyDir, entry.Name()), data, 0o600))
	}

	dbPath := filepath.Join(t.TempDir(), "legacy_upgrade.db")
	require.NoError(t, database.RunMigrationsWithOptions("sqlite3://unused", database.MigrationOptions{
		SQLiteDBPath:  dbPath,
		MigrationsDir: legacyDir,
	}))

	// Seed a legacy pre-upgrade conversation containing +08:00, T-separated UTC,
	// and Z-suffixed timestamps, plus legacy -05:00 rows in audit_logs and tenant_invitations.
	preDB, err := database.OpenSQLite(dbPath, &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, preDB.Exec(
		`INSERT INTO tenants (id, name, business) VALUES (1, 'legacy-tenant', 'test')`,
	).Error)
	require.NoError(t, preDB.Exec(
		`INSERT INTO sessions (id, tenant_id, user_id, owner_auth_source) VALUES ('sess-legacy', 1, 'u-1', 'web')`,
	).Error)
	require.NoError(t, preDB.Exec(
		`INSERT INTO messages (id, request_id, session_id, role, content, is_completed, created_at, updated_at) VALUES
		 ('m-0750-t', 'req-0', 'sess-legacy', 'user', 'keep-t-utc', 1,
		  '2026-04-01T07:50:00+00:00', '2026-04-01T07:50:00+00:00'),
		 ('m-0752-z', 'req-0', 'sess-legacy', 'assistant', 'keep-z-utc', 1,
		  '2026-04-01T07:52:00.123000Z', '2026-04-01T07:52:00.123000Z'),
		 ('m-1555', 'req-1', 'sess-legacy', 'user', 'keep-user', 1,
		  '2026-04-01 15:55:00.123456789+08:00', '2026-04-01 15:55:00.123456789+08:00'),
		 ('m-1600', 'req-1', 'sess-legacy', 'assistant', 'keep-assistant', 1,
		  '2026-04-01 16:00:00.654321+08:00', '2026-04-01 16:00:00.654321+08:00'),
		 ('m-1605', 'req-2', 'sess-legacy', 'user', 'drop-later', 1,
		  '2026-04-01 16:05:00+08:00', '2026-04-01 16:05:00+08:00')`,
	).Error)
	require.NoError(t, preDB.Exec(
		`INSERT INTO audit_logs (id, tenant_id, action, created_at) VALUES
		 (1001, 1, 'login', '2026-04-01 08:30:00-05:00')`,
	).Error)
	require.NoError(t, preDB.Exec(
		`INSERT INTO tenant_invitations
		 (id, tenant_id, invited_by, invitee_user_id, role, status, expires_at, created_at, updated_at)
		 VALUES (2001, 1, 'u-1', 'u-2', 'viewer', 'pending',
		  '2026-04-01 08:30:00-05:00', '2026-04-01 08:00:00-05:00', '2026-04-01 08:00:00-05:00')`,
	).Error)
	require.NoError(t, database.CloseDB(preDB))

	// Upgrade to latest embedded migrations (applying 000056_normalize_utc_timestamps).
	require.NoError(t, database.RunMigrationsWithOptions("sqlite3://unused", database.MigrationOptions{
		SQLiteDBPath: dbPath,
	}))

	db, err := database.OpenSQLite(dbPath, &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.CloseDB(db) })

	// Verify fractional precision and UTC canonicalization in raw SQLite storage.
	readRaw := func(query string) string {
		var out string
		require.NoError(t, db.Raw(query).Scan(&out).Error)
		return out
	}
	require.Equal(t, "2026-04-01 07:50:00+00:00", readRaw(
		"SELECT CAST(created_at AS TEXT) FROM messages WHERE id = 'm-0750-t'",
	))
	require.Equal(t, "2026-04-01 07:52:00.123+00:00", readRaw(
		"SELECT CAST(created_at AS TEXT) FROM messages WHERE id = 'm-0752-z'",
	))
	require.Equal(t, "2026-04-01 07:55:00.123456789+00:00", readRaw(
		"SELECT CAST(created_at AS TEXT) FROM messages WHERE id = 'm-1555'",
	))
	require.Equal(t, "2026-04-01 08:00:00.654321+00:00", readRaw(
		"SELECT CAST(created_at AS TEXT) FROM messages WHERE id = 'm-1600'",
	))
	require.Equal(t, "2026-04-01 08:05:00+00:00", readRaw(
		"SELECT CAST(created_at AS TEXT) FROM messages WHERE id = 'm-1605'",
	))
	require.Equal(t, "2026-04-01 13:30:00+00:00", readRaw(
		"SELECT CAST(created_at AS TEXT) FROM audit_logs WHERE id = 1001",
	))
	require.Equal(t, "2026-04-01 13:30:00+00:00", readRaw(
		"SELECT CAST(expires_at AS TEXT) FROM tenant_invitations WHERE id = 2001",
	))

	// Exclusive rewind to the 16:00 assistant message must delete ONLY m-1605
	// and keep all four earlier messages (including T-separated and Z-suffixed rows).
	msgRepo := NewMessageRepository(db)
	boundary1600 := time.Date(2026, 4, 1, 16, 0, 0, 654321000, shanghai)
	deleted, err := msgRepo.DeleteMessagesFrom(ctx, "sess-legacy", boundary1600, "m-1600", false)
	require.NoError(t, err)
	require.Len(t, deleted, 1)
	require.Equal(t, "m-1605", deleted[0].ID)

	remaining, err := msgRepo.GetMessagesBySession(ctx, "sess-legacy", 1, 10)
	require.NoError(t, err)
	require.Len(t, remaining, 4)
	require.Equal(t, "m-0750-t", remaining[0].ID)
	require.Equal(t, "m-0752-z", remaining[1].ID)
	require.Equal(t, "m-1555", remaining[2].ID)
	require.Equal(t, "m-1600", remaining[3].ID)

	// Cutoff 10:00 UTC must NOT prematurely purge/expire the 08:30-05:00 (13:30 UTC) rows.
	cutoff1000UTC := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	auditRepo := NewAuditLogRepository(db)
	purged, err := auditRepo.DeleteOlderThan(ctx, cutoff1000UTC)
	require.NoError(t, err)
	require.Zero(t, purged, "13:30 UTC audit log must not be purged at 10:00 UTC")

	invRepo := NewTenantInvitationRepository(db)
	expiredCount, err := invRepo.SweepExpired(ctx, cutoff1000UTC)
	require.NoError(t, err)
	require.Zero(t, expiredCount, "13:30 UTC invitation must not be expired at 10:00 UTC")
}
