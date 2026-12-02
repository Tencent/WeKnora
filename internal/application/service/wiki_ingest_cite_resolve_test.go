package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// citedChunkRepo answers the two chunk-repository queries resolveCitedChunks
// and CollectImageInfoByChunkIDs exercise, keyed by the requested ID / parent
// ID lists. Unimplemented interface methods stay nil: they must never be
// reached by this code path, and a call would panic loudly in tests.
type citedChunkRepo struct {
	interfaces.ChunkRepository
	byID     map[string][]*types.Chunk
	byParent map[string][]*types.Chunk
}

func (r *citedChunkRepo) ListChunksByID(
	_ context.Context, _ uint64, ids []string,
) ([]*types.Chunk, error) {
	var out []*types.Chunk
	for _, id := range ids {
		out = append(out, r.byID[id]...)
	}
	return out, nil
}

func (r *citedChunkRepo) ListChunksByParentIDs(
	_ context.Context, _ uint64, parentIDs []string,
) ([]*types.Chunk, error) {
	var out []*types.Chunk
	for _, id := range parentIDs {
		out = append(out, r.byParent[id]...)
	}
	return out, nil
}

func citationChunk(id, content string) *types.Chunk {
	return &types.Chunk{
		ID:          id,
		TenantID:    1,
		KnowledgeID: "kn-1",
		Content:     content,
		ChunkType:   types.ChunkTypeText,
		IsEnabled:   true,
	}
}

func imageChildChunk(id, parentID, chunkType types.ChunkType, imageInfoJSON string, enabled bool) *types.Chunk {
	return &types.Chunk{
		ID:            id,
		TenantID:      1,
		KnowledgeID:   "kn-1",
		ChunkType:     chunkType,
		IsEnabled:     enabled,
		ParentChunkID: parentID,
		ImageInfo:     imageInfoJSON,
	}
}

// TestResolveCitedChunksEnrichesWithImageInfo verifies that the Reduce phase
// receives cited text chunks enriched with the caption/OCR info of their
// (enabled) image child chunks — the same treatment the summary page gets via
// reconstructEnrichedContent. Disabled image children must be skipped so the
// decorative-image cleanup composes with this path.
func TestResolveCitedChunksEnrichesWithImageInfo(t *testing.T) {
	const handle = "resource://aaaaaaaaaaaaaaaaaaaaaa"
	withImage := citationChunk("chunk-with-image", "Revenue chart\n\n![chart]("+handle+")")
	plain := citationChunk("chunk-plain", "Plain text with no images at all.")

	captionInfo := `[{"url":"` + handle + `","caption":"Quarterly revenue by region"}]`
	disabledInfo := `[{"url":"` + handle + `","caption":"DECORATIVE_CAPTION_MUST_NOT_APPEAR"}]`

	repo := &citedChunkRepo{
		byID: map[string][]*types.Chunk{
			"chunk-with-image": {withImage},
			"chunk-plain":      {plain},
		},
		byParent: map[string][]*types.Chunk{
			"chunk-with-image": {
				imageChildChunk("img-cap", "chunk-with-image", types.ChunkTypeImageCaption, captionInfo, true),
				imageChildChunk("img-off", "chunk-with-image", types.ChunkTypeImageCaption, disabledInfo, false),
			},
		},
	}

	svc := &wikiIngestService{chunkRepo: repo}
	out := svc.resolveCitedChunks(context.Background(), 1, []SlugUpdate{
		{KnowledgeID: "kn-1", SourceChunks: []string{"chunk-with-image", "chunk-plain"}},
	})

	enriched, ok := out["chunk-with-image"]
	if !ok {
		t.Fatalf("cited chunk missing from result: %v", out)
	}
	if !strings.Contains(enriched, "<image url=\""+handle+"\">") ||
		!strings.Contains(enriched, "Quarterly revenue by region") {
		t.Fatalf("cited content not enriched with caption:\n%s", enriched)
	}
	if strings.Contains(enriched, "DECORATIVE_CAPTION_MUST_NOT_APPEAR") {
		t.Fatalf("disabled image child leaked into enrichment:\n%s", enriched)
	}
	// The original Markdown must survive the enrichment, not be replaced.
	if !strings.Contains(enriched, "![chart]("+handle+")") {
		t.Fatalf("original markdown image lost during enrichment:\n%s", enriched)
	}

	if got := out["chunk-plain"]; got != "Plain text with no images at all." {
		t.Fatalf("image-free cited chunk must pass through unchanged, got:\n%s", got)
	}
}

