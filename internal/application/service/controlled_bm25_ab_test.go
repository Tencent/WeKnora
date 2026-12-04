package service

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	pgretriever "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	"github.com/Tencent/WeKnora/internal/application/service/metric"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type controlledPassage struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	Source struct {
		DocumentID string `json:"document_id"`
	} `json:"source"`
}

type controlledQuestion struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Question string   `json:"question"`
	Relevant []string `json:"relevant_passage_ids"`
}

type controlledDenyHTTP struct{ attempts atomic.Int64 }

func (d *controlledDenyHTTP) RoundTrip(*http.Request) (*http.Response, error) {
	d.attempts.Add(1)
	return nil, fmt.Errorf("HTTP disabled in controlled retrieval component fixture")
}

// This fixture is compiled unchanged against two source trees. It measures the
// real keyword repository plus each version's canonical hydration, not the full
// EvaluationService, original ingestion pipeline, permissions or answer generation.
func TestControlledBM25SourceComparison(t *testing.T) {
	directory := os.Getenv("WEKNORA_CONTROLLED_BM25_INPUT")
	if directory == "" {
		t.Skip("controlled private inputs or synthetic CI fixture required")
	}
	// Never emit document/query text through the baseline's unconditional logger.
	logger.SetOutput(io.Discard)
	deny := &controlledDenyHTTP{}
	original := http.DefaultTransport
	http.DefaultTransport = deny
	t.Cleanup(func() { http.DefaultTransport = original })
	ctx := logger.WithPrivatePayload(context.Background())
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "controlled-component-fixture")
	db := syncdb.Open(t, "postgres")
	var database string
	require.NoError(t, db.Raw("SELECT current_database()").Scan(&database).Error)
	require.Equal(t, "weknora_evaluation_dataset_test", database, "refuse business database")
	// Public extensions are installed by the root-owned admission wrapper, never
	// by this fixture in an application database.
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))
	require.NoError(t, db.Exec(`CREATE TABLE embeddings (
 id bigserial PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
 source_id text NOT NULL, source_type integer NOT NULL, chunk_id text, knowledge_id text,
 knowledge_base_id text, tag_id text, content text NOT NULL, dimension integer NOT NULL,
 embedding public.halfvec, is_enabled boolean, UNIQUE(source_id,source_type))`).Error)
	var passages []controlledPassage
	readControlledJSONL(t, filepath.Join(directory, "corpus.jsonl"), &passages)
	var questions []controlledQuestion
	readControlledJSONL(t, filepath.Join(directory, "questions.jsonl"), &questions)
	require.NotEmpty(t, passages)
	require.LessOrEqual(t, len(passages), 200)
	require.NotEmpty(t, questions)
	require.LessOrEqual(t, len(questions), 20)
	seen, documents := map[string]bool{}, map[string]bool{}
	for _, passage := range passages {
		require.NotEmpty(t, passage.ID)
		require.False(t, seen[passage.ID], "retain distinct identities; reject duplicated IDs")
		seen[passage.ID] = true
		require.NotEmpty(t, passage.Text)
		document := passage.Source.DocumentID
		require.NotEmpty(t, document)
		if !documents[document] {
			documents[document] = true
			knowledge := &types.Knowledge{
				ID: document, TenantID: 1, KnowledgeBaseID: "controlled-kb", Type: "file",
				Title: passage.Title, ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			}
			require.NoError(t, db.Create(knowledge).Error)
		}
		chunk := &types.Chunk{
			ID: passage.ID, KnowledgeID: document, KnowledgeBaseID: "controlled-kb", TenantID: 1,
			Content: passage.Text, ChunkType: types.ChunkTypeText, IsEnabled: true,
		}
		require.NoError(t, db.Create(chunk).Error)
		// Deliberate shared fixture adapter: original baseline ingestion rejects
		// empty halfvec. SQL NULL here isolates query/hydration quality, and must
		// never be reported as successful baseline production ingestion.
		err := db.Exec(`INSERT INTO embeddings
 (source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,content,dimension,embedding,is_enabled)
 VALUES (?,?,?,?,?,?,0,NULL,true)`, passage.ID, types.ChunkSourceType, passage.ID,
			document, "controlled-kb", passage.Text).Error
		require.NoError(t, err)
	}
	require.NoError(t, db.Exec(`CREATE INDEX controlled_bm25 ON embeddings
 USING bm25(id,knowledge_base_id,content,knowledge_id,chunk_id)
 WITH(key_field='id',text_fields='{"content":{"tokenizer":{"type":"chinese_lindera"}}}')`).Error)
	engine := pgretriever.NewPostgresRetrieveEngineRepository(db)
	service := &knowledgeBaseService{
		kgRepo: repository.NewKnowledgeRepository(db), chunkRepo: repository.NewChunkRepository(db),
	}
	type ranked struct {
		ID         string  `json:"id"`
		DocumentID string  `json:"document_id"`
		Score      float64 `json:"score"`
	}
	type result struct {
		ID        string   `json:"id"`
		Rows      []ranked `json:"rows"`
		LatencyMS float64  `json:"latency_ms"`
	}
	var results []result
	for _, question := range questions {
		require.Equal(t, "answerable", question.Kind, "negative/permission cases need dedicated semantics")
		require.NotEmpty(t, question.Relevant)
		for _, id := range question.Relevant {
			require.True(t, seen[id], "gold evidence must exist in the fixed complete corpus")
		}
		started := time.Now()
		retrieved, err := engine.Retrieve(ctx, types.RetrieveParams{
			Query: question.Question, TopK: 20, RetrieverType: types.KeywordsRetrieverType,
			KnowledgeBaseIDs: []string{"controlled-kb"},
		})
		require.NoError(t, err)
		var candidates []*types.IndexWithScore
		for _, list := range retrieved {
			candidates = append(candidates, list.Results...)
		}
		var rows []*types.SearchResult
		// A signature-only adapter, not a copy of candidate ranking into baseline.
		switch hydrate := any(service.processSearchResults).(type) {
		case func(context.Context, []*types.IndexWithScore, bool) ([]*types.SearchResult, error):
			rows, err = hydrate(ctx, candidates, true)
		case func(context.Context, []*types.IndexWithScore, int, bool) ([]*types.SearchResult, error):
			rows, err = hydrate(ctx, candidates, 20, true)
		default:
			t.Fatal("unsupported canonical hydration signature")
		}
		require.NoError(t, err)
		item := result{ID: question.ID, LatencyMS: float64(time.Since(started).Microseconds()) / 1000}
		for _, row := range rows {
			require.True(t, seen[row.ID], "retrieval must hydrate fixed canonical source")
			item.Rows = append(item.Rows, ranked{ID: row.ID, DocumentID: row.KnowledgeID, Score: row.Score})
		}
		results = append(results, item)
	}
	require.Zero(t, deny.attempts.Load(), "no HTTP/provider dispatch is permitted")
	output := os.Getenv("WEKNORA_CONTROLLED_BM25_OUTPUT")
	require.NotEmpty(t, output)
	encoded, err := json.Marshal(map[string]any{
		"scope":             "CONTROLLED_QUERY_AND_CANONICAL_HYDRATION_COMPONENT_NOT_FULL_EVALUATION_E2E",
		"fixture_ingestion": "SHARED_SQL_NULL_ADAPTER_NOT_ORIGINAL_BASELINE_INGESTION",
		"corpus_count":      len(passages), "questions": results, "http_attempts": deny.attempts.Load(),
		"retrieval_top_k": 20, "tokenizer": "chinese_lindera", "providers_wired": false,
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(output, encoded, 0o600))
}

