package chatpipeline

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Quick-answer models sometimes write the citation protocol as [ref id="..."]
// and sometimes drop the chunk:// scheme from the handle. Both spellings must
// still resolve to the same registered chunk in the streamed answer.
func TestQuickAnswerBracketedChunkRefsExpand(t *testing.T) {
	results := make([]*types.SearchResult, 0, 10)
	for i := 1; i <= 10; i++ {
		results = append(results, &types.SearchResult{
			ID:              fmt.Sprintf("chunk-%d", i),
			KnowledgeID:     "doc-1",
			KnowledgeBaseID: "kb-1",
			KnowledgeTitle:  "Doc",
			ChunkIndex:      i,
			Content:         fmt.Sprintf("passage %d", i),
		})
	}
	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:         "question",
			SummaryConfig: types.SummaryConfig{Prompt: "system"},
		},
		PipelineState: types.PipelineState{
			UserContent: "question",
			MergeResult: results,
		},
	}

	_, registry := prepareMessagesWithModelContext(context.Background(), manage)
	answer := `受偿权 [ref id="chunk://10"]，以及 [ref id="10"]。`
	want := `受偿权 <kb doc="Doc" chunk_id="chunk-10" kb_id="kb-1" />，以及 <kb doc="Doc" chunk_id="chunk-10" kb_id="kb-1" />。`

	require.Equal(t, want, registry.DecodeOutputText(answer))

	decoder := registry.StreamDecoder()
	var streamed strings.Builder
	for i := range len(answer) {
		streamed.WriteString(decoder.Feed(answer[i : i+1]))
	}
	streamed.WriteString(decoder.Flush())
	require.Equal(t, want, streamed.String())
}
