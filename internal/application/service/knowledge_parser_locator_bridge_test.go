package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type locatorBridgeReader struct {
	interfaces.DocumentReader
	result *types.ReadResult
	reads  int
}

func (r *locatorBridgeReader) Read(context.Context, *types.ReadRequest) (*types.ReadResult, error) {
	r.reads++
	return r.result, nil
}

type locatorBridgeTenant struct {
	dispatchActualTenant
	tenant *types.Tenant
}

func (r locatorBridgeTenant) GetTenantByID(context.Context, uint64) (*types.Tenant, error) {
	return r.tenant, nil
}

// Exercise the actual task entry, remote-reader handoff, semantic normalization,
// chunk policy selection and final persistence. Supplying locators directly to
// processChunks would miss both the omitted handoff and the raw-offset bug.
func TestProcessDocumentParserSourceLocatorBridge(t *testing.T) {
	for _, mode := range []string{"preserved", "mixed-flat", "mixed-parent-child", "legacy", "no-blocks"} {
		t.Run(mode, func(t *testing.T) {
			first, second := "ID: 甲🙂\r\n金额: 00123\r\n", "第二行: 乙🚀\r\n百分比: 12.50%\r\n"
			if mode == "mixed-parent-child" {
				// Short segments deliberately omit redundant parents. Exceed the
				// child target to exercise actual persisted parent context too.
				second = strings.Repeat(second, 60)
			}
			n, end := utf8.RuneCountInString(first), utf8.RuneCountInString(first+second)
			result := preserveResult([]string{first, second})
			result.SourceBlocks = []types.SourceBlock{
				{Start: 0, End: n, Locator: types.SourceLocator{
					Type: types.SourceLocatorSheet, Sheet: "明细", RowStart: 3, RowEnd: 3,
					Mapping: "exact", SourceID: "physical-row-3",
				}},
				{Start: n, End: end, Locator: types.SourceLocator{
					Type: types.SourceLocatorSheet, Sheet: "明细", RowStart: 5, RowEnd: 5,
					Mapping: "exact", SourceID: "physical-row-5",
				}},
			}
			if mode == "mixed-flat" || mode == "mixed-parent-child" {
				result.ParsedSegments = []types.ParserDefinedSegment{
					{
						Seq: 0, Start: 0, End: n,
						ChunkingPolicy: types.ChunkingPolicyPreserveParserChunks,
						ParsedChunks:   []types.ParserChunkSpan{{Seq: 0, Start: 0, End: n}},
					},
					{Seq: 1, Start: n, End: end, ChunkingPolicy: types.ChunkingPolicyDefault},
				}
			}
			if mode == "legacy" {
				// No rewrite: legacy evidence must not be upgraded by the handoff.
				result = preserveResult([]string{"ID: 甲🙂\n金额: 00123\n", "第二行: 乙🚀\n百分比: 12.50%\n"})
				result.SourceBlocks = []types.SourceBlock{{
					Start: 0, End: utf8.RuneCountInString(result.MarkdownContent),
					Locator: types.SourceLocator{
						Type: types.SourceLocatorSheet, Sheet: "明细", RowStart: 3, RowEnd: 5,
					},
				}}
			}
			if mode == "no-blocks" {
				result.SourceBlocks = nil
			}
			reader := &locatorBridgeReader{result: result}
			model, storage := &evaluationScopeEmbedder{}, &evaluationScopeRepository{}
			engine := retriever.NewKVHybridRetrieveEngine(storage, types.PostgresRetrieverEngineType)
			tenant := &types.Tenant{ID: 1, RetrieverEngines: types.RetrieverEngines{
				Engines: []types.RetrieverEngineParams{
					{
						RetrieverEngineType: types.PostgresRetrieverEngineType,
						RetrieverType:       types.KeywordsRetrieverType,
					},
				},
			}}
			knowledge := &types.Knowledge{
				ID: "doc", TenantID: 1, KnowledgeBaseID: "kb", FileHash: "original-file-hash",
				FileName: "rows.md", FileType: "md", FilePath: "stored/rows.md",
				ParseStatus: types.ParseStatusPending,
			}
			no := false
			overrides := &types.KnowledgeProcessOverrides{SummaryEnabled: &no}
			require.NoError(t, knowledge.SetProcessOverrides(overrides))
			kb := &types.KnowledgeBase{
				ID: "kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
				EmbeddingModelID: "model",
				IndexingStrategy: types.IndexingStrategy{KeywordEnabled: true},
				ChunkingConfig: types.ChunkingConfig{
					ChunkSize: 1024, ParserSemanticChunkMaxChars: 7500,
					EnableParentChild: mode == "mixed-parent-child",
					ParentChunkSize:   1024, ChildChunkSize: 512,
					ParserEngineRules: []types.ParserEngineRule{
						{FileTypes: []string{"md"}, Engine: "locator-fixture"},
					},
				},
			}
			chunks := &evaluationScopeChunks{}
			svc := &knowledgeService{
				repo: &parentChildKnowledgeRepo{knowledge: knowledge}, chunkRepo: chunks,
				modelService:   parentChildModelService{embedder: model},
				retrieveEngine: evaluationScopeRegistry{parentChildRetrieveRegistry{engine: engine}},
				ownership:      evaluationScopeOwnership{}, graphEngine: parentChildGraphRepo{},
				task:          parentChildTaskEnqueuer{},
				tenantRepo:    locatorBridgeTenant{tenant: tenant},
				tenantService: &stubTenantServiceForModelDelete{},
				kbService:     dispatchActualKB{kb: kb}, fileSvc: &dispatchActualFile{},
				documentReader: reader,
			}
			body, err := json.Marshal(types.DocumentProcessPayload{
				TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: "doc",
				FileName: knowledge.FileName, FileType: knowledge.FileType,
				FilePath: knowledge.FilePath,
			})
			require.NoError(t, err)
			task := asynq.NewTask(types.TypeDocumentProcess, body)
			require.NoError(t, svc.ProcessDocument(context.Background(), task))
			require.Equal(t, 1, reader.reads)
			// The normal pipeline enqueues post-processing; this fixture does not
			// consume that separate task or claim whole-document completion.
			require.Equal(t, types.ParseStatusProcessing, knowledge.ParseStatus)
			require.Zero(t, model.calls.Load())
			require.NotEmpty(t, chunks.created)
			parents := 0
			for _, saved := range chunks.created {
				if saved.ChunkType == types.ChunkTypeParentText {
					parents++
				}
				if mode == "no-blocks" {
					require.Empty(t, saved.SourceLocators)
					continue
				}
				require.Len(t, saved.SourceLocators, 1, "each semantic row retains its own source")
				loc := saved.SourceLocators[0]
				require.Equal(t, "original-file-hash", loc.SourceHash)
				require.Equal(t, "明细", loc.Sheet)
				if mode == "legacy" {
					require.Empty(t, loc.Mapping)
					continue
				}
				require.Equal(t, "exact", loc.Mapping)
				require.False(t, loc.Partial)
				if loc.RowStart == 3 {
					require.Equal(t, "physical-row-3", loc.SourceID)
					require.Contains(t, loc.Quote, "00123")
				} else {
					require.Equal(t, 5, loc.RowStart)
					require.Equal(t, "physical-row-5", loc.SourceID)
					require.Contains(t, loc.Quote, "12.50%")
				}
				require.Equal(t, loc.RowStart, loc.RowEnd)
			}
			if mode == "mixed-parent-child" {
				require.Positive(t, parents)
			}
		})
	}
}
