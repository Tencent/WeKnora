package retriever

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// The final item is beyond the first 200-input provider window. An invalid
// complete batch must be refused before any earlier window is billed or saved.
func TestEmbeddingOverflowRefusesWholeBatchBeforeProvider(t *testing.T) {
	embedder := &capturingEmbedder{}
	repo := &overflowTrackingRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	inputs := make([]*types.IndexInfo, 201)
	for i := range inputs {
		inputs[i] = &types.IndexInfo{SourceID: fmt.Sprint(i), Content: "normal"}
	}
	original := strings.Repeat("\u8868", safetyMaxChars) + "|\u7f16\u53f70007|12.50%"
	inputs[len(inputs)-1].Content = original
	err := service.BatchIndex(context.Background(), embedder, inputs,
		[]types.RetrieverType{types.VectorRetrieverType})
	if err == nil {
		t.Fatal("oversized final input accepted instead of preserving exact source")
	}
	if len(embedder.batchTexts) != 0 || repo.saves.Load() != 0 {
		t.Fatal("provider dispatched before whole-batch admission")
	}
	if inputs[len(inputs)-1].Content != original {
		t.Fatal("source changed on refusal")
	}
	if !strings.Contains(err.Error(), "model tokenizer not verified") {
		t.Fatalf("missing budget diagnostic: %v", err)
	}
}

func TestEmbeddingOverflowRefusesSingleBeforeProvider(t *testing.T) {
	embedder := &capturingEmbedder{}
	repo := &overflowTrackingRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	content := strings.Repeat("\u8868", safetyMaxChars+1)
	err := service.Index(context.Background(), embedder,
		&types.IndexInfo{SourceID: "one", Content: content}, []types.RetrieverType{types.VectorRetrieverType})
	if err == nil || embedder.text != "" || repo.saves.Load() != 0 {
		t.Fatal("single overflow must fail before provider dispatch")
	}
}

type overflowTrackingRepository struct {
	saveOnlyRepository
	saves atomic.Int64
}

func (r *overflowTrackingRepository) Save(_ context.Context, _ *types.IndexInfo, _ map[string]any) error {
	r.saves.Add(1)
	return nil
}

func (r *overflowTrackingRepository) BatchSave(_ context.Context, _ []*types.IndexInfo, _ map[string]any) error {
	r.saves.Add(1)
	return nil
}

func TestEmbeddingOverflowBoundaryAndPayloadScrub(t *testing.T) {
	for _, batch := range []bool{false, true} {
		for _, payload := range []bool{false, true} {
			t.Run(fmt.Sprintf("batch=%v/payload=%v", batch, payload), func(t *testing.T) {
				// Exact rune budget, including identifiers at the end, must survive intact.
				suffix := "|\u7f16\u53f70007|12.50%"
				exact := strings.Repeat("\u8868", safetyMaxChars-len([]rune(suffix))) + suffix
				input := exact
				if payload {
					input += "![chart](data:image/png;base64," + strings.Repeat("A", 30000) + ")"
				}
				want := exact
				// Scrubbing preserves an explicit image placeholder; count it in the limit.
				if payload {
					available := safetyMaxChars - len([]rune(suffix)) - len("[image]")
					input = strings.Repeat("\u8868", available) +
						suffix +
						"![chart](data:image/png;base64," + strings.Repeat("A", 30000) + ")"
					want = strings.Repeat("\u8868", available) +
						suffix + "[image]"
				}
				e := &capturingEmbedder{}
				repo := &overflowTrackingRepository{}
				service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
				info := &types.IndexInfo{SourceID: "one", Content: input}
				var err error
				if batch {
					err = service.BatchIndex(context.Background(), e, []*types.IndexInfo{info},
						[]types.RetrieverType{types.VectorRetrieverType})
				} else {
					err = service.Index(context.Background(), e, info,
						[]types.RetrieverType{types.VectorRetrieverType})
				}
				if err != nil {
					t.Fatal(err)
				}
				got := e.text
				if batch {
					if len(e.batchTexts) != 1 {
						t.Fatal("missing batch input")
					}
					got = e.batchTexts[0]
				}
				if got != want || info.Content != input || repo.saves.Load() != 1 {
					t.Fatal("boundary content or source changed")
				}
			})
		}
	}
}

func TestEmbeddingOverflowDoesNotRestrictKeywordOnly(t *testing.T) {
	e := &capturingEmbedder{}
	repo := &overflowTrackingRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	input := &types.IndexInfo{SourceID: "one", Content: strings.Repeat("\u8868", safetyMaxChars+1)}
	if err := service.Index(context.Background(), e, input, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.BatchIndex(context.Background(), e, []*types.IndexInfo{input}, nil); err != nil {
		t.Fatal(err)
	}
	if repo.saves.Load() != 2 || e.text != "" || len(e.batchTexts) != 0 {
		t.Fatal("keyword-only path changed")
	}
}

func TestEmbeddingInputDigestDoesNotAliasDifferentSuffixes(t *testing.T) {
	prefix := strings.Repeat("\u8868", safetyMaxChars)
	ctx := context.Background()
	if EmbeddingInputDigest(ctx, prefix+"0001") == EmbeddingInputDigest(ctx, prefix+"0002") {
		t.Fatal("complete source identity must not alias truncated suffixes")
	}
}

func TestEmbeddingOverflowCompositeAdmitsBeforeAnyFanout(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprint(batch), func(t *testing.T) {
			keyword, vector := &overflowTrackingRepository{}, &overflowTrackingRepository{}
			e := &capturingEmbedder{}
			keywordEngine := &KeywordsVectorHybridRetrieveEngineService{indexRepository: keyword}
			vectorEngine := &KeywordsVectorHybridRetrieveEngineService{indexRepository: vector}
			c := &CompositeRetrieveEngine{engineInfos: []*engineInfo{
				{
					retrieveEngine: keywordEngine,
					retrieverType:  []types.RetrieverType{types.KeywordsRetrieverType},
				},
				{
					retrieveEngine: vectorEngine,
					retrieverType:  []types.RetrieverType{types.VectorRetrieverType},
				},
			}}
			input := &types.IndexInfo{SourceID: "one", Content: strings.Repeat("\u8868", safetyMaxChars+1)}
			var err error
			if batch {
				err = c.BatchIndex(context.Background(), e, []*types.IndexInfo{input})
			} else {
				err = c.Index(context.Background(), e, input)
			}
			if err == nil || keyword.saves.Load() != 0 || vector.saves.Load() != 0 ||
				e.text != "" || len(e.batchTexts) != 0 {
				t.Fatal("composite dispatched or saved before vector admission")
			}
			onlyKeywords, viewErr := c.WithRetrieverTypes(types.KeywordsRetrieverType)
			if viewErr != nil {
				t.Fatal(viewErr)
			}
			if err := onlyKeywords.Index(context.Background(), e, input); err != nil {
				t.Fatal(err)
			}
			if keyword.saves.Load() != 1 {
				t.Fatal("keyword-only view unexpectedly restricted")
			}
		})
	}
}

func TestEmbeddingInputDigestPreservesAcceptedContent(t *testing.T) {
	ctx := context.Background()
	for _, content := range []string{"0007|12.50%", strings.Repeat("\U0001F4CA", safetyMaxChars)} {
		if EmbeddingInputDigest(ctx, content) != sha256.Sum256([]byte(content)) {
			t.Fatal("accepted provider content digest changed")
		}
	}
}
