package docparser

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/sourceloc"
	"github.com/Tencent/WeKnora/internal/types"
)

// TestImageDestinationPreservesKnownPages reproduces issue #7266: rewrites
// that only shorten/expand a Markdown image destination must not disturb the
// page locators of the surrounding text.
func TestImageDestinationPreservesKnownPages(t *testing.T) {
	// Two synthetic pages. A number at the end of one block is immediately
	// followed by a separate numbered paragraph on the next page.
	const path = "images/x.png"
	lines := []string{
		"![示意图](" + path + ")",
		"表2.1测量要求",
		"设备安装参数",
		"样本数量12",
		"2.1",
		"仪器说明",
	}
	pages := []int{1, 1, 1, 1, 2, 2}
	source := strings.Join(lines, "\n\n")
	var blocks []types.SourceBlock
	start := 0
	for i, line := range lines {
		end := start + utf8.RuneCountInString(line)
		blocks = append(blocks, types.SourceBlock{
			Start: start, End: end,
			Locator: types.SourceLocator{Type: "pdf", Page: pages[i], Mapping: "exact"},
		})
		start = end + 2
	}
	result := &types.ReadResult{
		MarkdownContent: source,
		ImageRefs: []types.ImageRef{{
			Filename: path, OriginalRef: path, ImageData: []byte("test"), MimeType: "image/png", IsOriginal: true,
		}},
	}
	store := &captureSaveBytes{}
	final, _, err := NewImageResolver().ResolveAndStore(t.Context(), result, store, 1)
	if err != nil || len(store.urls) != 1 || final == source ||
		final != strings.Replace(source, path, store.urls[0], 1) {
		t.Fatalf("expected only an image destination replacement, err=%v", err)
	}
	if result.MarkdownRewrites == nil || result.MarkdownRewrites.Base != source ||
		len(result.MarkdownRewrites.Edits) != 1 {
		t.Fatalf("expected exact markdown rewrite log, got %+v", result.MarkdownRewrites)
	}
	mapped, ok := sourceloc.RemapBlocksWithEdits(blocks, source, final, result.MarkdownRewrites)
	if !ok {
		t.Fatal("expected exact edits to remap source blocks without text realignment")
	}
	idx := sourceloc.NewIndex(final, mapped)
	t.Logf("source=%d mapped=%d", len(blocks), len(mapped))
	start = 0
	for i, line := range strings.Split(final, "\n\n") {
		locs := idx.LocatorsAt(start)
		var got []int
		for _, l := range locs {
			got = append(got, l.Page)
		}
		if len(got) != 1 || got[0] != pages[i] {
			t.Errorf("region %d: expected page %d, got %v", i+1, pages[i], got)
		}
		start += utf8.RuneCountInString(line) + 2
	}
}

func TestImageResolutionOmitsRewriteLogWhenOtherMarkdownChanges(t *testing.T) {
	const path = "images/x.png"
	source := "![a](" + path + ")\n<img src=\"" + path + "\">"
	result := &types.ReadResult{
		MarkdownContent: source,
		ImageRefs: []types.ImageRef{{
			Filename: path, OriginalRef: path, ImageData: []byte("test"), MimeType: "image/png", IsOriginal: true,
		}},
	}
	final, images, err := NewImageResolver().ResolveAndStore(t.Context(), result, &captureSaveBytes{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if final == source || len(images) == 0 {
		t.Fatalf("expected both Markdown and HTML image references to be rewritten, final=%q", final)
	}
	if result.MarkdownRewrites != nil {
		t.Fatalf("unrelated rewrite must keep the fallback path, got %+v", result.MarkdownRewrites)
	}
}
