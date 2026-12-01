package live

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	sqliteindex "github.com/Tencent/WeKnora/internal/application/repository/retriever/sqlite"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	sqlitevec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type recordedModel map[string][]float32

func (recordedModel) GetDimensions() int   { return 512 }
func (recordedModel) GetModelName() string { return "bge-small-zh-v1.5" }
func (m recordedModel) GetModelID() string { return m.GetModelName() }
func (m recordedModel) Embed(_ context.Context, text string) ([]float32, error) {
	v, ok := m[text]
	if !ok {
		return nil, fmt.Errorf("missing recorded embedding for %q", text)
	}
	return v, nil
}

func (m recordedModel) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	all := make([][]float32, 0, len(texts))
	for _, s := range texts {
		v, err := m.Embed(ctx, s)
		if err != nil {
			return nil, err
		}
		all = append(all, v)
	}
	return all, nil
}

func (m recordedModel) BatchEmbedWithPool(
	ctx context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	return m.BatchEmbed(ctx, texts)
}

type models struct {
	interfaces.ModelService
	model recordedModel
}

func (m models) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return m.model, nil
}

func (m models) GetEmbeddingModelForTenant(context.Context, string, uint64) (embedding.Embedder, error) {
	return m.model, nil
}

func (m models) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	return &types.Model{ID: id, Name: m.model.GetModelName(), Type: types.ModelTypeEmbedding}, nil
}

type stores struct {
	interfaces.RetrieveEngineRegistry
	engine interfaces.RetrieveEngineService
}

func (s stores) GetOrLoadByStoreID(context.Context, uint64, string) (interfaces.RetrieveEngineService, error) {
	return s.engine, nil
}

func (s stores) GetRetrieveEngineService(types.RetrieverEngineType) (interfaces.RetrieveEngineService, error) {
	return s.engine, nil
}

func (s stores) StoreOwnedBy(_ context.Context, id string, tenant uint64) (bool, error) {
	return id == "fixture-store" && tenant == 1, nil
}

func records[T any](t *testing.T, file string) []T {
	t.Helper()
	f, err := os.Open("../" + file + ".jsonl")
	require.NoError(t, err)
	defer f.Close()
	var values []T
	rows := bufio.NewScanner(f)
	for rows.Scan() {
		var v T
		require.NoError(t, json.Unmarshal(rows.Bytes(), &v))
		values = append(values, v)
	}
	require.NoError(t, rows.Err())
	return values
}