func readControlledJSONL[T any](t *testing.T, filename string, output *[]T) {
	t.Helper()
	file, err := os.Open(filename)
	require.NoError(t, err)
	defer func() { require.NoError(t, file.Close()) }()
	scanner := bufio.NewScanner(io.LimitReader(file, 2*1024*1024))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var row T
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &row))
		*output = append(*output, row)
	}
	require.NoError(t, scanner.Err())
}

// Invoke only the candidate-compiled scorer for BOTH sides. Reusing each
// version's own historic metric formulas would confound quality with bug fixes.
func TestControlledBM25FixedScorer(t *testing.T) {
	directory := os.Getenv("WEKNORA_CONTROLLED_BM25_SCORE_INPUT")
	if directory == "" {
		t.Skip("explicit two-source results required")
	}
	var passages []controlledPassage
	readControlledJSONL(t, filepath.Join(directory, "corpus.jsonl"), &passages)
	var questions []controlledQuestion
	readControlledJSONL(t, filepath.Join(directory, "questions.jsonl"), &questions)
	ids := map[string]int{}
	for index, passage := range passages {
		require.Zero(t, ids[passage.ID], "duplicate corpus identity")
		ids[passage.ID] = index + 1
	}
	metrics := map[string]map[string]map[string]float64{}
	for _, side := range []string{"baseline", "candidate"} {
		var result struct {
			CorpusCount int `json:"corpus_count"`
			Questions   []struct {
				ID   string `json:"id"`
				Rows []struct {
					ID string `json:"id"`
				} `json:"rows"`
			} `json:"questions"`
		}
		data, err := os.ReadFile(filepath.Join(directory, side+"-result.json"))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, &result))
		require.Equal(t, len(passages), result.CorpusCount)
		require.Len(t, result.Questions, len(questions))
		metrics[side] = map[string]map[string]float64{}
		for index, question := range questions {
			ranked := result.Questions[index]
			require.Equal(t, question.ID, ranked.ID, "same question order and identity")
			var gold, retrieved []int
			for _, id := range question.Relevant {
				require.Positive(t, ids[id])
				gold = append(gold, ids[id])
			}
			for _, row := range ranked.Rows {
				require.Positive(t, ids[row.ID])
				retrieved = append(retrieved, ids[row.ID])
			}
			input := &types.MetricInput{RetrievalGT: [][]int{gold}, RetrievalIDs: retrieved}
			values := map[string]float64{
				"mrr20": metric.NewMRRMetric().Compute(input), "map20": metric.NewMAPMetric().Compute(input),
				"ndcg10": metric.NewNDCGMetric(10).Compute(input),
			}
			for _, k := range []int{3, 10, 20} {
				input.RetrievalIDs = retrieved[:min(k, len(retrieved))]
				values[fmt.Sprintf("recall%d", k)] = metric.NewRecallMetric().Compute(input)
			}
			metrics[side][question.ID] = values
		}
	}
	output := os.Getenv("WEKNORA_CONTROLLED_BM25_SCORE_OUTPUT")
	require.NotEmpty(t, output)
	data, err := json.Marshal(metrics)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(output, data, 0o600))
}
