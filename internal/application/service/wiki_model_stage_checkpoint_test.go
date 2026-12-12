package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type wikiStageModels struct {
	interfaces.ModelService
	model *types.Model
}

func (s *wikiStageModels) GetModelByID(context.Context, string) (*types.Model, error) {
	return s.model, nil
}

type wikiStageChat struct {
	templateCaptureChatModel
	calls int
}

func (m *wikiStageChat) Chat(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	m.calls++
	return m.templateCaptureChatModel.Chat(ctx, messages, opts)
}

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
	models := &wikiStageModels{model: &types.Model{
		ID: "capture", TenantID: 1, Name: "checkpoint-model", UpdatedAt: time.Now().UTC(),
	}}
	newService := func() *wikiIngestService {
		return &wikiIngestService{redisClient: rc, modelService: models, wikiService: pages}
	}
	model := &wikiStageChat{templateCaptureChatModel: templateCaptureChatModel{response: `{"merges":{}}`}}
	data := map[string]string{"Candidates": "current source and verified candidate metadata"}
	first, err := newService().generateWithTemplate(begin(), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, 1, model.calls)
	var saved int64
	require.NoError(t, f.DB.Model(&types.TaskPendingOp{}).
		Where("scope='wiki_source_map_checkpoint'").Count(&saved).Error)
	require.EqualValues(t, 1, saved, "save the stage before the remaining Map budget is exhausted")
	server.FlushAll()
	second, err := newService().generateWithTemplate(begin(), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, 1, model.calls, "worker replacement and Redis loss must not repeat a paid stage")
	models.model.UpdatedAt = models.model.UpdatedAt.Add(time.Second)
	_, err = newService().generateWithTemplate(begin(), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, 2, model.calls, "changed resolved model configuration cannot reuse an old stage")
	data["Candidates"] = "a different verified prompt input"
	_, err = newService().generateWithTemplate(begin(), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, 3, model.calls, "changed rendered requests cannot reuse an old stage")
	ctx := begin()
	checkpoint := newService().wikiModelCheckpoint(ctx, "capture", "wiki_deduplication", "revocation-test")
	require.NotNil(t, checkpoint)
	require.NoError(t, saveDurableWikiModelStage(ctx, checkpoint,
		wikiTemplateResult{Content: first, FinishReason: "stop"}))
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET parse_status='failed' WHERE id='public-two-doc'").Error)
	_, found, err := loadDurableWikiModelStage(ctx, checkpoint)
	require.NoError(t, err)
	require.False(t, found, "durability cannot bypass a changed source's current authority")
}

func TestWikiDedupStageCheckpointRejectsMalformedAndTruncatedResults(t *testing.T) {
	for _, content := range []string{`{}`, `{"merges":null}`, `{"merges":[]}`, `{"merges":`} {
		require.False(t, validWikiModelCheckpoint("wiki_deduplication",
			wikiTemplateResult{Content: content, FinishReason: "stop"}))
	}
	require.True(t, validWikiModelCheckpoint("wiki_deduplication",
		wikiTemplateResult{Content: `{"merges":{}}`, FinishReason: "stop"}))
	require.False(t, validWikiModelCheckpoint("wiki_deduplication",
		wikiTemplateResult{Content: `{"merges":{}}`, FinishReason: "length"}))
	require.True(t, validWikiModelCheckpoint("wiki_candidate_slug",
		wikiTemplateResult{Content: `{"entities":[],"concepts":[]}`, FinishReason: "stop"}),
		"a legitimate empty extraction remains resumable")
	large := wikiTemplateResult{Content: strings.Repeat("x", wikiModelCheckpointMaxBytes+1), FinishReason: "stop"}
	require.False(t, validWikiModelCheckpoint("wiki_summary", large))
	require.True(t, validWikiModelStageResult("wiki_summary", large, (3<<20)-1024),
		"Redis's optional cache size must not reject a valid durable result")
}

func TestWikiCandidateStagePostgresReusesReorderedPreviousSlugs(t *testing.T) {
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
	models := &wikiStageModels{model: &types.Model{ID: "capture", TenantID: 1, Name: "checkpoint-model"}}
	model := &wikiStageChat{
		templateCaptureChatModel: templateCaptureChatModel{response: `{"entities":[],"concepts":[]}`},
	}
	run := func(slugs map[string]bool) {
		svc := &wikiIngestService{redisClient: rc, modelService: models, wikiService: pages}
		_, _, _, err := svc.extractCandidateSlugs(begin(), model, "public-two", "public-two-doc", "op-1",
			"A document with unchanged source inputs.", "English", slugs, &WikiBatchContext{})
		require.NoError(t, err)
	}
	run(map[string]bool{"entity/z": true, "concept/b": true, "entity/a": true})
	require.Equal(t, 1, model.calls)
	server.FlushAll()
	for i := 0; i < 32; i++ {
		run(map[string]bool{"entity/a": true, "concept/b": true, "entity/z": true})
	}
	require.Equal(t, 1, model.calls, "worker replacement and Redis loss must reuse the exact persisted candidate stage")
	run(map[string]bool{"entity/a": true, "concept/b": true, "entity/new": true})
	require.Equal(t, 2, model.calls, "a genuinely changed prior page set must not reuse the old result")
}
