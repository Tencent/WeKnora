package service

import (
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

type imageDocSpan struct {
	start int
	end   int
}

// imageChunkOwner returns the ChunkID of the text chunk that owns url.
//
// A missing association is preferable to attaching evidence to an unrelated
// first paragraph when the same image URL genuinely appears in multiple
// distinct locations of a document. Exact Markdown and HTML image targets also
// avoid URL-prefix collisions.
//
// When chunk_overlap copies a single image occurrence into adjacent chunks,
// every matching chunk maps to the same document-level rune span. Ownership is
// then unambiguous and goes to the earliest chunk in document order (smallest
// Start, then smallest Seq).
func imageChunkOwner(url string, chunks []types.ParsedChunk) string {
	if url == "" {
		return ""
	}

	type matchedChunk struct {
		chunk      types.ParsedChunk
		hasOffsets bool
		spans      []imageDocSpan
	}

	var matches []matchedChunk
	seenChunkIDs := make(map[string]bool)
	for _, c := range chunks {
		if c.ChunkID == "" {
			continue
		}
		spans, matched, hasOffsets := imageURLDocumentSpans(url, c)
		if !matched || seenChunkIDs[c.ChunkID] {
			continue
		}
		seenChunkIDs[c.ChunkID] = true
		matches = append(matches, matchedChunk{
			chunk:      c,
			hasOffsets: hasOffsets,
			spans:      spans,
		})
	}

	if len(matches) == 0 {
		return ""
	}
	if len(matches) == 1 {
		return matches[0].chunk.ChunkID
	}

	// Multiple distinct chunks reference url. Resolve ownership only when every
	// matching chunk has document offsets and every match refers to the exact
	// same single occurrence in the source document (from chunk_overlap).
	uniqueSpans := make(map[imageDocSpan]struct{}, 2)
	for _, m := range matches {
		if !m.hasOffsets || len(m.spans) == 0 {
			return ""
		}
		for _, span := range m.spans {
			uniqueSpans[span] = struct{}{}
			if len(uniqueSpans) > 1 {
				return ""
			}
		}
	}

	best := matches[0].chunk
	for _, m := range matches[1:] {
		c := m.chunk
		if c.Start < best.Start || (c.Start == best.Start && c.Seq < best.Seq) {
			best = c
		}
	}
	return best.ChunkID
}

// imageURLDocumentSpans finds every Markdown or HTML <img> occurrence of url in
// c.Content and maps each match to document-level rune offsets when c carries
// valid [Start, End) bounds.
func imageURLDocumentSpans(url string, c types.ParsedChunk) ([]imageDocSpan, bool, bool) {
	var localSpans []imageDocSpan

	appendMatches := func(locs [][]int, urlGroup int, trimURL bool) {
		for _, loc := range locs {
			if len(loc) <= urlGroup*2+1 || loc[urlGroup*2] < 0 || loc[urlGroup*2+1] < 0 {
				continue
			}
			target := c.Content[loc[urlGroup*2]:loc[urlGroup*2+1]]
			if trimURL {
				target = strings.TrimSpace(target)
			}
			if target != url {
				continue
			}
			localStart := utf8.RuneCountInString(c.Content[:loc[0]])
			localEnd := localStart + utf8.RuneCountInString(c.Content[loc[0]:loc[1]])
			localSpans = append(localSpans, imageDocSpan{start: localStart, end: localEnd})
		}
	}

	appendMatches(
		searchutil.MarkdownImageRegex.FindAllStringSubmatchIndex(c.Content, -1),
		2,
		false,
	)
	appendMatches(
		searchutil.HTMLImageSrcRegex.FindAllStringSubmatchIndex(c.Content, -1),
		searchutil.HTMLImageSrcURLGroup,
		true,
	)

	if len(localSpans) == 0 {
		return nil, false, false
	}

	if c.End <= c.Start {
		return nil, true, false
	}

	// Normally c.End - c.Start == runeLen(c.Content), so baseOffset == c.Start.
	// When a synthetic table header prefix was prepended to Content (see
	// chunker.mapChildrenToSource), runeLen > c.End - c.Start and c.End - runeLen
	// aligns the original body back to its true document rune offsets.
	contentRunes := utf8.RuneCountInString(c.Content)
	baseOffset := c.Start
	if contentRunes > c.End-c.Start {
		baseOffset = c.End - contentRunes
	}

	docSpans := make([]imageDocSpan, 0, len(localSpans))
	for _, s := range localSpans {
		docStart := baseOffset + s.start
		docEnd := baseOffset + s.end
		if docEnd <= c.Start {
			continue
		}
		docSpans = append(docSpans, imageDocSpan{start: docStart, end: docEnd})
	}
	if len(docSpans) == 0 {
		return nil, false, false
	}
	return docSpans, true, true
}
