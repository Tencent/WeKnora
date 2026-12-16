package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wikiWindowChunkRepo serves one text chunk whose content is the configured
// document body.
type wikiWindowChunkRepo struct {
	citedChunkRepo
	content string
}

func (c *wikiWindowChunkRepo) ListChunksByKnowledgeIDAndTypes(
	context.Context, uint64, string, []types.ChunkType,
) ([]*types.Chunk, error) {
	return []*types.Chunk{citationChunk("chunk-1", c.content)}, nil
}

func newWikiWindowService(t *testing.T, body string) (*wikiIngestService, interfaces.WikiPageService) {
	t.Helper()
	pageSvc, _ := newWikiWriteGuardStore(t, body)
	svc := &wikiIngestService{
		wikiService: pageSvc,
		chunkRepo:   &wikiWindowChunkRepo{content: body},
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: "kn-1", Title: "Ledger"}, nil
		}},
	}
	return svc, pageSvc
}

const wikiWindowHeadSentinel = "HEAD-SECTION-A1"
const wikiWindowTailSentinel = "TAIL-SECTION-9ZQ"

// The KB-configurable window (WikiConfig.IngestMaxContentChars) must drive
// segmentation: a document longer than the configured window is split into
// ordered segments and summarized via Map-Reduce with FULL coverage — every
// section, head to tail, must reach the whole-document LLM phases, and the
// resolved window must be surfaced in the map stats.
func TestWikiMapUsesConfiguredSegmentWindow(t *testing.T) {
	ctx := tenantTestCtx(1)
	head := strings.Repeat("HEAD-SECTION-A1 ledger row fills the window. ", 20)
	middle := strings.Repeat("MIDDLE-SECTION-B7 ledger row fills the window. ", 20)
	body := head + middle + wikiWindowTailSentinel + " final tail ledger row.\n"
	require.Greater(t, utf8.RuneCountInString(body), 1000, "test body must exceed the configured window")

	svc, _ := newWikiWindowService(t, body)
	const window = 1000
	batchCtx := svc.newWikiBatchContext("kb-row-guard", &types.WikiConfig{IngestMaxContentChars: window})
	require.Equal(t, window, batchCtx.MaxContentChars)

	model := &longDocChatModel{
		handler: func(_ context.Context, purpose, prompt string) (string, error) {
			switch purpose {
			case "wiki_candidate_slug":
				return `{"entities": [], "concepts": []}`, nil
			case "wiki_summary_segment":
				segBody := extractPromptTagContent(prompt, "<document_segment", "</document_segment>")
				require.LessOrEqual(t, utf8.RuneCountInString(segBody), window,
					"each segment body must respect the configured window")
				return "PART-NOTES: " + segBody[:min(60, len(segBody))], nil
			case "wiki_summary_merge":
				return "SUMMARY: Merged synopsis covering every segment.\n" +
					"## Overview\n- All sections covered.", nil
			case "wiki_summary":
				return "SUMMARY: single-shot path must not run for segmented docs", nil
			case "wiki_chunk_citation":
				return `{"citations": {}, "new_slugs": []}`, nil
			default:
				return "", fmt.Errorf("unexpected prompt purpose: %s", purpose)
			}
		},
	}

	res, _, err := svc.mapOneDocument(ctx, model,
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
		WikiPendingOp{KnowledgeID: "kn-1", Op: WikiOpIngest}, batchCtx)
	require.NoError(t, err)
	require.NotNil(t, res)

	segPrompts := model.promptsFor("wiki_summary_segment")
	mergePrompts := model.promptsFor("wiki_summary_merge")
	require.GreaterOrEqual(t, len(segPrompts), 2, "body over the window must split into segments")
	require.Len(t, mergePrompts, 1)
	assert.Empty(t, model.promptsFor("wiki_summary"),
		"segmented docs must use Map-Reduce instead of the single-shot summary")

	combined := strings.Join(append(append([]string{}, segPrompts...), mergePrompts...), "\n")
	assert.Contains(t, combined, wikiWindowHeadSentinel, "head content must reach the summary phases")
	assert.Contains(t, combined, wikiWindowTailSentinel, "tail content must reach the summary phases — full coverage")

	assert.Equal(t, window, res.MapStats["content_window_chars"])
	assert.Equal(t, utf8.RuneCountInString(body), res.MapStats["content_raw_chars"])
	assert.GreaterOrEqual(t, res.MapStats["content_segments"], 2)
}

// Without an explicit KB window the hard-coded default is used; documents
// within it keep the exact single-call fast path with the full text in one
// prompt and zero extra LLM calls.
func TestWikiMapDefaultWindowKeepsSingleSegmentFastPath(t *testing.T) {
	ctx := tenantTestCtx(1)
	body := "Front section. " + wikiWindowTailSentinel + " final tail row."
	svc, _ := newWikiWindowService(t, body)

	batchCtx := svc.newWikiBatchContext("kb-row-guard", nil)
	require.Equal(t, maxContentForWiki, batchCtx.MaxContentChars,
		"nil WikiConfig must resolve to the hard-coded default window")

	model := &longDocChatModel{
		handler: func(_ context.Context, purpose, prompt string) (string, error) {
			switch purpose {
			case "wiki_candidate_slug":
				return `{"entities": [], "concepts": []}`, nil
			case "wiki_summary":
				return "SUMMARY: Ledger coverage\n# Ledger\n\nSynopsis body.", nil
			case "wiki_chunk_citation":
				return `{"citations": {}, "new_slugs": []}`, nil
			default:
				return "", fmt.Errorf("unexpected prompt purpose: %s", purpose)
			}
		},
	}

	res, _, err := svc.mapOneDocument(ctx, model,
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
		WikiPendingOp{KnowledgeID: "kn-1", Op: WikiOpIngest}, batchCtx)
	require.NoError(t, err)

	summaryPrompts := model.promptsFor("wiki_summary")
	require.Len(t, summaryPrompts, 1)
	assert.Contains(t, summaryPrompts[0], wikiWindowTailSentinel,
		"documents within the window reach the summary phase in full")
	assert.Empty(t, model.promptsFor("wiki_summary_segment"))
	assert.Empty(t, model.promptsFor("wiki_summary_merge"))

	assert.Equal(t, maxContentForWiki, res.MapStats["content_window_chars"])
	assert.Equal(t, 1, res.MapStats["content_segments"])
	assert.Equal(t, utf8.RuneCountInString(body), res.MapStats["content_raw_chars"])
}

func TestWikiBatchContextResolvesMaxContentChars(t *testing.T) {
	svc := &wikiIngestService{}
	assert.Equal(t, maxContentForWiki, svc.newWikiBatchContext("kb-1", nil).MaxContentChars)
	assert.Equal(t, maxContentForWiki,
		svc.newWikiBatchContext("kb-1", &types.WikiConfig{IngestMaxContentChars: 0}).MaxContentChars)
	assert.Equal(t, maxContentForWiki,
		svc.newWikiBatchContext("kb-1", &types.WikiConfig{IngestMaxContentChars: -5}).MaxContentChars)
	assert.Equal(t, 5000,
		svc.newWikiBatchContext("kb-1", &types.WikiConfig{IngestMaxContentChars: 5000}).MaxContentChars)
}
