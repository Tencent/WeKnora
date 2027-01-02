package service

import (
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

// imageChunkOwner returns the text chunk ID that owns the given image URL.
//
// A missing association is preferable to attaching a genuinely repeated image
// (such as a logo or reused diagram) to an unrelated first paragraph. Exact
// Markdown/HTML targets also avoid URL-prefix collisions.
//
// When chunk overlap places the exact same source occurrence into two or more
// neighbouring chunks, every hit maps to the identical document rune span
// [absStart, absEnd); in that case the earliest chunk carrying that occurrence
// is chosen as the primary owner so its image_ocr / image_caption children do
// not become unattached orphans.
func imageChunkOwner(url string, chunks []types.ParsedChunk) string {
	if url == "" {
		return ""
	}
	var matches []types.ParsedChunk
	for _, c := range chunks {
		if c.ChunkID == "" || !searchutil.ImageURLsInContent(c.Content)[url] {
			continue
		}
		dup := false
		for _, existing := range matches {
			if existing.ChunkID == c.ChunkID {
				dup = true
				break
			}
		}
		if !dup {
			matches = append(matches, c)
		}
	}
	switch len(matches) {
	case 0:
		return ""
	case 1:
		return matches[0].ChunkID
	default:
		return overlapSharedImageOwner(url, matches)
	}
}

// overlapSharedImageOwner resolves an owner when multiple chunks contain url
// solely because their source ranges overlap on the exact same occurrence.
// Returns "" if coordinates are missing/untrusted or if the URL appears at
// more than one document position.
func overlapSharedImageOwner(url string, matches []types.ParsedChunk) string {
	var (
		commonStart int
		commonEnd   int
		best        types.ParsedChunk
	)
	for i, c := range matches {
		if c.Start < 0 || c.End <= c.Start || utf8.RuneCountInString(c.Content) != c.End-c.Start {
			return ""
		}
		relStart, relEnd, ok := findUniqueImageRuneSpan(c.Content, url)
		if !ok {
			return ""
		}
		absStart := c.Start + relStart
		absEnd := c.Start + relEnd
		if i == 0 {
			commonStart, commonEnd = absStart, absEnd
			best = c
			continue
		}
		if absStart != commonStart || absEnd != commonEnd {
			return ""
		}
		if c.Start < best.Start || (c.Start == best.Start && c.Seq < best.Seq) {
			best = c
		}
	}
	return best.ChunkID
}

// findUniqueImageRuneSpan returns the rune range [start, end) of the single
// Markdown or HTML image reference matching url within content. It returns
// ok=false if url appears zero times or more than once.
func findUniqueImageRuneSpan(content, url string) (int, int, bool) {
	found := false
	byteStart, byteEnd := 0, 0

	record := func(start, end int) bool {
		if found {
			return false
		}
		found = true
		byteStart, byteEnd = start, end
		return true
	}

	for _, idx := range searchutil.MarkdownImageRegex.FindAllStringSubmatchIndex(content, -1) {
		if len(idx) < 6 || idx[4] < 0 || idx[5] < 0 {
			continue
		}
		if content[idx[4]:idx[5]] == url {
			if !record(idx[0], idx[1]) {
				return 0, 0, false
			}
		}
	}
	for _, idx := range searchutil.HTMLImageSrcRegex.FindAllStringSubmatchIndex(content, -1) {
		groupStart := searchutil.HTMLImageSrcURLGroup * 2
		if len(idx) <= groupStart+1 || idx[groupStart] < 0 || idx[groupStart+1] < 0 {
			continue
		}
		if strings.TrimSpace(content[idx[groupStart]:idx[groupStart+1]]) == url {
			if !record(idx[0], idx[1]) {
				return 0, 0, false
			}
		}
	}
	if !found {
		return 0, 0, false
	}
	return utf8.RuneCountInString(content[:byteStart]), utf8.RuneCountInString(content[:byteEnd]), true
}
