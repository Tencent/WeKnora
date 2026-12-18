package service

import (
	"context"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiBuildPreservesEditedChunkText(t *testing.T) {
	const first = "The service desk publishes operating procedures for the operations team. "
	const overlap = "Approvers use the published expense workflow. "
	const last = "The overview applies to business travel and domestic purchases. "
	const correction = "Correction: invoices must now be filed within 7 days, not 30. "
	for _, scenario := range []struct {
		name           string
		prefix, suffix string
	}{
		{name: "original chunks"},
		{name: "correction after the overlap", suffix: correction},
		{name: "correction before the overlap", prefix: correction},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := context.Background()
			svc, db, _, model, _ := newWikiPageRetryBatch(t, nil)
			task := seedWikiLookupTask(t, svc, db, "kb-1", "k-1")
			require.NoError(t, db.AutoMigrate(&types.Chunk{}, &types.ChunkRevision{}))
			repo := apprepo.NewChunkRepository(db)
			svc.chunkRepo = repo
			chunks := []*types.Chunk{
				{
					ID: "chunk-a", SeqID: 1, TenantID: 7, KnowledgeBaseID: "kb-1", KnowledgeID: "k-1",
					ChunkType: types.ChunkTypeText, IsEnabled: true,
					ChunkIndex: 0, EndAt: len(first + overlap), Content: first + overlap,
				},
				{
					ID: "chunk-b", SeqID: 2, TenantID: 7, KnowledgeBaseID: "kb-1", KnowledgeID: "k-1",
					ChunkType: types.ChunkTypeText, IsEnabled: true, ChunkIndex: 1,
					StartAt: len(first), EndAt: len(first + overlap + last), Content: overlap + last,
				},
			}
			require.NoError(t, repo.CreateChunks(ctx, chunks))
			wantCorrection := scenario.prefix != "" || scenario.suffix != ""
			if wantCorrection {
				chunk := chunks[1]
				history := &types.ChunkRevision{
					ID: "revision-0", TenantID: 7, KnowledgeBaseID: "kb-1", KnowledgeID: "k-1",
					ChunkID: chunk.ID, Content: chunk.Content, IsEnabled: true,
				}
				chunk.SourceContent = chunk.Content
				chunk.Content = scenario.prefix + chunk.Content + scenario.suffix
				chunk.ContentRevision = 1
				require.NoError(t, repo.SaveChunkRevision(ctx, chunk, history, 0))
			}
			stored, err := repo.ListChunksByKnowledgeIDAndTypes(ctx, 7, "k-1", []types.ChunkType{types.ChunkTypeText})
			require.NoError(t, err)
			require.Len(t, stored, 2)
			t.Logf("stored chunk B revision=%d offsets=%d:%d content=%q",
				stored[1].ContentRevision, stored[1].StartAt, stored[1].EndAt, stored[1].Content)
			require.NoError(t, svc.ProcessWikiIngest(ctx, task))
			for _, purpose := range []string{"wiki_candidate_slug", "wiki_summary"} {
				prompts := model.captured(purpose)
				require.Len(t, prompts, 1)
				hasCorrection := strings.Contains(prompts[0], correction)
				require.Contains(t, prompts[0], first)
				require.Contains(t, prompts[0], last)
				if !wantCorrection {
					require.Equal(t, 1, strings.Count(prompts[0], overlap), purpose)
				}
				t.Logf("%s correction present = %t, want %t", purpose, hasCorrection, wantCorrection)
				if wantCorrection != hasCorrection {
					t.Fail()
				}
			}
		})
	}
}
