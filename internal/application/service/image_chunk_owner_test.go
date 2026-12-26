package service

import (
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestImageChunkOwnerUsesExactTargets(t *testing.T) {
	chunks := []types.ParsedChunk{
		{
			ChunkID: "first",
			Content: "unrelated",
		},
		{
			ChunkID: "prefix",
			Content: "![image](resource://abc-more)",
		},
		{
			ChunkID: "actual",
			Content: "![image](resource://abc)",
		},
	}
	require.Equal(t, "actual", imageChunkOwner("resource://abc", chunks))
	require.Empty(t, imageChunkOwner("resource://missing", chunks))
	require.Empty(t, imageChunkOwner("", chunks))
	require.Empty(t,
		imageChunkOwner("resource://abc",
			append(chunks,
				types.ParsedChunk{
					ChunkID: "duplicate",
					Content: "![same](resource://abc)",
				})))
	require.Empty(t,
		imageChunkOwner("resource://abc",
			[]types.ParsedChunk{{
				ChunkID: "prose",
				Content: "resource://abc",
			}}))
}

func TestImageChunkOwnerResolvesSingleOccurrenceAcrossOverlap(t *testing.T) {
	// Simulate two adjacent chunks overlapping on the exact same multibyte text
	// and Markdown image occurrence.
	prefix := "第一节：系统架构概览。\n"
	shared := "示意图如下：\n![diagram](resource://overlap-img)\n"
	suffix := "后续步骤说明。"

	c1 := prefix + shared
	c2 := shared + suffix
	c1End := utf8.RuneCountInString(c1)
	c2Start := utf8.RuneCountInString(prefix)
	c2End := c2Start + utf8.RuneCountInString(c2)

	chunks := []types.ParsedChunk{
		{ChunkID: "chunk-1", Seq: 1, Start: 0, End: c1End, Content: c1},
		{ChunkID: "chunk-2", Seq: 2, Start: c2Start, End: c2End, Content: c2},
	}
	require.Equal(t, "chunk-1", imageChunkOwner("resource://overlap-img", chunks))

	// Reversed slice order still picks the earliest source chunk.
	reversed := []types.ParsedChunk{chunks[1], chunks[0]}
	require.Equal(t, "chunk-1", imageChunkOwner("resource://overlap-img", reversed))
}

func TestImageChunkOwnerResolvesHTMLImageAcrossOverlap(t *testing.T) {
	prefix := "First section intro.\n"
	shared := `<img alt="screenshot" src="resource://html-overlap">` + "\n"
	suffix := "Second section details."

	c1 := prefix + shared
	c2 := shared + suffix
	c2Start := utf8.RuneCountInString(prefix)
	chunks := []types.ParsedChunk{
		{ChunkID: "c1", Seq: 1, Start: 0, End: utf8.RuneCountInString(c1), Content: c1},
		{
			ChunkID: "c2",
			Seq:     2,
			Start:   c2Start,
			End:     c2Start + utf8.RuneCountInString(c2),
			Content: c2,
		},
	}
	require.Equal(t, "c1", imageChunkOwner("resource://html-overlap", chunks))
}

func TestImageChunkOwnerLeavesDistinctRepeatedOccurrencesUnattached(t *testing.T) {
	// Same image URL placed at two different positions in the document (e.g. a
	// repeated logo or reused diagram) must still stay unattached.
	c1 := "Chapter 1\n![logo](resource://logo)\nBody"
	c2 := "Chapter 2\n![logo](resource://logo)\nBody"
	c1End := utf8.RuneCountInString(c1)
	chunks := []types.ParsedChunk{
		{ChunkID: "c1", Seq: 1, Start: 0, End: c1End, Content: c1},
		{ChunkID: "c2", Seq: 2, Start: c1End, End: c1End + utf8.RuneCountInString(c2), Content: c2},
	}
	require.Empty(t, imageChunkOwner("resource://logo", chunks))

	// A chunk containing the same image URL twice is also not a unique occurrence.
	dupInChunk := "![a](resource://dup)\n![b](resource://dup)"
	overlap := "![b](resource://dup)\ntail"
	overlapStart := utf8.RuneCountInString("![a](resource://dup)\n")
	dupChunks := []types.ParsedChunk{
		{ChunkID: "d1", Seq: 1, Start: 0, End: utf8.RuneCountInString(dupInChunk), Content: dupInChunk},
		{
			ChunkID: "d2",
			Seq:     2,
			Start:   overlapStart,
			End:     overlapStart + utf8.RuneCountInString(overlap),
			Content: overlap,
		},
	}
	require.Empty(t, imageChunkOwner("resource://dup", dupChunks))

	// Shifted or missing coordinates (breaking End-Start == runeCount) stay unattached.
	shifted := []types.ParsedChunk{
		{ChunkID: "s1", Seq: 1, Start: 0, End: 10, Content: "![x](resource://shifted)"},
		{ChunkID: "s2", Seq: 2, Start: 0, End: 10, Content: "![x](resource://shifted)"},
	}
	require.Empty(t, imageChunkOwner("resource://shifted", shifted))
}
