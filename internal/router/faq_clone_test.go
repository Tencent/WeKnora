//go:build sqlite_fts5

package router

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	sqliteRepo "github.com/Tencent/WeKnora/internal/application/repository/retriever/sqlite"
	"github.com/Tencent/WeKnora/internal/application/service"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	sqlitevec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Only model inference is local to the test. The SQLite hybrid index writes
// both FTS5 and four-dimensional sqlite-vec rows through the production code.
type (
	faqCloneModels   struct{ interfaces.ModelService }
	faqCloneEmbedder struct{}
)

func (faqCloneModels) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return faqCloneEmbedder{}, nil
}
func (faqCloneEmbedder) GetModelID() string   { return "embed-4d" }
func (faqCloneEmbedder) GetModelName() string { return "embed-4d" }
func (faqCloneEmbedder) GetDimensions() int   { return 4 }
func (faqCloneEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	h := sha256.Sum256([]byte(text))
	return []float32{float32(h[0]), float32(h[1]), float32(h[2]), float32(h[3])}, nil
}

func (e faqCloneEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		v, err := e.Embed(ctx, text)
		if err != nil {
			return nil, err
		}
		vectors[i] = v
	}
	return vectors, nil
}

func (e faqCloneEmbedder) BatchEmbedWithPool(
	ctx context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

func newLiteFAQCloneHarness(t *testing.T) *liteTransferHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.KnowledgeBase{},
		&types.Knowledge{},
		&types.Chunk{},
		&types.KnowledgeTag{},
		&types.KnowledgeTagRelation{},
	))

	tenant := &types.Tenant{ID: 7, Name: "lite-workspace"}
	tenant.RetrieverEngines.Engines = []types.RetrieverEngineParams{
		{RetrieverType: types.VectorRetrieverType, RetrieverEngineType: types.SQLiteRetrieverEngineType},
		{RetrieverType: types.KeywordsRetrieverType, RetrieverEngineType: types.SQLiteRetrieverEngineType},
	}
	require.NoError(t, db.Create(tenant).Error)
	models := faqCloneModels{}
	registry := retriever.NewRetrieveEngineRegistry(nil, nil)
	hybrid := retriever.NewKVHybridRetrieveEngine(
		sqliteRepo.NewSQLiteRetrieveEngineRepository(db), types.SQLiteRetrieverEngineType,
	)
	require.NoError(t, registry.Register(hybrid))

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	kbRepository := repository.NewKnowledgeBaseRepository(db)
	kgRepository := repository.NewKnowledgeRepository(db)
	chunkRepository := repository.NewChunkRepository(db)
	tagRepository := repository.NewKnowledgeTagRepository(db)
	tenantRepository := repository.NewTenantRepository(db)
	localFiles := filesvc.NewLocalFileService(t.TempDir(), "")

	syncExec := NewSyncTaskExecutor()
	t.Cleanup(func() { syncExec.StopWithin(2 * time.Second) })
	kbService := service.NewKnowledgeBaseService(
		kbRepository, kgRepository, chunkRepository,
		nil, nil, models, registry, nil,
		tenantRepository, localFiles, nil, nil,
		syncExec, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	chunkSvc := service.NewChunkService(
		chunkRepository, kgRepository, kbRepository, models, registry, nil, syncExec, nil,
	)
	tagSvc, err := service.NewKnowledgeTagService(
		kbService, tagRepository, kgRepository, chunkRepository, registry,
		nil, models, syncExec, nil, tenantRepository, nil,
	)
	require.NoError(t, err)
	// Lite / Desktop mode: redisClient is nil, tasks execute via SyncTaskExecutor.
	kgService, err := service.NewKnowledgeService(
		cfg, kgRepository, nil, kbService, tenantRepository, nil,
		chunkSvc, chunkRepository, tagRepository, tagSvc,
		localFiles, nil, nil, models, syncExec, nil, nil, registry, nil,
		nil, // redisClient == nil
		nil, nil, nil, nil, nil, nil, nil,
	)
	require.NoError(t, err)

	syncExec.RegisterHandler(types.TypeKBClone, kgService.ProcessKBClone)

	kbHandler := handler.NewKnowledgeBaseHandler(
		cfg, kbService, kgService, nil, nil, syncExec, nil, nil, localFiles, nil, nil,
	)
	kgHandler := handler.NewKnowledgeHandler(
		cfg, kgService, kbService, nil, nil, chunkSvc, nil, nil, syncExec, nil, nil,
	)

	r := gin.New()
	r.Use(middleware.Recovery(), middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := types.WithCaller(
			c.Request.Context(),
			types.Caller{TenantID: tenant.ID, UserID: "user-1", Role: types.TenantRoleAdmin},
		)
		ctx = types.WithExecutionTenant(ctx, tenant.ID)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
		c.Set(types.TenantIDContextKey.String(), tenant.ID)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})

	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, nil, nil, kbService, kgService, chunkSvc, nil, nil)
	v1 := r.Group("/api/v1")
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)

	RegisterFAQRoutes(v1, handler.NewFAQHandler(kgService, kbService), guards)
	return &liteTransferHarness{engine: r, db: db, files: localFiles, tenant: tenant}
}

