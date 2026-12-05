package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/testutil/feishulegacy"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// The provider boundary is a deterministic fixture. Dataset admission, passage
// creation, stored chunk metadata, completion CAS and run receipts use real SQL.
type evaluationOriginSQLSession struct {
	interfaces.SessionService
	db    *gorm.DB
	calls atomic.Int32
}

func (s *evaluationOriginSQLSession) KnowledgeQAByEvent(
	ctx context.Context, cm *types.ChatManage, _ []types.EventType,
) error {
	s.calls.Add(1)
	var chunks []*types.Chunk
	if err := s.db.WithContext(ctx).Order("chunk_index").Find(&chunks).Error; err != nil {
		return err
	}
	for _, chunk := range chunks {
		cm.SearchResult = append(cm.SearchResult, &types.SearchResult{
			ID: chunk.ID, KnowledgeBaseID: chunk.KnowledgeBaseID, KnowledgeID: chunk.KnowledgeID,
			Content: chunk.Content, ChunkIndex: chunk.ChunkIndex, ChunkMetadata: chunk.Metadata,
		})
	}
	return nil
}

func TestEvaluationOriginActualCorpusAndRestartReceipts(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			driver := sqlite.Open(filepath.Join(t.TempDir(), "origins.db"))
			migrationDir := "sqlite"
			if dialect == "postgres" {
				driver = postgres.Open(feishulegacy.PrivateDSN(t))
				migrationDir = "versioned"
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
			require.NoError(t, db.AutoMigrate(
				&types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}, &types.EvaluationDatasetVersion{},
			))
			raw, err := os.ReadFile("../../../migrations/" + migrationDir + "/003057_evaluation_runs.up.sql")
			require.NoError(t, err)
			require.NoError(t, db.Exec(string(raw)).Error)
			db, err = types.EnableEvaluationCorpusGuards(db)
			require.NoError(t, err)
			ctx := types.WithEvaluationCorpusAccess(types.WithExecutionTenant(t.Context(), 1), 1, "origin-kb")
			tenant := &types.Tenant{ID: 1, RetrieverEngines: types.RetrieverEngines{
				Engines: []types.RetrieverEngineParams{{
					RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.KeywordsRetrieverType,
				}},
			}}
			ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
			kb := &types.KnowledgeBase{
				ID: "origin-kb", TenantID: 1, Type: "evaluation", IsTemporary: true,
				EmbeddingModelID: "fixture-model", IndexingStrategy: types.IndexingStrategy{KeywordEnabled: true},
			}
			require.NoError(t, db.Create(kb).Error)
			bundle := datasetLibraryBundle()
			bundle.Corpus[0].Text += "\n```html\n<script>example()</script>\n<iframe>example</iframe>\n```"
			bundle.Corpus[0].ContentSHA256 = evaluationTextSHA(bundle.Corpus[0].Text)
			bundle.Questions[0].Modes = []string{"bm25"}
			library := NewDatasetService(db).(*DatasetService)
			version, err := library.ImportDatasetVersion(ctx, "origin-contract", bundle)
			require.NoError(t, err)
			reference := "jsonl:origin-contract:" + version.Version
			config := interfaces.EvaluationRunConfig{DatasetID: reference, Mode: "bm25", TopK: 5}
			store := runs.New(db)
			row, err := store.Create(ctx, 1, "origin-contract", config, 1, 2)
			require.NoError(t, err)
			row, err = store.Claim(ctx, 1, row.ID)
			require.NoError(t, err)
			row.KBID = kb.ID
			require.NoError(t, store.Update(ctx, 1, row.ID, row.Owner, map[string]any{"kb_id": kb.ID}))
			binding := &evaluationRunBinding{row: row, config: config}
			ctx = context.WithValue(ctx, evaluationRunKey{}, binding)
			model := &evaluationScopeEmbedder{}
			storage := &evaluationScopeRepository{}
			engine := retriever.NewKVHybridRetrieveEngine(storage, types.PostgresRetrieverEngineType)
			knowledge := &knowledgeService{
				repo: repository.NewKnowledgeRepository(db), chunkRepo: repository.NewChunkRepository(db),
				kbService: evaluationPostprocessKB{kb: kb}, modelService: parentChildModelService{embedder: model},
				retrieveEngine: evaluationScopeRegistry{parentChildRetrieveRegistry{engine: engine}},
				ownership:      evaluationScopeOwnership{}, graphEngine: parentChildGraphRepo{},
				tenantRepo: parentChildTenantRepo{},
			}
			for _, unscoped := range []context.Context{
				types.WithExecutionTenant(t.Context(), 1),
				types.WithExecutionTenant(ctx, 2),
				types.WithEvaluationCorpusAccess(types.WithExecutionTenant(t.Context(), 1), 1, "other-kb"),
			} {
				_, createErr := knowledge.CreateKnowledgeFromPassageSync(
					unscoped, kb.ID, []string{bundle.Corpus[0].Text}, "")
				require.Error(t, createErr, "ordinary, foreign-tenant and wrong-KB paths retain their validation")
			}
			for _, invalid := range []string{"record\x00field", string([]byte{0xff})} {
				_, createErr := knowledge.CreateKnowledgeFromPassageSync(ctx, kb.ID, []string{invalid}, "")
				require.Error(t, createErr, "isolated corpus still rejects invalid UTF-8 and control bytes")
			}
			session := &evaluationOriginSQLSession{db: db}
			detail := &types.EvaluationDetail{
				Task: &types.EvaluationTask{ID: row.ID, TenantID: 1, DatasetID: reference}, Params: &types.ChatManage{},
			}
			service := &EvaluationService{
				runStore: store, dataset: library, knowledgeService: knowledge, sessionService: session,
				evaluationMemoryStorage: newEvaluationMemoryStorage(),
			}
			service.evaluationMemoryStorage.register(detail)
			require.NoError(t, service.EvalDataset(ctx, detail, kb.ID))
			items, err := store.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Len(t, items, 2)
			var receipt struct {
				KnowledgeID string                          `json:"knowledge_id"`
				Manifest    *types.EvaluationCorpusManifest `json:"origin_manifest"`
			}
			require.NoError(t, json.Unmarshal([]byte(items[0].OutcomeJSON), &receipt))
			require.NotNil(t, receipt.Manifest)
			require.Len(t, receipt.Manifest.Entries, len(bundle.Corpus), "include the complete distractor corpus")
			for i, entry := range receipt.Manifest.Entries {
				require.Equal(t, bundle.Corpus[i].ID, entry.Origin.PassageID)
				require.Equal(t, bundle.Corpus[i].Source, entry.Origin.Source)
				require.Equal(t, version.Version, entry.Origin.DatasetVersion)
				require.Equal(t, bundle.Corpus[i].ContentSHA256, entry.Origin.OriginalSHA256)
				require.NotEqual(t, bundle.Corpus[i].ID, entry.ChunkID)
			}
			var observed evaluationObservation
			require.NoError(t, json.Unmarshal([]byte(items[1].OutcomeJSON), &observed))
			require.Len(t, observed.SearchOrigins, 2)
			for _, origin := range observed.SearchOrigins {
				require.Equal(t, "verified_stored_chunk", origin.Status)
				require.NotNil(t, origin.EntryIndex)
			}
			require.NotContains(t, items[1].OutcomeJSON, `"evaluation_origin"`,
				"do not duplicate source manifests per hit")
			require.Len(t, storage.rows, 2)
			require.Zero(t, model.calls.Load())
			require.EqualValues(t, 1, session.calls.Load())

			// Recreate all transient evaluation state against the persisted rows.
			restart := func() error {
				persisted, getErr := store.Get(ctx, 1, row.ID)
				if getErr != nil {
					return getErr
				}
				restored := decodeEvaluationSnapshot(persisted.SnapshotJSON)
				require.NotNil(t, restored)
				fresh := &EvaluationService{
					runStore: runs.New(db), dataset: NewDatasetService(db), knowledgeService: knowledge,
					sessionService: session, evaluationMemoryStorage: newEvaluationMemoryStorage(),
				}
				fresh.evaluationMemoryStorage.register(restored)
				freshBinding := &evaluationRunBinding{row: persisted, config: config}
				freshCtx := context.WithValue(ctx, evaluationRunKey{}, freshBinding)
				return fresh.EvalDataset(freshCtx, restored, kb.ID)
			}
			require.NoError(t, restart())
			require.Len(t, storage.rows, 2, "restart cannot rebuild a confirmed corpus")
			require.EqualValues(t, 1, session.calls.Load(), "restart cannot repeat the confirmed pipeline")
			require.Zero(t, model.calls.Load())
			indexRow := db.Model(&runs.Item{}).Where("tenant_id=? AND run_id=? AND item_index=-1", 1, row.ID)
			require.NoError(t, indexRow.Update("state", "running").Error)
			require.ErrorIs(t, restart(), runs.ErrUnknown, "unconfirmed indexing cannot be replayed")
			require.NoError(t, indexRow.Update("state", "completed").Error)
			receipt.Manifest.RunID = "foreign-run"
			wrong, err := json.Marshal(receipt)
			require.NoError(t, err)
			require.NoError(t, indexRow.Update("outcome_json", string(wrong)).Error)
			require.ErrorContains(t, restart(), "scope differs", "corrupt origins cannot trigger automatic rebuilding")
			legacy, err := json.Marshal(map[string]string{"knowledge_id": receipt.KnowledgeID})
			require.NoError(t, err)
			require.NoError(t, indexRow.Update("outcome_json", string(legacy)).Error)
			require.NoError(t, restart(), "old confirmed receipts remain usable without invented provenance")
			require.Len(t, storage.rows, 2)
			require.EqualValues(t, 1, session.calls.Load())
			require.Zero(t, model.calls.Load())
		})
	}
}
