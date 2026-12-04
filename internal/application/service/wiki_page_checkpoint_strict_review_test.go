package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestWikiPageCheckpointPostgresStrictReviewMetadata(t *testing.T) {
	f := wikiCheckpointFixture(t)
	f.DB = types.EnableLegacyReadGuards(f.DB)
	require.NoError(t, f.DB.Model(&types.KnowledgeBase{}).Where("id=?", "public-two").
		Update("wiki_config", &types.WikiConfig{TableProtection: "strict_cells"}).Error)
	const original = "| ID | Value |\n| --- | --- |\n| A01 | 001.20% |\n| B02 | 42 |\n"
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		response := types.ChatResponse{
			Content:      "SUMMARY: specification\n\n" + strings.Replace(original, "001.20%", "10%", 1),
			FinishReason: "stop",
			Usage:        types.TokenUsage{PromptTokens: 10, CompletionTokens: 3, TotalTokens: 13},
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Errorf("loopback response encoding: %v", err)
		}
	}))
	defer server.Close()
	svc, model := checkpointTestComposition(f.DB, server)
	pages := svc.wikiService.(*wikiPageService)
	ctx := checkpointSourceContext(t, pages.repo)
	page := &types.WikiPage{
		ID: "strict-retained", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/strict-review",
		Title: "exact specification", PageType: types.WikiPageTypeConcept,
		Status:  types.WikiPageStatusPublished,
		Content: original, SourceRefs: types.StringArray{"public-two-doc"}, Version: 1,
	}
	require.NoError(t, pages.repo.Create(ctx, page))
	err := checkpointReduce(ctx, t, svc, model, page.Slug)
	require.ErrorIs(t, err, tableguard.ErrChanged)
	require.EqualValues(t, 1, calls.Load())
	svc.recordWikiBlock(ctx, WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "public-two"}, &err)
	require.ErrorIs(t, err, asynq.SkipRetry)
	block, err := repository.ReadWikiProcessingBlock(ctx, pages.repo, "public-two")
	require.NoError(t, err)
	require.NotNil(t, block.StrictReview)
	require.Equal(t, 1, block.StrictReview.ReferenceCount)
	require.Equal(t, "retained", block.StrictReview.References[0].RetentionStatus)
	snapshot := func(table, order string) string {
		var hash string
		require.NoError(t, f.DB.Raw("SELECT md5(COALESCE(string_agg(to_jsonb(r)::text,'' ORDER BY "+
			order+"),'')) FROM "+table+" r").Scan(&hash).Error)
		return hash
	}
	beforeCheckpoint := snapshot("wiki_generation_checkpoints", "checkpoint_key")
	beforeLedger := snapshot("physical_model_calls", "physical_call_id")
	beforeWork := snapshot("task_pending_ops", "id")
	for range 2 {
		view, err := pages.ReadStrictTableReview(fixture.Web("A", 1), "public-two",
			block.CheckedAt, block.ReviewID, "")
		require.NoError(t, err)
		require.Len(t, view.Entries, 1)
		require.NotNil(t, view.Entries[0].Reference, "fresh exact source proof allows management metadata")
		require.Equal(t, page.Version, view.Entries[0].Reference.ProtectedVersion)
		require.Equal(t, page.ID, view.Entries[0].Reference.ProtectedPageID)
	}
	require.Equal(t, beforeCheckpoint, snapshot("wiki_generation_checkpoints", "checkpoint_key"))
	require.Equal(t, beforeLedger, snapshot("physical_model_calls", "physical_call_id"))
	require.Equal(t, beforeWork, snapshot("task_pending_ops", "id"))
	require.EqualValues(t, 1, calls.Load(), "management reads never regenerate or increment paid work")
	// This fixture starts with an unmanaged local source, not an existing legacy
	// resource. Bind that exact document as revoked; an UPDATE of absent rows
	// would not exercise revocation. Require the production guard to deny it.
	revoked := f.DB.Exec(`INSERT INTO feishu_legacy_resources
 (id,tenant_id,knowledge_base_id,data_source_id,external_id,knowledge_id,state)
 VALUES('strict-review-source',1,'public-two','strict-source','strict-document','public-two-doc','revoked')`)
	require.NoError(t, revoked.Error)
	require.EqualValues(t, 1, revoked.RowsAffected)
	require.ErrorIs(t, types.CheckLegacySourceRead(f.DB.WithContext(fixture.Web("A", 1)),
		"public-two-doc", "public-two"), types.ErrLegacySourceRestricted)
	view, err := pages.ReadStrictTableReview(fixture.Web("A", 1), "public-two",
		block.CheckedAt, block.ReviewID, "")
	require.NoError(t, err)
	for _, entry := range view.Entries {
		require.Nil(t, entry.Reference, "revoked sources cannot expose private candidate identities")
	}
	require.EqualValues(t, 1, calls.Load())
	require.Equal(t, beforeCheckpoint, snapshot("wiki_generation_checkpoints", "checkpoint_key"))
	var retained types.WikiPage
	require.NoError(t, f.DB.Raw("SELECT * FROM wiki_pages WHERE id=?", page.ID).Scan(&retained).Error)
	require.Equal(t, original, retained.Content)
	require.Equal(t, page.Version, retained.Version)
}