// TestResolveCitedChunksStillFallsBackWithoutRepoRows keeps the documented
// missing/out-of-tenant behaviour: IDs the repo does not know are silently
// skipped so the Reduce phase can fall back to the Details paraphrase.
func TestResolveCitedChunksStillFallsBackWithoutRepoRows(t *testing.T) {
	repo := &citedChunkRepo{byID: map[string][]*types.Chunk{}, byParent: map[string][]*types.Chunk{}}

	svc := &wikiIngestService{chunkRepo: repo}
	out := svc.resolveCitedChunks(context.Background(), 1, []SlugUpdate{
		{KnowledgeID: "kn-1", SourceChunks: []string{"ghost-chunk"}},
	})

	if len(out) != 0 {
		t.Fatalf("unknown cited chunk must be skipped, got %v", out)
	}
}

// Classification and Reduce must consume the same OCR even though Reduce
// reloads the original, unenriched parent from storage.
func TestResolveCitedChunksRetainsScannedOCR(t *testing.T) {
	const text = "The contractual amount is 123456 dollars."
	for _, tc := range []struct {
		name string
		info string
	}{
		{name: "missing image info"},
		{name: "caption without OCR", info: `[{"url":"resource://page","caption":"Contract page"}]`},
		{name: "existing OCR", info: `[{"url":"resource://page","ocr_text":"` + text + `"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := citationChunk("page", "![page](resource://page)")
			ocr := imageChildChunk("ocr", parent.ID, types.ChunkTypeImageOCR, tc.info, true)
			ocr.Content = text
			cited := wikiCitationChunks([]*types.Chunk{parent, ocr})
			if len(cited) != 1 || !strings.Contains(cited[0].Content, text) {
				t.Fatal("classification did not receive OCR")
			}
			repo := &citedChunkRepo{
				byID:     map[string][]*types.Chunk{parent.ID: {parent}},
				byParent: map[string][]*types.Chunk{parent.ID: {ocr}},
			}
			svc := &wikiIngestService{chunkRepo: repo}
			out := svc.resolveCitedChunks(context.Background(), 1, []SlugUpdate{
				{KnowledgeID: "kn-1", SourceChunks: []string{cited[0].ID}},
			})
			if strings.Count(out[parent.ID], text) != 1 {
				t.Fatalf("Reduce must receive OCR exactly once: %q", out[parent.ID])
			}
		})
	}
}

func TestResolveCitedChunksExcludesDisabledScannedEvidence(t *testing.T) {
	for _, disabledParent := range []bool{false, true} {
		parent := citationChunk("page", "![page](resource://page)")
		parent.IsEnabled = !disabledParent
		ocr := imageChildChunk("ocr", parent.ID, types.ChunkTypeImageOCR, "", disabledParent)
		ocr.Content = "DISABLED_TEXT"
		repo := &citedChunkRepo{
			byID:     map[string][]*types.Chunk{parent.ID: {parent}},
			byParent: map[string][]*types.Chunk{parent.ID: {ocr}},
		}
		svc := &wikiIngestService{chunkRepo: repo}
		out := svc.resolveCitedChunks(context.Background(), 1, []SlugUpdate{
			{KnowledgeID: "kn-1", SourceChunks: []string{parent.ID}},
		})
		if strings.Contains(out[parent.ID], "DISABLED_TEXT") {
			t.Fatalf("disabled evidence reached Reduce: %q", out[parent.ID])
		}
		if disabledParent && out[parent.ID] != "" {
			t.Fatalf("disabled parent reached Reduce: %q", out[parent.ID])
		}
	}
}

// A cited ID is scoped to its contributing document, even inside one tenant.
func TestWikiResolveCitedChunksRejectsForeignDocumentEvidence(t *testing.T) {
	valid := citationChunk("valid", "ALLOWED SOURCE")
	foreign := citationChunk("foreign", "FOREIGN DOCUMENT SECRET")
	foreign.KnowledgeID = "another-document"
	otherTenant := citationChunk("other-tenant", "FOREIGN TENANT SECRET")
	otherTenant.TenantID = 99
	disabled := citationChunk("disabled", "DISABLED SECRET")
	disabled.IsEnabled = false
	repo := &citedChunkRepo{byID: map[string][]*types.Chunk{
		valid.ID: {valid}, foreign.ID: {foreign}, otherTenant.ID: {otherTenant}, disabled.ID: {disabled},
	}, byParent: map[string][]*types.Chunk{}}
	svc := &wikiIngestService{chunkRepo: repo}
	out := svc.resolveCitedChunks(context.Background(), 1, []SlugUpdate{{
		KnowledgeID: "kn-1", SourceChunks: []string{valid.ID, foreign.ID, otherTenant.ID, disabled.ID},
	}})
	if len(out) != 1 || out[valid.ID] != valid.Content {
		t.Fatalf("only the enabled contributing-document evidence may be returned: %#v", out)
	}
}
