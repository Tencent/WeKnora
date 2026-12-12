package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiDocumentRefreshDoesNotAdmitHistoricalWork(t *testing.T) {
	for _, active := range []string{"", "public-two-doc"} {
		t.Run("active="+active, func(t *testing.T) {
			f := prepareWikiSelectionFixture(t)
			db := types.EnableLegacyReadGuards(f.DB)
			repo := repository.NewWikiPageRepository(db)
			addWikiSelectionDocument(t, db, "historical-other", "web", "completed", "enabled")
			addWikiSelectionDocument(t, db, "parked", "web", "completed", "enabled")
			old := &types.WikiPage{
				ID: "historical", TenantID: 1, KnowledgeBaseID: "public-two",
				Slug: "concept/historical", Content: "UNPROVED_TEXT_MUST_STAY_OUT_OF_PROMPTS",
				Status: "published", PageType: "concept", Version: 3,
				SourceRefs: types.StringArray{"historical-other"},
			}
			require.NoError(t, db.Create(old).Error)
			var originalPage types.WikiPage
			require.NoError(t, db.First(&originalPage, "id=?", old.ID).Error)
			ops := []types.TaskPendingOp{
				{
					TenantID: 1, Scope: "knowledge_base", ScopeID: "public-two",
					TaskType: "wiki:ingest", Op: "ingest", DedupKey: "public-two-doc", FailCount: 1,
					Payload: json.RawMessage(`{"op":"ingest","knowledge_id":"public-two-doc","attempt":1}`),
				},
				{
					TenantID: 1, Scope: "wiki_skipped_ops", ScopeID: "public-two",
					TaskType: "wiki:ingest", Op: "ingest", DedupKey: "parked", FailCount: 2,
					Payload: json.RawMessage(`{"op":"ingest","knowledge_id":"parked","attempt":7}`),
				},
				{
					TenantID: 1, Scope: "wiki_waiting_finalize", ScopeID: "public-two",
					TaskType: "wiki:finalize", Op: "finalize", DedupKey: "waiting", FailCount: 2,
					Payload: json.RawMessage(`{"knowledge_base_id":"public-two"}`),
				},
			}
			require.NoError(t, db.Create(&ops).Error)
			// Compare the database representation, including JSONB normalization.
			require.NoError(t, db.Where("task_type IN ?", []string{"wiki:ingest", "wiki:finalize"}).
				Order("id").Find(&ops).Error)
			inputs := []string{}
			if active != "" {
				inputs = append(inputs, active)
			}
			for range 2 {
				work, _, err := repository.BeginWikiDocumentRefreshGeneration(
					context.Background(), repo, "public-two", inputs...,
				)
				require.NoError(t, err)
				_, err = repo.GetBySlug(work, "public-two", old.Slug)
				require.ErrorIs(t, err, repository.ErrWikiPageNotFound)
			}
			var pending []types.TaskPendingOp
			require.NoError(t, db.Where("task_type IN ?", []string{"wiki:ingest", "wiki:finalize"}).
				Order("id").Find(&pending).Error)
			require.Equal(t, ops, pending, "discovery must neither enqueue sources nor release parked work")
			var retained types.WikiPage
			require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
			require.Equal(t, originalPage, retained, "the ordinary path preserves the exact historical page")

			// Explicit isolation still owns source recovery and restores original
			// operation identities; the ordinary safety change must not disable it.
			_, _, err := repository.BeginWikiDocumentGeneration(context.Background(), repo, "public-two")
			require.NoError(t, err)
			var seeded int64
			require.NoError(t, db.Model(&types.TaskPendingOp{}).
				Where("scope='knowledge_base' AND dedup_key='historical-other' AND task_type='wiki:ingest'").
				Count(&seeded).Error)
			require.EqualValues(t, 1, seeded)
			for _, original := range ops[1:] {
				var restored types.TaskPendingOp
				require.NoError(t, db.First(&restored, original.ID).Error)
				require.Equal(t, "knowledge_base", restored.Scope)
				require.Equal(t, original.FailCount, restored.FailCount)
				require.JSONEq(t, string(original.Payload), string(restored.Payload))
			}
		})
	}
}
