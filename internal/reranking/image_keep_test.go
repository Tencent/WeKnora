package reranking

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

type keepAllReranker struct{}

func (keepAllReranker) Rerank(context.Context, string, []string) ([]rerank.RankResult, error) {
	return nil, nil
}
func (keepAllReranker) GetModelName() string { return "keep" }
func (keepAllReranker) GetModelID() string   { return "keep" }

func TestRerankKeepsImageHitItCannotJudge(t *testing.T) {
	text := &types.SearchResult{ID: "text", Content: "a written answer", Score: 0.4}
	image := &types.SearchResult{
		ID: "pic", ChunkType: string(types.ChunkTypeImageCaption), Content: "", Score: 0.9,
		ImageInfo: `[{"url":"resource://AbCdEfGhIjKlMnOpQrStUv"}]`,
	}
	res := Rerank(
		context.Background(),
		keepAllReranker{},
		"show the diagram",
		[]*types.SearchResult{text, image},
		Options{Threshold: 0.2},
	)
	if len(res.Results) != 1 || res.Results[0].ID != "pic" {
		ids := make([]string, 0, len(res.Results))
		for _, row := range res.Results {
			ids = append(ids, row.ID)
		}
		t.Fatalf("results = %v, want the unjudgeable image kept and the unscored text dropped", ids)
	}
	if res.Results[0].Metadata[types.MetadataKeptBy] != types.KeptByUnjudgedImage {
		t.Fatalf("kept_by = %q", res.Results[0].Metadata[types.MetadataKeptBy])
	}
}