// Run explicitly after encode.py --vectors. Ranking and retrieval use the production SQLite stack;
// the saved model outputs make the run independent of an external embedding server.
func TestWikiSearchWithSQLiteVectorIndex(t *testing.T) {
	path := os.Getenv("WEKNORA_WIKI_EVAL_VECTORS")
	if path == "" {
		t.Skip("set WEKNORA_WIKI_EVAL_VECTORS to the output of encode.py --vectors")
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var model recordedModel
	require.NoError(t, json.Unmarshal(raw, &model))
	sqlitevec.Auto()
	db, err := gorm.Open(sqlite.Open("file:wiki-live?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}, &types.WikiPage{}))
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	wikiRepo := repository.NewWikiPageRepository(db)
	engine := retriever.NewKVHybridRetrieveEngine(
		sqliteindex.NewSQLiteRetrieveEngineRepository(db), types.SQLiteRetrieverEngineType,
	)
	registry := stores{engine: engine}
	storeID := "fixture-store"
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, Name: "Handbook", Type: "document", EmbeddingModelID: model.GetModelID(),
		VectorStoreID: &storeID, WikiConfig: &types.WikiConfig{SemanticSearch: true},
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, WikiEnabled: true},
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 1})
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleOwner)
	require.NoError(t, kbRepo.CreateKnowledgeBase(ctx, kb))
	kbService := service.NewKnowledgeBaseService(kbRepo, repository.NewKnowledgeRepository(db), chunkRepo, nil, nil,
		models{model: model}, registry, registry, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, wikiRepo)
	wiki := service.NewWikiPageService(wikiRepo, chunkRepo, kbService, nil, nil, nil)
	var infos []*types.IndexInfo
	for _, p := range records[struct{ ID, Title, Text string }](t, "pages") {
		doc := &types.Knowledge{
			ID: "doc-" + p.ID, TenantID: 1, KnowledgeBaseID: kb.ID, Type: "manual",
			Title: p.Title, ParseStatus: types.ParseStatusCompleted,
		}
		require.NoError(t, db.Create(doc).Error)
		text := p.Title + "\n" + p.Text
		c := &types.Chunk{
			ID: "chunk-" + p.ID, TenantID: 1, KnowledgeBaseID: kb.ID, KnowledgeID: doc.ID,
			Content: text, ChunkType: types.ChunkTypeText, IsEnabled: true,
			IndexStatus: "ready", Status: int(types.ChunkStatusIndexed),
		}
		require.NoError(t, db.Create(c).Error)
		page := &types.WikiPage{
			ID: p.ID, TenantID: 1, KnowledgeBaseID: kb.ID, Slug: "guide/" + p.ID, Title: p.Title,
			Content: p.Text, PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
			ChunkRefs: types.StringArray{c.ID}, SourceRefs: types.StringArray{doc.ID},
		}
		require.NoError(t, db.Create(page).Error)
		infos = append(infos, &types.IndexInfo{
			Content: text, SourceID: c.ID, SourceType: types.ChunkSourceType, ChunkID: c.ID,
			KnowledgeID: doc.ID, KnowledgeBaseID: kb.ID, KnowledgeType: kb.Type, IsEnabled: true,
		})
	}
	require.NoError(t, engine.BatchIndex(ctx, model, infos, []types.RetrieverType{types.VectorRetrieverType}))
	link := regexp.MustCompile(`<link>\[\[guide/([^|]+)\|`)
	type metrics struct {
		n, top1, top3 int
		reciprocal    float64
	}
	results := map[string]*metrics{}
	for _, q := range records[struct{ Query, Target, Group string }](t, "queries") {
		for _, hybrid := range []bool{false, true} {
			scopes := []tools.WikiScope{{KnowledgeBaseID: kb.ID, SemanticSearch: hybrid}}
			tool := tools.NewWikiSearchTool(wiki, nil, scopes, nil)
			args, _ := json.Marshal(map[string]any{"query": q.Query, "limit": 3})
			out, err := tool.Execute(ctx, args)
			require.NoError(t, err)
			require.True(t, out.Success, out.Error)
			require.NotContains(t, out.Data, "semantic_fallback_kbs")
			var ids []string
			for _, m := range link.FindAllStringSubmatch(out.Output, -1) {
				ids = append(ids, m[1])
			}
			rank := slices.Index(ids, q.Target) + 1
			mode := "lexical"
			if hybrid {
				mode = "hybrid"
			}
			key := q.Group + "/" + mode
			if results[key] == nil {
				results[key] = &metrics{}
			}
			r := results[key]
			r.n++
			if rank == 1 {
				r.top1++
			}
			if rank > 0 {
				r.top3++
				r.reciprocal += 1 / float64(rank)
			}
			t.Logf("%s %s rank=%d hits=%v", mode, q.Query, rank, ids)
			if q.Group != "paraphrase" {
				require.Equal(t, 1, rank, q.Query)
			}
		}
	}
	for _, group := range []string{"exact", "identifier", "paraphrase"} {
		for _, mode := range []string{"lexical", "hybrid"} {
			m := results[group+"/"+mode]
			t.Logf("%s/%s recall@1=%d/%d recall@3=%d/%d MRR@3=%.3f",
				group, mode, m.top1, m.n, m.top3, m.n, m.reciprocal/float64(m.n))
		}
	}
	require.Greater(t, results["paraphrase/hybrid"].top3, results["paraphrase/lexical"].top3)
	t.Run("derived Wiki page without a document", func(t *testing.T) {
		const query = "垫的钱"
		// Use the query's recorded vector for this fixture so its derived chunk ranks first.
		const content = "derived page body"
		model[content] = model[query]
		page := &types.WikiPage{
			ID: "manual-only", TenantID: 1, KnowledgeBaseID: kb.ID, Slug: "guide/manual-only",
			Title: "手工维护的指引", Content: content,
			PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
		}
		require.NoError(t, db.Create(page).Error)
		chunk := &types.Chunk{
			ID: "derived-live", TenantID: 1, KnowledgeBaseID: kb.ID, KnowledgeID: "synthetic-scope",
			Content: content, ChunkType: types.ChunkTypeWikiPage, IsEnabled: true, IndexStatus: "ready",
			Status: int(types.ChunkStatusIndexed), Metadata: types.JSON(`{"wiki_page_id":"manual-only"}`),
		}
		require.NoError(t, db.Create(chunk).Error)
		index := &types.IndexInfo{
			Content: content, SourceID: chunk.ID, SourceType: types.ChunkSourceType,
			ChunkID: chunk.ID, KnowledgeID: chunk.KnowledgeID,
			KnowledgeBaseID: kb.ID, KnowledgeType: kb.Type, IsEnabled: true,
		}
		require.NoError(t, engine.BatchIndex(ctx, model, []*types.IndexInfo{index},
			[]types.RetrieverType{types.VectorRetrieverType}))
		scopes := []tools.WikiScope{{KnowledgeBaseID: kb.ID, SemanticSearch: true}}
		tool := tools.NewWikiSearchTool(wiki, nil, scopes, nil)
		search := func() string {
			t.Helper()
			args, err := json.Marshal(map[string]any{"query": query, "limit": 1})
			require.NoError(t, err)
			result, err := tool.Execute(ctx, args)
			require.NoError(t, err)
			require.True(t, result.Success, result.Error)
			require.NotContains(t, result.Data, "semantic_fallback_kbs")
			return result.Output
		}
		require.Contains(t, search(), "[[guide/manual-only|")
		require.NoError(t, db.Model(page).Update("slug", "guide/renamed").Error)
		require.Contains(t, search(), "[[guide/renamed|")
		require.NoError(t, db.Model(chunk).Update("index_status", "processing").Error)
		require.NotContains(t, search(), "[[guide/renamed|")
		require.NoError(t, db.Model(chunk).Update("index_status", "ready").Error)
		require.NoError(t, db.Model(page).Update("status", types.WikiPageStatusArchived).Error)
		require.NotContains(t, search(), "[[guide/renamed|")
	})
}
