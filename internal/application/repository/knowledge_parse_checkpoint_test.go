package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPreparedParseScopeAndCleanup(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}, &types.Chunk{}, &types.Tenant{}))
			ctx := context.Background()
			id := seedFinalizerKnowledge(t, db)
			seedFinalizerSpan(t, db, id, 1)
			repo := NewKnowledgeRepository(db)
			require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", id).
				Updates(map[string]any{
					"file_hash": "fixture-hash", "file_path": "fixture.txt",
					"file_type": "txt", "file_name": "fixture.txt",
				}).Error)
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			first := repo.(PreparedParseStore)
			second := NewKnowledgeRepository(db).(PreparedParseStore)
			body := json.RawMessage(`{"MarkdownContent":"synthetic text"}`)
			require.NoError(t, first.SavePreparedParse(ctx, doc, 1, "config-a", body))
			got, err := second.LoadPreparedParse(ctx, doc, 1, "config-a")
			require.NoError(t, err)
			require.JSONEq(t, string(body), string(got))
			for _, wrong := range []struct {
				k       types.Knowledge
				attempt int
				key     string
			}{
				{*doc, 2, "config-a"},
				{*doc, 1, "config-b"},
				{func() types.Knowledge { v := *doc; v.TenantID++; return v }(), 1, "config-a"},
				{func() types.Knowledge { v := *doc; v.FileHash = "new-source"; return v }(), 1, "config-a"},
			} {
				got, err = second.LoadPreparedParse(ctx, &wrong.k, wrong.attempt, wrong.key)
				require.NoError(t, err)
				require.Empty(t, got)
			}
			require.NoError(t, second.SavePreparedParse(ctx, doc, 1, "config-b",
				json.RawMessage(`{"MarkdownContent":"different"}`)))
			got, err = second.LoadPreparedParse(ctx, doc, 1, "config-a")
			require.NoError(t, err)
			require.JSONEq(t, string(body), string(got))
			var count int64
			require.NoError(t, db.Model(&types.Chunk{}).Where("knowledge_id = ?", id).Count(&count).Error)
			require.Zero(t, count, "prepared text is not retrievable content")
			now := time.Now().UTC()
			require.NoError(t, preparedParseRows(db, doc).
				Update("enqueued_at", now.Add(-preparedParseLifetime-time.Minute)).Error)
			got, err = first.LoadPreparedParse(ctx, doc, 1, "config-a")
			require.NoError(t, err)
			require.Empty(t, got, "expired input is never read")
			require.NoError(t, ReapPreparedParses(ctx, db, now))
			require.NoError(t, preparedParseRows(db, doc).Count(&count).Error)
			require.Zero(t, count)
			require.NoError(t, first.SavePreparedParse(ctx, doc, 1, "config-a", body))
			// Another attempt supersedes the old checkpoint. A late worker
			// cannot read it or publish prepared input into the newer run.
			seedFinalizerSpan(t, db, id, 2)
			got, err = first.LoadPreparedParse(ctx, doc, 1, "config-a")
			require.NoError(t, err)
			require.Empty(t, got)
			require.NoError(t, first.SavePreparedParse(ctx, doc, 1, "config-a", body))
			require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", id).
				Update("parse_status", types.ParseStatusCancelled).Error)
			require.NoError(t, ReapPreparedParses(ctx, db, time.Now()))
			require.NoError(t, preparedParseRows(db, doc).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}
