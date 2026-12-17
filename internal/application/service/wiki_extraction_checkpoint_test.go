package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiCandidateLayout(t *testing.T) {
	first := strings.Repeat("甲", 3550) + "\n\n"
	second := "## Middle\n" + strings.Repeat("乙", 5000) + "\n"
	last := "## Tail\n" + strings.Repeat("丙", 4100)
	content := first + second + last
	require.Equal(t, []string{first, second, last}, splitWikiExtractionDocument(content))
	require.Equal(t, []string{content}, splitWikiContentSegments(content, maxContentForWiki))

	var source strings.Builder
	for i := range 20400 {
		source.WriteRune(rune(0x4e00 + i))
	}
	prose := source.String()
	parts := splitWikiExtractionDocument(prose)
	rebuilt := parts[0]
	for i, part := range parts[1:] {
		require.LessOrEqual(t, utf8.RuneCountInString(part), wikiExtractionMaxRunes)
		overlap := wikiExtractionOverlap
		if i == len(parts)-2 {
			// The last 8,112 characters leave room for only 80 characters of overlap.
			overlap = 80
		}
		require.True(t, strings.HasSuffix(rebuilt, string([]rune(part)[:overlap])))
		rebuilt += string([]rune(part)[overlap:])
	}
	require.Equal(t, prose, rebuilt)
}

func TestWikiCandidatesPreserveTableAndImage(t *testing.T) {
	header := "| item | value |\n| --- | --- |\n"
	image := "<image url=\"img\">\n<image_ocr>" + strings.Repeat("图", 1500) + "</image_ocr>\n</image>"
	text := strings.Repeat("文", 3500) + "\n" + image + "\n\n" + header + strings.Repeat("| x | y |\n", 1450)
	parts := splitWikiExtractionDocument(text)
	require.Greater(t, len(parts), 2)
	seen := 0
	for _, p := range parts {
		require.LessOrEqual(t, utf8.RuneCountInString(p), wikiExtractionMaxRunes)
		if strings.Contains(p, "<image") {
			require.Contains(t, p, image)
			seen++
		}
		if strings.Contains(p, "| x |") {
			require.Contains(t, p, header)
		}
	}
	require.Equal(t, 1, seen)
	require.Equal(t, 1450, strings.Count(strings.Join(parts, ""), "| x | y |"))
}

func TestWikiCandidatesResumeOnlyMissingParts(t *testing.T) {
	ctx := context.Background()
	var stored json.RawMessage
	save := func(_ context.Context, b json.RawMessage) error { stored = b; return nil }
	const good = `{"entities":[],"concepts":[]}`
	long := strings.Repeat("文", 6100)
	calls := 0
	call := func(_ context.Context, s string) (string, error) {
		calls++
		if s == long || calls == 4 {
			return "", context.DeadlineExceeded
		}
		return good, nil
	}
	run := resumeWikiCandidates(nil, "a", false, nil, call, save)
	_, err := run(ctx, "short")
	require.NoError(t, err)
	_, err = run(ctx, long)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	reload := func(signature string) candidateCall {
		var checkpoint wikiCandidateCheckpoint
		require.NoError(t, json.Unmarshal(stored, &checkpoint))
		return resumeWikiCandidates(&checkpoint, signature, true, nil, call, save)
	}
	run = reload("a")
	_, err = run(ctx, "short")
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	_, err = run(ctx, long)
	require.ErrorIs(t, err, errWikiCandidateCheckpoint)
	run = reload("a")
	_, err = run(ctx, long)
	require.NoError(t, err)
	require.Equal(t, 6, calls)
	_, err = reload("b")(ctx, "short")
	require.NoError(t, err)
	require.Equal(t, 7, calls)
}

func TestWikiCandidatesDoNotCacheInvalidOrUnsavedOutput(t *testing.T) {
	calls := 0
	failed := errors.New("claim lost")
	run := resumeWikiCandidates(nil, "a", false, nil, func(context.Context, string) (string, error) {
		calls++
		if calls == 1 {
			return `{"entities":[]}`, nil
		}
		return `{"entities":[],"concepts":[]}`, nil
	}, func(context.Context, json.RawMessage) error { return failed })
	for i := 0; i < 3; i++ {
		_, err := run(context.Background(), "part")
		require.ErrorIs(t, err, errWikiCandidateCheckpoint)
		if i > 0 {
			require.ErrorIs(t, err, failed)
		}
	}
	require.Equal(t, 3, calls)
}

func TestWikiCandidateRestartAcrossClaims(t *testing.T) {
	forWikiIngestProgressDBs(t, func(t *testing.T, db *gorm.DB) {
		svc := newWikiIngestProgressService(t, db)
		enqueueWikiIngestProgressDoc(t, svc, db, "article")
		ctx := context.Background()
		parts := []string{"part-A", "part-B", "part-C"}
		for attempt := 0; attempt < 2; attempt++ {
			svc = newWikiIngestProgressService(t, db)
			ops, ids, batch := claimWikiIngestProgress(t, svc, 1)
			docCtx := batch.meter(ctx, batch.claims[ids[0]])
			model := &longDocChatModel{handler: func(context.Context, string, string) (string, error) {
				return `{"entities":[],"concepts":[]}`, nil
			}}
			_, _, _, err := svc.extractCandidateSlugs(
				docCtx, model, wikiIngestProgressTestKB, parts, "English", nil, nil, ops[0].Candidates,
			)
			require.NoError(t, err)
			if attempt == 0 {
				require.Len(t, model.promptsFor("wiki_candidate_slug"), 3)
			} else {
				require.NotNil(t, ops[0].Candidates)
				require.Len(t, ops[0].Candidates.Parts, 3)
				require.Empty(t, model.promptsFor("wiki_candidate_slug"))
			}
			require.NoError(t, batch.release(ctx))
		}
	})
}
