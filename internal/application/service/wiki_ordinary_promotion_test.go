package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiInputTracePostgresOrdinaryPromotionKeepsExactInputs(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	t.Setenv("KNOWHUB_GITLAB_LIVE_AUTHORIZATION", "false")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	db := f.DB
	ds := &types.DataSource{
		ID: "ordinary-source", TenantID: 1, KnowledgeBaseID: "public-two",
		Type: "gitlab", Status: "active", LegacyAccessState: "unmanaged", Config: types.JSON(`{}`),
	}
	require.NoError(t, db.Create(ds).Error)
	const id = "public-two-doc"
	metadata := map[string]string{
		"datasource_id": ds.ID, "external_id": "ordinary-candidate:" + id,
		"sink_external_id": "project:branch:file", "sink_protocol": "ordinary-v1", "sink_previous_id": "",
	}
	raw, err := json.Marshal(metadata)
	require.NoError(t, err)
	require.NoError(t, db.Exec("UPDATE knowledges SET channel='gitlab',file_hash='exact-content',"+
		"file_path='synthetic/file',metadata=?::jsonb WHERE id=?", string(raw), id).Error)
	intent := types.KnowledgeDispatch{
		PayloadVersion: 1, SourceID: ds.ID,
		ExternalID: metadata["external_id"], AttemptID: "immutable-attempt", Revision: "exact-content",
		Task: types.DocumentProcessPayload{
			TenantID: 1, KnowledgeBaseID: "public-two", KnowledgeID: id,
			FilePath: "synthetic/file", DispatchID: "document-" + id, Attempt: 1,
		},
	}
	encoded, err := json.Marshal(intent)
	require.NoError(t, err)
	dispatch := &types.TaskPendingOp{
		TenantID: 1, Scope: types.KnowledgeDispatchScope, ScopeID: id,
		TaskType: types.TypeDocumentProcess, DedupKey: intent.Task.DispatchID, Op: "completed", Payload: encoded,
	}
	require.NoError(t, db.Create(dispatch).Error)
	receipt := &types.OrdinarySinkReceipt{
		TenantID: 1, KnowledgeBaseID: "public-two", DataSourceID: ds.ID,
		ExternalID: metadata["sink_external_id"], KnowledgeID: id,
	}
	encoded, err = json.Marshal(receipt)
	require.NoError(t, err)
	keyInput, err := json.Marshal([]string{"1", "public-two", ds.ID, receipt.ExternalID})
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.TaskPendingOp{
		TenantID: 1, Scope: "ordinary_sink", ScopeID: ds.ID,
		TaskType: "source_accept", DedupKey: uuid.NewSHA1(uuid.NameSpaceURL, keyInput).String(),
		Op: "accepted", Payload: encoded,
	}).Error)
	pageRepo := repository.NewWikiPageRepository(db)
	begin := func(database *gorm.DB) (context.Context, error) {
		ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(),
			repository.NewWikiPageRepository(database), "public-two")
		return ctx, err
	}
	before, err := begin(db)
	require.NoError(t, err)
	oldEpoch, oldInputs, ok := repository.WikiPhysicalSourceFingerprints(before, []string{id})
	require.True(t, ok)
	traced, _ := repository.StartWikiInputTrace(before, id)
	page := &types.WikiPage{
		ID: "promotion-page", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/promotion", Title: "Synthetic", Content: "Exact synthetic supported fact",
		Status: "published", PageType: "concept", Version: 1, SourceRefs: types.StringArray{id},
	}
	require.NoError(t, pageRepo.Create(traced, page))
	var sealBefore repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", page.ID).Take(&sealBefore).Error)
	sink := repository.NewKnowledgeRepository(db).(interfaces.OrdinarySinkRepository)
	require.NoError(t, sink.PromoteOrdinarySink(context.Background(), receipt))
	after, err := begin(db)
	require.NoError(t, err)
	newEpoch, newInputs, ok := repository.WikiPhysicalSourceFingerprints(after, []string{id})
	require.True(t, ok)
	require.NotEqual(t, oldEpoch, newEpoch, "live lifecycle fencing must still observe publication")
	require.NotEqual(t, oldInputs, newInputs, "preserve existing canonical post-publication digests")
	store := repository.PersonalWikiStore{DB: db}
	pages, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{id})
	require.NoError(t, err)
	require.Len(t, pages, 1, "the original seal must verify without any re-signing")
	require.NoError(t, store.RevalidatePages(context.Background(), 1, "public-two", []string{id}, pages))
	var sealAfter repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", page.ID).Take(&sealAfter).Error)
	require.Equal(t, sealBefore, sealAfter)
	// A post-publication seal keeps the existing formal digest. Compatibility
	// with the candidate seal must not invalidate already published proofs.
	postContext, _ := repository.StartWikiInputTrace(after, id)
	postPage := *page
	postPage.ID, postPage.Slug = "post-promotion-page", "concept/post-promotion"
	require.NoError(t, pageRepo.Create(postContext, &postPage))
	currentPages, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{id})
	require.NoError(t, err)
	require.Len(t, currentPages, 2)
	for name, mutation := range map[string]string{
		"actual content": "UPDATE chunks SET content=content || ' changed' WHERE knowledge_id='public-two-doc'",
		"file revision":  "UPDATE knowledges SET file_hash='changed' WHERE id='public-two-doc'",
		"metadata": "UPDATE knowledges SET metadata=metadata || '{\"commit_sha\":\"changed\"}' " +
			"WHERE id='public-two-doc'",
		"missing dispatch": "DELETE FROM task_pending_ops WHERE scope='knowledge_dispatch' " +
			"AND scope_id='public-two-doc'",
		"wrong dispatch source": "UPDATE task_pending_ops SET payload=jsonb_set(payload,'{source_id}','\"wrong\"') " +
			"WHERE scope='knowledge_dispatch' AND scope_id='public-two-doc'",
		"wrong dispatch tenant": "UPDATE task_pending_ops SET payload=jsonb_set(payload,'{task,tenant_id}','99') " +
			"WHERE scope='knowledge_dispatch' AND scope_id='public-two-doc'",
		"wrong dispatch path": "UPDATE task_pending_ops " +
			"SET payload=jsonb_set(payload,'{task,file_path}','\"wrong\"') " +
			"WHERE scope='knowledge_dispatch' AND scope_id='public-two-doc'",
		"revoked connector": "UPDATE data_sources SET legacy_access_state='revoked' WHERE id='ordinary-source'",
		"deleted source":    "UPDATE knowledges SET deleted_at=now() WHERE id='public-two-doc'",
	} {
		t.Run(name, func(t *testing.T) {
			rollback := errors.New("fixture rollback")
			err := db.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, tx.Exec(mutation).Error)
				_, readErr := repository.NewWikiPageRepository(tx).GetBySlug(after, "public-two", page.Slug)
				require.Error(t, readErr, "a reused generation proof must recheck the dispatch witness too")
				denied := repository.PersonalWikiStore{DB: tx}
				require.Error(t, denied.RevalidatePages(context.Background(), 1, "public-two", []string{id}, pages))
				return rollback
			})
			require.ErrorIs(t, err, rollback)
		})
	}
}
