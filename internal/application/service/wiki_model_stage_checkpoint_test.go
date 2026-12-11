//go:build anydoc && personal_exact_live

package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestWikiModelStagePostgresSurvivesIncompleteMapAndRedisLoss(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	pages := &wikiPageService{repo: repository.NewWikiPageRepository(f.DB)}
	begin := func() context.Context {
		ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), pages.repo, "public-two")
		require.NoError(t, err)
		ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
		ctx, _ = repository.StartWikiInputTrace(ctx, "public-two-doc")
		return physicalcall.WithSourceRecovery(ctx, strings.Repeat("a", 64), "public-two-doc", strings.Repeat("b", 64))
	}
	server := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	models := &wikiCheckpointModels{model: &types.Model{ID: "capture", TenantID: 1, Name: "checkpoint-model", UpdatedAt: time.Now().UTC()}}
	newService := func() *wikiIngestService {
		return &wikiIngestService{redisClient: rc, modelService: models, wikiService: pages}
	}
	model := &wikiCheckpointChat{templateCaptureChatModel: templateCaptureChatModel{response: `{"merges":{}}`}}
	data := map[string]string{"Candidates": "current source and verified candidate metadata"}
	first, err := newService().generateWithTemplate(begin(), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, 1, model.calls)
	var saved int64
	require.NoError(t, f.DB.Model(&types.TaskPendingOp{}).Where("scope='wiki_source_map_checkpoint'").Count(&saved).Error)
	require.EqualValues(t, 1, saved, "save the individual stage before the remaining Map stages can exhaust their budget")
	server.FlushAll()
	second, err := newService().generateWithTemplate(begin(), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, 1, model.calls, "worker replacement and Redis loss must not repeat a paid stage")
	ctx := begin()
	checkpoint := newService().wikiModelCheckpoint(ctx, "capture", "wiki_deduplication", "revocation-test")
	require.NotNil(t, checkpoint)
	require.NoError(t, saveDurableWikiModelStage(ctx, checkpoint, wikiTemplateResult{Content: first, FinishReason: "stop"}))
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET parse_status='failed' WHERE id='public-two-doc'").Error)
	_, found, err := loadDurableWikiModelStage(ctx, checkpoint)
	require.NoError(t, err)
	require.False(t, found, "durability cannot bypass a changed source's current authority")
}

func TestWikiDedupStageCheckpointRejectsMalformedAndTruncatedResults(t *testing.T) {
	for _, content := range []string{`{}`, `{"merges":null}`, `{"merges":[]}`, `{"merges":`} {
		require.False(t, validWikiModelCheckpoint("wiki_deduplication", wikiTemplateResult{Content: content, FinishReason: "stop"}))
	}
	require.True(t, validWikiModelCheckpoint("wiki_deduplication", wikiTemplateResult{Content: `{"merges":{}}`, FinishReason: "stop"}))
	require.False(t, validWikiModelCheckpoint("wiki_deduplication", wikiTemplateResult{Content: `{"merges":{}}`, FinishReason: "length"}))
}
