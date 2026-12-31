package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiBuildPreservesEditedChunkText(t *testing.T) {
	const first = "The service desk publishes operating procedures for the operations team. "
	const overlap = "Approvers use the published expense workflow. "
	const last = "The overview applies to business travel and domestic purchases."
	const correction = "Correction: invoices must now be filed within 7 days, not 30. "
	const original = overlap + last
	type revision struct {
		content string
		enabled bool
	}
	for _, scenario := range []struct {
		name           string
		revisions      []revision
		disableFirst   bool
		wantCorrection bool
	}{
		{name: "original chunks"},
		{
			name:           "correction after the overlap",
			revisions:      []revision{{original + " " + correction, true}},
			wantCorrection: true,
		},
		{
			name:           "correction before the overlap",
			revisions:      []revision{{correction + original, true}},
			wantCorrection: true,
		},
		{
			name:      "toggle without changing text",
			revisions: []revision{{original, false}, {original, true}},
		},
		{
			name:      "restore original text",
			revisions: []revision{{correction + original, true}, {original, true}},
		},
		{
			name:         "disable edited first chunk",
			revisions:    []revision{{correction + first + overlap, true}, {correction + first + overlap, false}},
			disableFirst: true,
		},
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
					StartAt: len(first), EndAt: len(first + overlap + last), Content: original,
				},
			}
			require.NoError(t, repo.CreateChunks(ctx, chunks))
			chunk := chunks[1]
			if scenario.disableFirst {
				chunk = chunks[0]
			}
			for i, edit := range scenario.revisions {
				history := &types.ChunkRevision{
					ID: fmt.Sprintf("revision-%d", i), Revision: i,
					TenantID: 7, KnowledgeBaseID: "kb-1", KnowledgeID: "k-1",
					ChunkID: chunk.ID, Content: chunk.Content, IsEnabled: chunk.IsEnabled,
				}
				if i == 0 {
					chunk.SourceContent = chunk.Content
				}
				chunk.Content = edit.content
				chunk.IsEnabled = edit.enabled
				chunk.ContentRevision = i + 1
				require.NoError(t, repo.SaveChunkRevision(ctx, chunk, history, i))
			}
			stored, err := repo.ListChunksByKnowledgeIDAndTypes(ctx, 7, "k-1", []types.ChunkType{types.ChunkTypeText})
			require.NoError(t, err)
			require.Len(t, stored, 2)
			saved := stored[chunk.ChunkIndex]
			require.Equal(t, len(scenario.revisions), saved.ContentRevision)
			require.Equal(t, chunk.Content, saved.Content)
			require.Equal(t, chunk.IsEnabled, saved.IsEnabled)
			require.NoError(t, svc.ProcessWikiIngest(ctx, task))
			for _, purpose := range []string{"wiki_candidate_slug", "wiki_summary"} {
				prompts := model.captured(purpose)
				require.Len(t, prompts, 1)
				require.Equal(t, scenario.wantCorrection, strings.Contains(prompts[0], correction), purpose)
				require.Equal(t, !scenario.disableFirst, strings.Contains(prompts[0], first), purpose)
				require.Contains(t, prompts[0], last)
				if !scenario.wantCorrection {
					require.Equal(t, 1, strings.Count(prompts[0], overlap), purpose)
				}
			}
			if scenario.disableFirst {
				var summary types.WikiPage
				require.NoError(t, db.First(&summary, "slug = ?", "summary/k-1").Error)
				require.Contains(t, summary.Title, overlap)
				require.NotContains(t, summary.Title, correction)
			}
		})
	}
}

func TestWikiDeduplicatesRestoredTextBesideLegacyEdit(t *testing.T) {
	const overlap = "The shared sentence belongs here. "
	// A legacy revision has no saved parser body. Preserve it, but still
	// deduplicate the following run even when its last chunk was restored.
	edited := citationChunk("edited", "Edited text.")
	edited.ContentRevision = 1
	left := citationChunk("left", "Next paragraph. "+overlap)
	left.ChunkIndex, left.EndAt = 1, len(left.Content)
	right := citationChunk("right", overlap+"Last sentence.")
	right.ChunkIndex = 2
	right.StartAt = left.EndAt - len(overlap)
	right.EndAt = right.StartAt + len(right.Content)
	right.ContentRevision, right.SourceContent = 2, right.Content

	got := reconstructContent([]*types.Chunk{right, edited, left})
	require.Equal(t, edited.Content+"\n"+left.Content+"Last sentence.", got)
}

func TestWikiEnrichmentIgnoresDisabledParentWithSharedImage(t *testing.T) {
	const image = "![chart](resource://chart)"
	active := citationChunk("active", "Current report\n"+image)
	disabled := citationChunk("disabled", "Old revision\n"+image)
	disabled.IsEnabled = false
	repo := &citedChunkRepo{byParent: map[string][]*types.Chunk{
		disabled.ID: {
			imageChildChunk("caption", disabled.ID, types.ChunkTypeImageCaption,
				`[{"url":"resource://chart","caption":"Old chart title"}]`, true),
		},
	}}
	got := reconstructEnrichedContent(context.Background(), repo, 1, []*types.Chunk{disabled, active})
	require.NotContains(t, got, "Old chart title")
	require.Equal(t, active.Content, got)
}
