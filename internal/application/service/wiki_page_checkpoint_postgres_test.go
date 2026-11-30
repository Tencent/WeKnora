package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type checkpointModelMetadata struct {
	interfaces.ModelService
	model *types.Model
}

func (m *checkpointModelMetadata) GetModelByID(context.Context, string) (*types.Model, error) {
	copy := *m.model
	return &copy, nil
}

type checkpointProviderChat struct {
	client   *http.Client
	endpoint string
}

func (c *checkpointProviderChat) GetModelName() string { return "synthetic-checkpoint" }
func (c *checkpointProviderChat) GetModelID() string   { return "checkpoint-model" }
func (c *checkpointProviderChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, fmt.Errorf("unused synthetic stream")
}

func (c *checkpointProviderChat) Chat(ctx context.Context, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
	raw, err := json.Marshal([]any{messages, opts})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var result types.ChatResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func wikiCheckpointFixture(t *testing.T) *fixture.Fixture {
	t.Helper()
	dsn := os.Getenv("WIKI_HISTORY_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("REQUIRE_WIKI_CHECKPOINT_POSTGRES") == "1" {
			t.Fatal("synthetic PostgreSQL required")
		}
		t.Skip("synthetic Wiki checkpoint PostgreSQL not configured")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Equal(t, "/physical_call_test", u.Path)
	t.Setenv("KNOWHUB_WIKI_PHYSICAL_CALLS", "1")
	t.Setenv("KNOWHUB_WIKI_PAGE_RECOVERY", "1")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	return f
}

func checkpointTestComposition(db *gorm.DB, server *httptest.Server) (*wikiIngestService, chat.Chat) {
	model := &types.Model{ID: "checkpoint-model", TenantID: 1, Name: "synthetic-checkpoint", Source: types.ModelSourceRemote, Type: types.ModelTypeKnowledgeQA, Parameters: types.ModelParameters{BaseURL: server.URL, APIKey: "synthetic-only"}}
	pages := &wikiPageService{repo: repository.NewWikiPageRepository(db)}
	metadata := &checkpointModelMetadata{model: model}
	inner := &checkpointProviderChat{client: &http.Client{Transport: physicalcall.Transport{Base: server.Client().Transport}}, endpoint: server.URL}
	recording := &usageRecordingChat{inner: inner, modelID: model.ID, modelFingerprint: physicalModelFingerprint(model), physicalRecorder: repository.NewPhysicalModelRecorder(db)}
	guarded := &legacyGuardedChat{inner: recording, gate: repository.NewModelRepository(db).(legacyModelInputGate), tenant: 1}
	svc := &wikiIngestService{wikiService: pages, knowledgeSvc: &knowledgeService{repo: repository.NewKnowledgeRepository(db)}, chunkRepo: repository.NewChunkRepository(db), modelService: metadata}
	return svc, guarded
}

func checkpointSourceContext(t *testing.T, repo interfaces.WikiPageRepository) context.Context {
	t.Helper()
	ctx, err := repository.BeginWikiMCPGeneration(fixture.Web("A", 1), repo, "public-two")
	require.NoError(t, err)
	return repository.WithWikiRecoveryBatch(ctx)
}

func checkpointUpdate(slug string) SlugUpdate {
	return SlugUpdate{Slug: slug, Type: types.WikiPageTypeConcept, KnowledgeID: "public-two-doc", SourceRef: "public-two-doc", DocTitle: "Synthetic source", DocSummary: "Unchanged synthetic source summary", Language: "English", OperationID: 17, Item: extractedItem{Slug: slug, Name: "Synthetic concept", Description: "Source-backed concept", Details: "Synthetic current source facts"}}
}

func checkpointReduce(t *testing.T, svc *wikiIngestService, model chat.Chat, ctx context.Context, slug string) error {
	t.Helper()
	_, _, _, err := svc.reduceSlugUpdates(ctx, model, "public-two", slug, []SlugUpdate{checkpointUpdate(slug)}, 1, svc.newWikiBatchContext("public-two", nil), nil)
	return err
}

func TestWikiPageCheckpointPostgresPageFailureRecovery(t *testing.T) {
	f := wikiCheckpointFixture(t)
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		id := calls.Add(1)
		w.Header().Set("X-Request-ID", fmt.Sprintf("synthetic-%d", id))
		_, _ = io.WriteString(w, `{"content":"SUMMARY: Synthetic summary\n\ngenerated synthetic response","finish_reason":"stop","usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`)
	}))
	defer server.Close()
	svc, model := checkpointTestComposition(f.DB, server)
	pages := svc.wikiService.(*wikiPageService)
	ctx := checkpointSourceContext(t, pages.repo)
	slugs := []string{"concept/checkpoint-a", "concept/checkpoint-b", "concept/checkpoint-c"}
	for i, slug := range slugs {
		require.NoError(t, pages.repo.Create(ctx, &types.WikiPage{ID: fmt.Sprintf("checkpoint-page-%d", i), TenantID: 1, KnowledgeBaseID: "public-two", Slug: slug, Title: "Synthetic page", Content: "seed synthetic page", PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished, SourceRefs: types.StringArray{"public-two-doc"}, Version: 1}))
	}
	require.NoError(t, f.DB.Exec(`CREATE FUNCTION checkpoint_fail_c() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.slug='concept/checkpoint-c' AND NEW.content='generated synthetic response' THEN RAISE EXCEPTION 'synthetic page persistence failure'; END IF; RETURN NEW; END $$;
 CREATE TRIGGER checkpoint_fail_c BEFORE UPDATE ON wiki_pages FOR EACH ROW EXECUTE FUNCTION checkpoint_fail_c()`).Error)
	var wg sync.WaitGroup
	results := make(chan struct {
		slug string
		err  error
	}, 3)
	for _, slug := range slugs {
		wg.Add(1)
		go func(slug string) {
			defer wg.Done()
			results <- struct {
				slug string
				err  error
			}{slug, checkpointReduce(t, svc, model, ctx, slug)}
		}(slug)
	}
	wg.Wait()
	close(results)
	for result := range results {
		if strings.HasSuffix(result.slug, "-c") {
			require.Error(t, result.err)
		} else {
			require.NoError(t, result.err)
		}
	}
	require.EqualValues(t, 3, calls.Load(), "three pages should each issue one physical provider call")
	var pending, persisted int64
	require.NoError(t, f.DB.Table("wiki_generation_checkpoints").Where("state='persistence_pending'").Count(&pending).Error)
	require.EqualValues(t, 1, pending)
	require.NoError(t, f.DB.Table("wiki_generation_checkpoints").Where("state='persisted'").Count(&persisted).Error)
	require.EqualValues(t, 2, persisted)
	require.NoError(t, f.DB.Exec("DROP TRIGGER checkpoint_fail_c ON wiki_pages; DROP FUNCTION checkpoint_fail_c()").Error)
	// Recreate services and their recorder owner, then acquire a fresh source
	// proof. This case tests object recreation; a process-restart case is separate.
	restarted, restartedModel := checkpointTestComposition(f.DB, server)
	restartedCtx := checkpointSourceContext(t, restarted.wikiService.(*wikiPageService).repo)
	for _, slug := range slugs {
		require.NoError(t, checkpointReduce(t, restarted, restartedModel, restartedCtx, slug))
	}
	require.EqualValues(t, 3, calls.Load(), "A/B must not regenerate and C must persist the saved result without a new HTTP call")
	require.NoError(t, f.DB.Table("wiki_generation_checkpoints").Where("state='persisted'").Count(&persisted).Error)
	require.EqualValues(t, 3, persisted)
	var observed int64
	require.NoError(t, f.DB.Table("physical_model_calls").Where("persistence_status='persisted' AND metadata->>'generation_id'<>''").Count(&observed).Error)
	require.EqualValues(t, 3, observed)
}