const faqCloneRoot = "/api/v1/knowledge-bases/"

func faqCloneRequest[T types.FAQEntry | types.KBCloneProgress](
	t *testing.T, h *liteTransferHarness, method, path, body string,
) T {
	t.Helper()
	w := h.doJSON(t, method, faqCloneRoot+path, body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response struct {
		Success bool
		Data    T
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.True(t, response.Success, w.Body.String())
	return response.Data
}

func runFAQClone(t *testing.T, h *liteTransferHarness, target string) types.KBCloneProgress {
	t.Helper()
	req := map[string]string{"source_id": "src"}
	if target != "" {
		req["target_id"] = target
	}
	start := faqCloneRequest[types.KBCloneProgress](t, h, http.MethodPost, "copy", string(mustMarshalJSON(t, req)))
	require.NotEmpty(t, start.TaskID)
	require.NotEmpty(t, start.TargetID)
	if target != "" {
		require.Equal(t, target, start.TargetID)
	}
	var result struct {
		Success bool
		Data    types.KBCloneProgress
	}
	require.Eventually(t, func() bool {
		w := h.doJSON(t, http.MethodGet, faqCloneRoot+"copy/progress/"+start.TaskID, "")
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Success {
			return false
		}
		return result.Data.Status == types.KBCloneStatusCompleted || result.Data.Status == types.KBCloneStatusFailed
	}, 5*time.Second, 10*time.Millisecond)
	p := result.Data
	require.Equal(t, start.TaskID, p.TaskID)
	require.Equal(t, start.TargetID, p.TargetID)
	require.Equal(t, types.KBCloneStatusCompleted, p.Status, p.Error)
	require.Equal(t, 100, p.Progress)
	require.Empty(t, p.Error)
	require.Equal(t, p.Total, p.Processed)
	require.Equal(t, p.Total == 0, p.Message == "FAQ knowledge base is already in sync")
	return p
}

type faqCloneReadback struct {
	entry    types.FAQEntry
	hash     string
	indexIDs []int64
}

// These HTTP cases use distinct standard questions. Resolve the current seq_id
// from the active row on each read, since a replacement gets a new ID.
func readFAQClone(
	t *testing.T, h *liteTransferHarness, kb string, cfg *types.FAQConfig, count int,
) map[string]faqCloneReadback {
	t.Helper()
	var chunks []types.Chunk
	require.NoError(t, h.db.Where(
		"tenant_id = ? AND knowledge_base_id = ? AND chunk_type = ?", h.tenant.ID, kb, types.ChunkTypeFAQ,
	).Find(&chunks).Error)
	require.Len(t, chunks, count)
	out := make(map[string]faqCloneReadback, count)
	for _, c := range chunks {
		require.Equal(t, int(types.ChunkStatusIndexed), c.Status)
		var meta types.FAQChunkMetadata
		require.NoError(t, json.Unmarshal(c.Metadata, &meta))
		e := faqCloneRequest[types.FAQEntry](t, h, http.MethodGet, fmt.Sprintf("%s/faq/entries/%d", kb, c.SeqID), "")
		require.Equal(t, c.ID, e.ChunkID)
		require.Equal(t, meta.StandardQuestion, e.StandardQuestion)
		require.Equal(t, meta.Answers, e.Answers)
		require.Equal(t, types.NormalizeAnswerStrategy(meta.AnswerStrategy), e.AnswerStrategy)
		require.Equal(t, c.Flags.HasFlag(types.ChunkFlagRecommended), e.IsRecommended)
		require.Equal(t, c.IsEnabled, e.IsEnabled)
		require.NotContains(t, out, e.StandardQuestion)
		got := faqCloneReadback{entry: e, hash: c.ContentHash}
		var idx []struct {
			ID                       int64
			SourceID, Content, TagID string
			IsEnabled                bool
			Dimension                int
		}
		require.NoError(t, h.db.Raw(`SELECT e.id,e.source_id,e.content,e.tag_id,e.is_enabled,e.dimension
 FROM lite_embeddings e
            JOIN lite_embeddings_fts f ON f.rowid=e.id JOIN vec_embeddings_4 v ON v.rowid=e.id
            WHERE e.knowledge_base_id=? AND e.chunk_id=? ORDER BY e.source_id`, kb, c.ID).Scan(&idx).Error)
		questions := append([]string{meta.StandardQuestion}, meta.SimilarQuestions...)
		if cfg.QuestionIndexMode == types.FAQQuestionIndexModeCombined {
			questions = []string{strings.Join(questions, "\n")}
		}
		require.Len(t, idx, len(questions))
		for i, q := range questions {
			sourceID := c.ID
			if i > 0 {
				sourceID += fmt.Sprintf("-%d", i-1)
			}
			if cfg.IndexMode == types.FAQIndexModeQuestionAnswer {
				q += "\n" + strings.Join(meta.Answers, "\n")
			}
			require.Equal(t, sourceID, idx[i].SourceID)
			require.Equal(t, q, idx[i].Content)
			require.Equal(t, c.TagID, idx[i].TagID)
			require.Equal(t, c.IsEnabled, idx[i].IsEnabled)
			require.Equal(t, 4, idx[i].Dimension)
			got.indexIDs = append(got.indexIDs, idx[i].ID)
		}
		out[e.StandardQuestion] = got
	}
	return out
}

func TestLiteKBCloneFAQIncremental(t *testing.T) {
	sqlitevec.Auto()
	one, two := []string{"Email,Phone"}, []string{"Email", "Phone"}
	t.Run("separate question and answer", func(t *testing.T) {
		// Seed both versions through create. The separate-mode editor uses
		// different similar-question source IDs than a full index build.
		h := newLiteFAQCloneHarness(t)
		cfg := &types.FAQConfig{
			IndexMode: types.FAQIndexModeQuestionAnswer, QuestionIndexMode: types.FAQQuestionIndexModeSeparate,
		}
		for _, id := range []string{"src", "dst"} {
			kb := &types.KnowledgeBase{
				ID: id, TenantID: h.tenant.ID, CreatorID: "user-1", Name: id,
				Type: types.KnowledgeBaseTypeFAQ, EmbeddingModelID: "embed-4d", FAQConfig: cfg,
			}
			require.NoError(t, h.db.Create(kb).Error)
			input := types.FAQEntryPayload{
				StandardQuestion: "contact", SimilarQuestions: []string{"reach us"}, Answers: one,
			}
			if id == "src" {
				input.Answers = two
			}
			faqCloneRequest[types.FAQEntry](t, h, http.MethodPost, id+"/faq/entry", string(mustMarshalJSON(t, input)))
			require.Equal(t, input.Answers, readFAQClone(t, h, id, cfg, 1)["contact"].entry.Answers)
		}
		require.Equal(t, 2, runFAQClone(t, h, "dst").Total)
		dst := readFAQClone(t, h, "dst", cfg, 1)["contact"]
		require.Equal(t, two, dst.entry.Answers)
		require.Equal(t, 0, runFAQClone(t, h, "dst").Total)
		require.Equal(t, dst, readFAQClone(t, h, "dst", cfg, 1)["contact"])
		checkFAQCloneIndexCount(t, h, 4)
	})
	type change struct {
		q                       string
		before, after           []string
		legacy, disable, random bool
		replace                 bool
	}
	split := change{q: "contact", before: one, after: two, replace: true}
	office := change{q: "Office?", before: []string{"9-5"}, after: []string{"10-6"}, legacy: true, replace: true}
	status := change{q: "Support", before: two, after: two, random: true}
	reorder := change{q: "Other", before: two, after: []string{"Phone", "Email"}}
	for _, tc := range []struct {
		name    string
		changes []change
		ops     int
	}{
		{"unchanged", []change{{q: "contact", before: one, after: one}}, 0},
		{"split", []change{split}, 2},
		{"merge", []change{{q: "contact", before: two, after: one, replace: true}}, 2},
		{"boundary", []change{{
			q: "contact", before: []string{"Email,Phone", "Web"},
			after: []string{"Email", "Phone,Web"}, replace: true,
		}}, 2},
		{"old hash", []change{{q: "Contact?", before: one, after: one, legacy: true}}, 0},
		{"old hash split", []change{{q: "Contact?", before: one, after: two, legacy: true, replace: true}}, 2},
		{"with status", []change{{
			q: "contact", before: one, after: two, disable: true, random: true, replace: true,
		}}, 2},
		{"question only", []change{split}, 2},
		{"separate question only", []change{split}, 2},
		{"mixed", []change{split, office}, 4},
		{"mixed with status and reorder", []change{split, office, status, reorder}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLiteFAQCloneHarness(t)
			cfg := &types.FAQConfig{
				IndexMode:         types.FAQIndexModeQuestionAnswer,
				QuestionIndexMode: types.FAQQuestionIndexModeCombined,
			}
			if tc.name == "question only" {
				cfg.IndexMode = types.FAQIndexModeQuestionOnly
			}
			if tc.name == "separate question only" {
				cfg.IndexMode = types.FAQIndexModeQuestionOnly
				cfg.QuestionIndexMode = types.FAQQuestionIndexModeSeparate
			}
			kb := &types.KnowledgeBase{
				ID: "src", TenantID: h.tenant.ID, CreatorID: "user-1", Name: "Source",
				Type: types.KnowledgeBaseTypeFAQ, EmbeddingModelID: "embed-4d", FAQConfig: cfg,
			}
			require.NoError(t, h.db.Create(kb).Error)
			for _, c := range tc.changes {
				input := types.FAQEntryPayload{StandardQuestion: c.q, Answers: c.before}
				if cfg.QuestionIndexMode == types.FAQQuestionIndexModeSeparate {
					input.SimilarQuestions = []string{"reach us"}
				}
				e := faqCloneRequest[types.FAQEntry](
					t, h, http.MethodPost, "src/faq/entry", string(mustMarshalJSON(t, input)),
				)
				require.Equal(t, c.before, e.Answers)
				if c.legacy {
					// v0.3.3 trimmed the question but retained its case and punctuation.
					hash := fmt.Sprintf("%x", sha256.Sum256([]byte(c.q+"|||"+c.before[0])))
					res := h.db.Model(&types.Chunk{}).Where("id = ?", e.ChunkID).Update("content_hash", hash)
					require.NoError(t, res.Error)
					require.EqualValues(t, 1, res.RowsAffected)
				}
			}
			n := len(tc.changes)
			first := runFAQClone(t, h, "")
			require.Equal(t, n, first.Total)
			src := readFAQClone(t, h, "src", cfg, n)
			before := readFAQClone(t, h, first.TargetID, cfg, n)
			for _, c := range tc.changes {
				e := src[c.q].entry
				require.Equal(t, c.before, before[c.q].entry.Answers)
				require.Equal(t, src[c.q].hash, before[c.q].hash)
				if c.random {
					e.AnswerStrategy = types.AnswerStrategyRandom
				}
				if c.disable {
					e.IsEnabled = false
					e.IsRecommended = false
				}
				input := types.FAQEntryPayload{
					StandardQuestion: c.q, SimilarQuestions: e.SimilarQuestions, Answers: c.after, TagID: e.TagID,
					AnswerStrategy: &e.AnswerStrategy, IsEnabled: &e.IsEnabled, IsRecommended: &e.IsRecommended,
				}
				path := fmt.Sprintf("src/faq/entries/%d", e.ID)
				updated := faqCloneRequest[types.FAQEntry](
					t, h, http.MethodPut, path, string(mustMarshalJSON(t, input)),
				)
				require.Equal(t, c.after, updated.Answers)
				require.Equal(t, e.IsRecommended, updated.IsRecommended)
				require.Equal(t, e.IsEnabled, updated.IsEnabled)
				require.Equal(t, e.AnswerStrategy, updated.AnswerStrategy)
			}
			src = readFAQClone(t, h, "src", cfg, n)
			for _, want := range []int{tc.ops, 0} {
				p := runFAQClone(t, h, first.TargetID)
				dst := readFAQClone(t, h, first.TargetID, cfg, n)
				for _, c := range tc.changes {
					s, d, old := src[c.q], dst[c.q], before[c.q]
					require.Equal(t, c.after, s.entry.Answers)
					require.Equal(t, s.entry.TagName, d.entry.TagName)
					require.Equal(t, s.entry.AnswerStrategy, d.entry.AnswerStrategy)
					require.Equal(t, s.entry.IsEnabled, d.entry.IsEnabled)
					require.Equal(t, s.entry.IsRecommended, d.entry.IsRecommended)
					if c.legacy && want == tc.ops {
						require.NotEqual(t, s.hash, old.hash)
					}
					if c.replace && want != 0 {
						require.Equal(t, c.after, d.entry.Answers)
						require.Equal(t, s.hash, d.hash)
						require.NotEqual(t, old.entry.ChunkID, d.entry.ChunkID)
					} else {
						require.Equal(t, old.entry.Answers, d.entry.Answers)
						require.Equal(t, old.hash, d.hash)
						require.Equal(t, old.entry.ChunkID, d.entry.ChunkID)
						require.Equal(t, old.indexIDs, d.indexIDs)
					}
				}
				require.Equal(t, want, p.Total)
				before = dst
				var rows int
				for _, entries := range []map[string]faqCloneReadback{src, dst} {
					for _, e := range entries {
						rows += len(e.indexIDs)
					}
				}
				checkFAQCloneIndexCount(t, h, rows)
			}
		})
	}
}

func checkFAQCloneIndexCount(t *testing.T, h *liteTransferHarness, rows int) {
	t.Helper()
	for _, table := range []string{"lite_embeddings", "lite_embeddings_fts", "vec_embeddings_4"} {
		var actual int64
		require.NoError(t, h.db.Table(table).Count(&actual).Error)
		require.EqualValues(t, rows, actual, "orphaned rows in %s", table)
	}
}
