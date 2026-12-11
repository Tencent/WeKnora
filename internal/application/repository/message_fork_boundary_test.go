package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newMessageRepositoryForForkTest(t *testing.T) (*messageRepository, *gorm.DB) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}))

	return &messageRepository{db: db}, db
}

func seedMessage(t *testing.T, db *gorm.DB, id, sessionID, role string, at time.Time) {
	t.Helper()
	// Message.BeforeCreate always assigns a fresh UUID, which would discard
	// the IDs these tests use as both expected results and the composite
	// cursor. Skip hooks so the seeded identity is the one the queries see.
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Message{
		ID:        id,
		SessionID: sessionID,
		Role:      role,
		CreatedAt: at,
	}).Error)
}

// Same-millisecond messages must come back in a deterministic order, otherwise
// a fork boundary drawn at one of them is not reproducible.
func TestGetMessagesBySessionBreaksTimestampTiesById(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := context.Background()
	at := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)

	seedMessage(t, db, "m-c", "s1", "assistant", at)
	seedMessage(t, db, "m-a", "s1", "user", at)
	seedMessage(t, db, "m-b", "s1", "assistant", at)

	got, err := repo.GetMessagesBySession(ctx, "s1", 1, 10)
	require.NoError(t, err)
	require.Equal(t, []string{"m-a", "m-b", "m-c"}, messageIDs(got))
}

func TestListMessagesBySessionUpToExcludesBoundaryAndLater(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := context.Background()
	base := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)

	seedMessage(t, db, "m1", "s1", "user", base)
	seedMessage(t, db, "m2", "s1", "assistant", base.Add(time.Second))
	seedMessage(t, db, "m3", "s1", "user", base.Add(2*time.Second))
	seedMessage(t, db, "m4", "s1", "assistant", base.Add(3*time.Second))
	seedMessage(t, db, "other", "s2", "user", base)

	got, err := repo.ListMessagesBySessionUpTo(ctx, "s1", base.Add(2*time.Second), "m3")
	require.NoError(t, err)
	require.Equal(t, []string{"m1", "m2"}, messageIDs(got))
}

// The boundary is a composite (created_at, id) cursor, so a message sharing the
// boundary's timestamp is included only when its ID sorts before the boundary's.
func TestListMessagesBySessionUpToUsesCompositeCursor(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := context.Background()
	at := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)

	seedMessage(t, db, "m-a", "s1", "user", at)
	seedMessage(t, db, "m-b", "s1", "assistant", at)
	seedMessage(t, db, "m-c", "s1", "user", at)

	got, err := repo.ListMessagesBySessionUpTo(ctx, "s1", at, "m-c")
	require.NoError(t, err)
	require.Equal(t, []string{"m-a", "m-b"}, messageIDs(got))
}

func TestListMessagesBySessionUpToSkipsSoftDeleted(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := context.Background()
	base := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)

	seedMessage(t, db, "m1", "s1", "user", base)
	seedMessage(t, db, "m2", "s1", "assistant", base.Add(time.Second))
	seedMessage(t, db, "boundary", "s1", "user", base.Add(2*time.Second))
	require.NoError(t, db.Delete(&types.Message{}, "id = ?", "m2").Error)

	got, err := repo.ListMessagesBySessionUpTo(ctx, "s1", base.Add(2*time.Second), "boundary")
	require.NoError(t, err)
	require.Equal(t, []string{"m1"}, messageIDs(got))
}

func TestRecordRestoredArtifactMtimeOnlyTouchesThisSession(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := context.Background()
	at := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)
	oldMod := at
	newMod := at.Add(time.Minute)
	hash := "abc"
	art := types.MessageArtifacts{{
		SourcePath: "/workspace/output/report.pptx", FileName: "report.pptx",
		ModTime: oldMod, FileSize: 4, ContentHash: hash,
	}}
	seeded := []*types.Message{
		{ID: "parent-msg", SessionID: "parent", Role: "assistant", CreatedAt: at, Artifacts: art},
		{ID: "fork-msg", SessionID: "fork-1", Role: "assistant", CreatedAt: at, Artifacts: art},
	}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(seeded).Error)
	require.NoError(t, insertMessageArtifacts(db, seeded))

	require.NoError(t, repo.RecordRestoredArtifactMtime(ctx, "fork-1", "/workspace/output/report.pptx", newMod, hash))

	parent, err := repo.GetMessage(ctx, "parent", "parent-msg")
	require.NoError(t, err)
	child, err := repo.GetMessage(ctx, "fork-1", "fork-msg")
	require.NoError(t, err)
	require.True(t, parent.Artifacts[0].ModTime.Equal(oldMod), "parent artifact mtime must stay put")
	require.True(t, child.Artifacts[0].ModTime.Equal(newMod), "fork artifact mtime should follow the restored sandbox")
}

