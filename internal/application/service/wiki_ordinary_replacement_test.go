package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiInputTracePostgresReplacementDoesNotConsumeRetiringVersion(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "true")
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	t.Setenv("KNOWHUB_GITLAB_LIVE_AUTHORIZATION", "false")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	db := f.DB
	ds := &types.DataSource{
		ID: "replacement-source", TenantID: 1, KnowledgeBaseID: "public-two",
		Type: "gitlab", Status: "active", LegacyAccessState: "unmanaged", Config: types.JSON(`{}`),
	}
	require.NoError(t, db.Create(ds).Error)
	const oldID, nextID, external = "public-two-doc", "replacement-doc", "project:branch:file"
	oldMeta, err := json.Marshal(map[string]string{"datasource_id": ds.ID, "external_id": external})
	require.NoError(t, err)
	require.NoError(t, db.Exec("UPDATE knowledges SET channel='gitlab',metadata=?::jsonb WHERE id=?",
		string(oldMeta), oldID).Error)
	repo := repository.NewWikiPageRepository(db)
	before, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	oldTrace, _ := repository.StartWikiInputTrace(before, oldID)
	page := &types.WikiPage{
		ID: "prior-version-page", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/prior-version", Title: "Prior", Content: "Synthetic previous-version fact",
		Status: "published", PageType: "concept", Version: 1, SourceRefs: types.StringArray{oldID},
	}
	require.NoError(t, repo.Create(oldTrace, page))
	var oldSeal repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", page.ID).Take(&oldSeal).Error)
	addWikiSelectionDocument(t, db, nextID, "gitlab", "finalizing", "enabled")
	metadata, err := json.Marshal(map[string]string{
		"datasource_id": ds.ID,
		"external_id":   "ordinary-candidate:" + nextID, "sink_external_id": external,
		"sink_protocol": "ordinary-v1", "sink_previous_id": oldID,
	})
	require.NoError(t, err)
	require.NoError(t, db.Exec("UPDATE knowledges SET metadata=?::jsonb,file_hash='new-content',"+
		"file_path='synthetic/next' WHERE id=?", string(metadata), nextID).Error)
	intent := types.KnowledgeDispatch{
		PayloadVersion: 1, SourceID: ds.ID,
		ExternalID: "ordinary-candidate:" + nextID, AttemptID: "exact-attempt", Revision: "new-content",
		Task: types.DocumentProcessPayload{
			TenantID: 1, KnowledgeBaseID: "public-two", KnowledgeID: nextID,
			FilePath: "synthetic/next", DispatchID: "document-" + nextID, Attempt: 1,
		},
	}
	payload, err := json.Marshal(intent)
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.TaskPendingOp{
		TenantID: 1, Scope: types.KnowledgeDispatchScope,
		ScopeID: nextID, TaskType: types.TypeDocumentProcess, DedupKey: intent.Task.DispatchID,
		Op: "completed", Payload: payload,
	}).Error)
	receipt := &types.OrdinarySinkReceipt{
		TenantID: 1, KnowledgeBaseID: "public-two", DataSourceID: ds.ID,
		ExternalID: external, KnowledgeID: nextID, PreviousID: oldID,
	}
	payload, err = json.Marshal(receipt)
	require.NoError(t, err)
	keyInput, err := json.Marshal([]string{"1", "public-two", ds.ID, external})
	require.NoError(t, err)
	owner := &types.TaskPendingOp{
		TenantID: 1, Scope: "ordinary_sink", ScopeID: ds.ID,
		TaskType: "source_accept", DedupKey: uuid.NewSHA1(uuid.NameSpaceURL, keyInput).String(),
		Op: "accepted", Payload: payload,
	}
	require.NoError(t, db.Create(owner).Error)
	ctx, selected, err := repository.BeginWikiDocumentRefreshGeneration(
		context.Background(), repo, "public-two", nextID,
	)
	require.NoError(t, err)
	require.True(t, selected.Eligible[nextID])
	require.False(t, selected.Eligible[oldID], "the replacement must not inherit its retiring predecessor")
	require.Equal(t, "ordinary_version_superseded", selected.Skipped[oldID])
	traced, _ := repository.StartWikiInputTrace(ctx, nextID)
	nextPage := *page
	nextPage.ID, nextPage.Slug = "next-version-page", "concept/next-version"
	nextPage.SourceRefs = types.StringArray{nextID}
	nextPage.Content = "Synthetic current-version fact"
	require.NoError(t, repo.Create(traced, &nextPage))
	var seal repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", nextPage.ID).Take(&seal).Error)
	var inputs map[string]string
	require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &inputs))
	require.Contains(t, inputs, nextID)
	require.NotContains(t, inputs, oldID)
	// Prompt selection is not deletion or access revocation. The unchanged old
	// page remains readable until the real ordinary publication retires its source.
	store := repository.PersonalWikiStore{DB: db}
	pages, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{oldID})
	require.NoError(t, err)
	require.Len(t, pages, 1)
	var currentOldSeal repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", page.ID).Take(&currentOldSeal).Error)
	require.Equal(t, oldSeal, currentOldSeal)
	var currentOwner types.TaskPendingOp
	require.NoError(t, db.First(&currentOwner, owner.ID).Error)
	require.Equal(t, owner.Payload, currentOwner.Payload)
	require.Equal(t, "accepted", currentOwner.Op)
	preview, err := repository.PreviewWikiDocumentSelection(context.Background(), db, 1, "public-two")
	require.NoError(t, err)
	require.NotContains(t, preview.EligibleDocuments, oldID, "operator generation preview must agree with the worker")
	// The browser's verified reader shares source selection code, but it must
	// keep independent read authority for the still-live predecessor.
	guarded := types.EnableLegacyReadGuards(db)
	browserRepo := repository.NewWikiPageRepository(guarded)
	web := types.WithLegacyReadScope(fixture.Web("A", 1))
	browser, err := repository.BeginVerifiedWikiBrowserRead(web, browserRepo, "public-two")
	require.NoError(t, err)
	oldPage, err := browserRepo.GetBySlug(browser, "public-two", page.Slug)
	require.NoError(t, err, "generation replacement eligibility must not revoke browser reads")
	require.Equal(t, page.Content, oldPage.Content)
	require.NoError(t, types.CheckLegacyReadScope(guarded.WithContext(browser)))
	for name, sql := range map[string]string{
		"unaccepted": "UPDATE task_pending_ops SET op='pending' WHERE scope='ordinary_sink'",
		"wrong dispatch revision": "UPDATE task_pending_ops SET payload=jsonb_set(payload,'{revision}','\"wrong\"') " +
			"WHERE scope='knowledge_dispatch'",
		"missing inputs":     "DELETE FROM chunks WHERE knowledge_id='replacement-doc'",
		"disabled candidate": "UPDATE knowledges SET enable_status='disabled' WHERE id='replacement-doc'",
	} {
		t.Run(name, func(t *testing.T) {
			rollback := errors.New("fixture rollback")
			err := db.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, tx.Exec(sql).Error)
				_, selection, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(),
					repository.NewWikiPageRepository(tx), "public-two", nextID)
				require.NoError(t, err)
				require.True(t, selection.Eligible[oldID], "an unproved candidate must not retire a valid input")
				return rollback
			})
			require.ErrorIs(t, err, rollback)
		})
	}
}