func messageIDs(messages []*types.Message) []string {
	ids := make([]string, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, m.ID)
	}
	return ids
}

// Optional PostgreSQL runs use an isolated transactional schema, never existing
// deployment tables, even if a test DSN points at a nonempty database.
func newMessageHistoryDB(t *testing.T, backend string) *gorm.DB {
	t.Helper()
	dialect := sqlite.Open(":memory:")
	if backend == "postgres" {
		dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN for PostgreSQL history paging")
		}
		dialect = postgres.Open(dsn)
	}
	db, err := gorm.Open(dialect, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	if backend == "postgres" {
		db = db.Begin()
		require.NoError(t, db.Error)
		t.Cleanup(func() { require.NoError(t, db.Rollback().Error) })
		schema := fmt.Sprintf("message_history_%d", time.Now().UnixNano())
		require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
		require.NoError(t, db.Exec("SET LOCAL search_path TO "+schema).Error)
	}
	require.NoError(t, db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}))
	return db
}

func TestListMessageHistoryUsesRoleAndIDCursorAcrossBackends(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			for index, sizes := range [][]int{{1}, {2}, {1, 2, 1, 3}} {
				t.Run(fmt.Sprint(sizes), func(t *testing.T) {
					db := newMessageHistoryDB(t, backend)
					repo := NewMessageRepository(db)
					ctx := context.Background()
					at := time.Date(2026, 12, 3, 1, 2, 3, 123456789, time.FixedZone("fixture", 8*3600))
					sessionID := fmt.Sprintf("history-%d", index)
					for _, row := range []struct{ id, role string }{
						{"a-assistant", "assistant"},
						{"z-user", "user"},
						{"a-user", "user"},
						{"z-system", "system"},
						{"z-assistant", "assistant"},
					} {
						seedMessage(t, db, row.id, sessionID, row.role, at)
					}
					seedMessage(t, db, "earlier", sessionID, "user", at.Add(-time.Second))
					seedMessage(t, db, "excluded-at-filter", sessionID, "assistant", at.Add(time.Second))
					seedMessage(t, db, "foreign", "other-session", "user", at)
					cutoff := at.Add(time.Second)
					beforeTime := &cutoff
					var cursor *types.MessageHistoryCursor
					ids := []string{}
					for pageIndex := 0; pageIndex < 20; pageIndex++ {
						page, more, err := repo.ListMessageHistory(ctx, sessionID, cursor, beforeTime,
							sizes[pageIndex%len(sizes)])
						require.NoError(t, err)
						ids = append(messageIDs(page), ids...)
						if pageIndex == 0 {
							require.True(t, more)
							require.NoError(t, repo.DeleteMessage(ctx, sessionID, page[0].ID))
						}
						if !more {
							break
						}
						oldest := page[0]
						key := types.MessageHistoryCursor{
							At:   oldest.CreatedAt,
							Rank: types.MessageHistoryRoleRank(oldest.Role), ID: oldest.ID,
						}
						// PostgreSQL may round precision/store UTC; the DB-returned key
						// is authoritative, never the original insert timestamp.
						raw, err := json.Marshal(key)
						require.NoError(t, err)
						cursor = &types.MessageHistoryCursor{}
						require.NoError(t, json.Unmarshal(raw, cursor))
						require.True(t, key.At.Equal(cursor.At))
						_, oldOffset := key.At.Zone()
						_, newOffset := cursor.At.Zone()
						require.Equal(t, oldOffset, newOffset)
						beforeTime = nil
					}
					require.Equal(t, []string{
						"earlier", "a-user", "z-user", "a-assistant", "z-assistant", "z-system",
					}, ids)
					zero := time.Time{}
					empty, more, err := repo.ListMessageHistory(ctx, sessionID, nil, &zero, 2)
					require.NoError(t, err)
					require.NotNil(t, empty)
					require.Empty(t, empty)
					require.False(t, more)
				})
			}
		})
	}
}

func TestListMessageHistoryLoadsArtifactsOnlyForReturnedRows(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	at := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	seedMessage(t, db, "lookahead", "history", "assistant", at)
	seedMessage(t, db, "selected", "history", "assistant", at.Add(time.Second))
	var artifactIDs []string
	err := db.Callback().Query().After("gorm:query").Register("test:history-artifact-ids", func(tx *gorm.DB) {
		if tx.Statement.Table == "message_artifacts" {
			for _, value := range tx.Statement.Vars {
				artifactIDs = append(artifactIDs, fmt.Sprint(value))
			}
		}
	})
	require.NoError(t, err)
	page, more, err := repo.ListMessageHistory(context.Background(), "history", nil, nil, 1)
	require.NoError(t, err)
	require.True(t, more)
	require.Equal(t, []string{"selected"}, messageIDs(page))
	require.Contains(t, artifactIDs, "selected")
	require.NotContains(t, artifactIDs, "lookahead")
}
