package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"golang.org/x/sync/errgroup"
)

const (
	// maxLongDocSegmentConcurrency bounds parallel LLM calls across segments of
	// a single long document so one oversized upload cannot monopolize the
	// synthesis model (mirrors maxCitationBatchConcurrency).
	maxLongDocSegmentConcurrency = 4

	// maxSummaryReduceRounds caps hierarchical reduction passes when segment
	// summaries collectively exceed maxContentForWiki, preventing runaway loops
	// if a model fails to condense intermediate outputs.
	maxSummaryReduceRounds = 4

	// segmentWrapperOverhead reserves rune budget for the <segment ...> wrapper
	// tags added around each segment summary during merge/reduce calls.
	segmentWrapperOverhead = 64

	// legacyMergedDetailsMaxRunes bounds combined fallback details across
	// segments on the legacy extraction path (used only when Pass 0 fails).
	legacyMergedDetailsMaxRunes = 2000
)

// splitWikiContentSegments partitions full document text into ordered segments
// whose rune length never exceeds maxRunes. Documents that already fit return a
// single-element slice unchanged (zero-copy fast path).
//
// Splitting prefers paragraph breaks (\n\n), then line/table-row breaks (\n),
// then sentence/whitespace boundaries, while keeping enriched <image>...</image>
// blocks intact and never stranding a Markdown table header from its separator.
// When a split lands mid-Markdown-table (common in parsed xlsx ledgers), the
// active two-line table header is carried onto the continuation segment so
// every segment preserves column semantics while staying within maxRunes.
func splitWikiContentSegments(content string, maxRunes int) []string {
	return splitWikiSegments(content, maxRunes, false)
}

const (
	wikiExtractionTargetRunes = 4096
	wikiExtractionMaxRunes    = 8192
	wikiExtractionOverlap     = 512
)

func splitWikiExtractionDocument(content string) []string {
	return splitWikiSegments(content, wikiExtractionMaxRunes, true)
}

func splitWikiSegments(content string, maxRunes int, candidates bool) []string {
	if maxRunes <= 0 || utf8.RuneCountInString(content) <= maxRunes {
		return []string{content}
	}

	var segments []string
	remaining := content
	carriedHeader := ""

	for len(remaining) > 0 {
		carriedRunes := utf8.RuneCountInString(carriedHeader)
		if carriedRunes > 0 && carriedRunes > maxRunes/4 {
			carriedHeader = ""
			carriedRunes = 0
		}
		if carriedHeader != "" {
			// Strip leading blank lines before prepending the carried table
			// header so separator + first data row stay a valid GFM table.
			remaining = strings.TrimLeft(remaining, "\r\n")
			if len(remaining) == 0 {
				break
			}
		}

		budget := maxRunes - carriedRunes
		if budget < 1 {
			budget = maxRunes
			carriedHeader = ""
		}

		prefixEnd := byteOffsetAtRunes(remaining, budget)
		if prefixEnd >= len(remaining) {
			segments = append(segments, carriedHeader+remaining)
			break
		}

		heading := false
		if candidates {
			prefixEnd, heading = candidateBoundary(remaining, prefixEnd, carriedRunes)
		}
		cut := prefixEnd
		if !heading {
			cut = chooseSegmentCut(remaining, prefixEnd)
		}
		cut = pullBackBetweenTableHeaderAndSep(remaining, cut)
		chunk := carriedHeader + remaining[:cut]
		segments = append(segments, chunk)
		remaining = remaining[cut:]

		carriedHeader = ""
		if maxRunes >= 8 && startsWithTableDataRow(remaining) {
			if hdr := trailingMarkdownTableHeader(chunk); hdr != "" &&
				utf8.RuneCountInString(hdr)+1 <= maxRunes/4 {
				carriedHeader = hdr + "\n"
			}
		}
	}

	if candidates {
		// Apply overlap after splitting so it never shifts later boundaries.
		for i := len(segments) - 1; i > 0; i-- {
			prev, next := segments[i-1], segments[i]
			if startsWikiHeading(next) || startsWithTableDataRow(next) {
				continue
			}
			n := min(wikiExtractionOverlap, maxRunes-utf8.RuneCountInString(next))
			if n <= 0 {
				continue
			}
			runes := []rune(prev)
			suffix := string(runes[max(0, len(runes)-n):])
			if strings.ContainsAny(suffix, "|<>") || strings.ContainsAny(next[:min(len(next), 64)], "|<>") {
				continue
			}
			segments[i] = suffix + next
		}
	}
	return segments
}

func startsWikiHeading(s string) bool {
	line, _, _ := strings.Cut(s, "\n")
	line = strings.TrimSpace(line)
	n := len(line) - len(strings.TrimLeft(line, "#"))
	return n >= 1 && n <= 6 && n < len(line) && (line[n] == ' ' || line[n] == '\t')
}

// Prefer topic boundaries, but let a complete enriched image use the hard
// limit when it spans the target. The common splitter handles table headers.
func candidateBoundary(s string, limit, header int) (int, bool) {
	target := byteOffsetAtRunes(s, wikiExtractionTargetRunes-header)
	spans, open := findOuterImageSpans(s, limit)
	minPos := byteOffsetAtRunes(s, wikiExtractionTargetRunes/2)
	fence := ""
	for pos := 0; pos <= limit; {
		line, _, _ := strings.Cut(s[pos:], "\n")
		trim := strings.TrimSpace(line)
		if !posInsideAnySpan(pos, spans) && (open < 0 || pos < open) {
			if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
				if fence == "" {
					fence = trim[:3]
				} else if strings.HasPrefix(trim, fence) {
					fence = ""
				}
			} else if fence == "" && pos >= minPos && startsWikiHeading(line) {
				return pos, true
			}
		}
		pos += len(line) + 1
	}
	if posInsideAnySpan(target, spans) || open >= 0 && open < target {
		return limit, false
	}
	return min(target, limit), false
}

// byteOffsetAtRunes returns the byte index after at most maxRunes runes in s.
func byteOffsetAtRunes(s string, maxRunes int) int {
	if maxRunes <= 0 {
		return 0
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return i
		}
		count++
	}
	return len(s)
}

// findOuterImageSpans scans full for outer <image ...>...</image> blocks whose
// opening tag begins before limit. Checking against full (rather than a sliced
// prefix) also catches a limit that lands partway through "<image" itself. Only
// "<image" followed by whitespace or '>' matches as an outer open tag, so inner
// child tags (<image_original>, <image_caption>, <image_ocr>) and <images> are
// never mistaken for an outer block boundary.
func findOuterImageSpans(full string, limit int) (spans [][2]int, unclosedStart int) {
	unclosedStart = -1
	const openPrefix = "<image"
	const closeTag = "</image>"

	pos := 0
	for pos < limit {
		rel := strings.Index(full[pos:], openPrefix)
		if rel < 0 {
			break
		}
		openIdx := pos + rel
		if openIdx >= limit {
			break
		}
		afterIdx := openIdx + len(openPrefix)
		if afterIdx >= len(full) {
			unclosedStart = openIdx
			break
		}
		next := full[afterIdx]
		if next != ' ' && next != '\t' && next != '\n' && next != '\r' && next != '>' {
			pos = afterIdx
			continue
		}
		closeRel := strings.Index(full[afterIdx:], closeTag)
		if closeRel < 0 {
			unclosedStart = openIdx
			break
		}
		closeEnd := afterIdx + closeRel + len(closeTag)
		if closeEnd > limit {
			unclosedStart = openIdx
			break
		}
		spans = append(spans, [2]int{openIdx, closeEnd})
		pos = closeEnd
	}
	return spans, unclosedStart
}

func posInsideAnySpan(pos int, spans [][2]int) bool {
	for _, sp := range spans {
		if pos <= sp[0] {
			return false
		}
		if pos < sp[1] {
			return true
		}
	}
	return false
}

// lastSafeSepCut returns the rightmost byte cut immediately after sep within
// window[minCut:windowEnd] that does not land strictly inside any protected
// span, or -1 if none exists.
func lastSafeSepCut(window, sep string, minCut int, spans [][2]int) int {
	searchEnd := len(window)
	for searchEnd > minCut {
		idx := strings.LastIndex(window[:searchEnd], sep)
		if idx < minCut {
			return -1
		}
		cut := idx + len(sep)
		if !posInsideAnySpan(cut, spans) {
			return cut
		}
		searchEnd = idx
	}
	return -1
}

// chooseSegmentCut selects a clean UTF-8 byte boundary in (0, maxBytes] within
// s, preferring paragraph breaks, line breaks, sentence endings, and whitespace,
// while never slicing inside an enriched <image ...>...</image> block unless a
// single block by itself exceeds maxBytes.
func chooseSegmentCut(s string, maxBytes int) int {
	if maxBytes >= len(s) {
		return len(s)
	}
	if maxBytes <= 0 {
		return 0
	}

	windowEnd := maxBytes
	spans, unclosedImg := findOuterImageSpans(s, windowEnd)
	backedOutOfImage := false
	if unclosedImg > 0 {
		windowEnd = unclosedImg
		backedOutOfImage = true
	}
	window := s[:windowEnd]

	minCut := windowEnd / 2
	if minCut < 1 {
		minCut = 1
	}

	if cut := lastSafeSepCut(window, "\n\n", minCut, spans); cut > 0 {
		return cut
	}
	if cut := lastSafeSepCut(window, "\n", minCut, spans); cut > 0 {
		return cut
	}
	if backedOutOfImage {
		// Backing up to the start of an unclosed <image ...> block is already a
		// clean block boundary even when no safe newline precedes it.
		return windowEnd
	}

	// Fall back to sentence-ending punctuation or whitespace in [minCut, windowEnd].
	bestSpace := -1
	for pos := windowEnd; pos > minCut; {
		r, size := utf8.DecodeLastRuneInString(window[:pos])
		if size == 0 {
			break
		}
		nextByte := pos
		pos -= size
		if posInsideAnySpan(nextByte, spans) {
			continue
		}
		switch r {
		case '。', '！', '？', '；':
			return nextByte
		case '.', '!', '?', ';':
			if nextByte == len(s) || unicode.IsSpace(firstRuneOf(s[nextByte:])) {
				return nextByte
			}
		default:
			if bestSpace < 0 && unicode.IsSpace(r) {
				bestSpace = nextByte
			}
		}
	}
	if bestSpace > 0 {
		return bestSpace
	}
	return windowEnd
}

// pullBackBetweenTableHeaderAndSep avoids stranding a Markdown table header row
// at the end of a segment when the next segment begins with its | --- |
// separator row; pulling the cut back to the start of the header row keeps the
// header + separator pair intact at the top of the next segment.
func pullBackBetweenTableHeaderAndSep(s string, cut int) int {
	if cut <= 0 || cut >= len(s) {
		return cut
	}
	next := strings.TrimLeft(s[cut:], "\r\n")
	if next == "" {
		return cut
	}
	firstNext, _, _ := strings.Cut(next, "\n")
	if !isMarkdownTableSeparator(firstNext) {
		return cut
	}
	head := strings.TrimRight(s[:cut], "\r\n")
	if head == "" {
		return cut
	}
	lineStart := strings.LastIndexByte(head, '\n') + 1
	lastLine := head[lineStart:]
	if lineStart > 0 && isMarkdownTableLine(lastLine) && !isMarkdownTableSeparator(lastLine) {
		return lineStart
	}
	return cut
}

func firstRuneOf(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

func isMarkdownTableLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	return strings.Contains(trimmed, "|")
}

func isMarkdownTableSeparator(line string) bool {
	if !isMarkdownTableLine(line) {
		return false
	}
	trimmed := strings.TrimSpace(line)
	inner := strings.Trim(trimmed, "|")
	cells := strings.Split(inner, "|")
	// Require at least two columns for pipe-less GFM separators ("--- | ---")
	// or an outer-piped single-column separator ("| --- |").
	if len(cells) < 2 && (!strings.HasPrefix(trimmed, "|") || !strings.HasSuffix(trimmed, "|")) {
		return false
	}
	hasDash := false
	for _, cell := range cells {
		c := strings.TrimSpace(cell)
		if c == "" {
			return false
		}
		cellDash := false
		for _, r := range c {
			switch r {
			case '-':
				cellDash = true
				hasDash = true
			case ':', ' ', '\t':
			default:
				return false
			}
		}
		if !cellDash {
			return false
		}
	}
	return hasDash
}

// trailingMarkdownTableHeader returns "header\nseparator" if chunk ends inside
// an active Markdown table, or "" otherwise. It skips blank lines introduced
// between merged chunks and multiline <image>...</image> blocks inside table
// cells, stopping at the nearest header + separator pair or any intervening
// non-table prose line.
func trailingMarkdownTableHeader(chunk string) string {
	trimmed := strings.TrimRight(chunk, "\r\n \t")
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 2 || !isMarkdownTableLine(lines[len(lines)-1]) {
		return ""
	}
	inImageBlock := false
	for i := len(lines) - 1; i >= 1; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if inImageBlock {
			if hasOuterImageOpen(line) {
				inImageBlock = false
			}
			continue
		}
		if strings.Contains(line, "</image>") && !hasOuterImageOpen(line) {
			inImageBlock = true
			continue
		}
		if !isMarkdownTableLine(line) {
			return ""
		}
		if isMarkdownTableSeparator(line) {
			if isMarkdownTableLine(lines[i-1]) && !isMarkdownTableSeparator(lines[i-1]) {
				return lines[i-1] + "\n" + lines[i]
			}
			return ""
		}
	}
	return ""
}

func hasOuterImageOpen(line string) bool {
	pos := 0
	for pos < len(line) {
		rel := strings.Index(line[pos:], "<image")
		if rel < 0 {
			return false
		}
		after := pos + rel + len("<image")
		if after >= len(line) {
			return false
		}
		next := line[after]
		if next == ' ' || next == '\t' || next == '>' {
			return true
		}
		pos = after
	}
	return false
}

// startsWithTableDataRow reports whether s begins with a Markdown table data
// row (rather than prose or a fresh table header + separator pair).
func startsWithTableDataRow(s string) bool {
	s = strings.TrimLeft(s, "\r\n")
	if s == "" {
		return false
	}
	first, rest, hasSecond := strings.Cut(s, "\n")
	if !isMarkdownTableLine(first) || isMarkdownTableSeparator(first) {
		return false
	}
	if hasSecond {
		second, _, _ := strings.Cut(rest, "\n")
		if isMarkdownTableSeparator(second) {
			return false
		}
	}
	return true
}

// formatPreviousSlugs formats prior entity/concept slugs deterministically for
// Pass 0 and legacy extraction prompts so multi-segment calls share stable text.
func formatPreviousSlugs(oldPageSlugs map[string]bool) string {
	if len(oldPageSlugs) == 0 {
		return "(none — this is a new document)"
	}
	slugs := make([]string, 0, len(oldPageSlugs))
	for slug := range oldPageSlugs {
		if strings.HasPrefix(slug, "entity/") || strings.HasPrefix(slug, "concept/") {
			slugs = append(slugs, slug)
		}
	}
	if len(slugs) == 0 {
		return "(none — this is a new document)"
	}
	sort.Strings(slugs)
	var sb strings.Builder
	for _, slug := range slugs {
		fmt.Fprintf(&sb, "- %s\n", slug)
	}
	return sb.String()
}

// formatSegmentForExtraction labels a segment with its position when a document
// spans multiple segments; single-segment documents pass through unmodified.
func formatSegmentForExtraction(seg string, index, total int) string {
	if total <= 1 {
		return seg
	}
	return fmt.Sprintf("[Document Part %d of %d]\n\n%s", index+1, total, seg)
}

// extractCombinedAcrossSegments executes an extraction prompt across every
// document segment and merges the resulting entities and concepts in segment
// order. Single-segment documents run inline with zero goroutine overhead.
//
// Any LLM or context error aborts immediately (never masking auth/rate-limit
// failures or cancellation). If a segment returns malformed JSON and a
// fallbackOne callback is supplied (Pass 0), that specific segment is retried
// with fallbackOne so healthy sibling segments keep chunk-cited extraction while
// no segment is silently dropped; if the segment fallback also fails (or no
// fallback is supplied), an error is returned.
func (s *wikiIngestService) extractCombinedAcrossSegments(
	ctx context.Context,
	segments []string,
	oldPageSlugs map[string]bool,
	combineDetails bool,
	runOne func(ctx context.Context, segContent string) (string, error),
	fallbackOne func(ctx context.Context, segContent string) (string, error),
) ([]extractedItem, []extractedItem, error) {
	if len(segments) == 0 {
		return nil, nil, nil
	}

	if len(segments) == 1 {
		raw, err := runOne(ctx, segments[0])
		if err != nil {
			return nil, nil, err
		}
		var result combinedExtraction
		cleaned := cleanLLMJSON(raw)
		if err := json.Unmarshal([]byte(cleaned), &result); err != nil {
			logger.Warnf(ctx, "wiki ingest: failed to parse extraction JSON: %v\nRaw: %s", err, cleaned)
			return nil, nil, fmt.Errorf("parse extraction JSON: %w", err)
		}
		return result.Entities, result.Concepts, nil
	}

	perSeg := make([]combinedExtraction, len(segments))
	parseErrs := make([]error, len(segments))

	eg, ectx := errgroup.WithContext(ctx)
	eg.SetLimit(maxLongDocSegmentConcurrency)

	for i, seg := range segments {
		idx := i
		segContent := formatSegmentForExtraction(seg, i, len(segments))
		eg.Go(func() error {
			if err := ectx.Err(); err != nil {
				return err
			}
			raw, err := runOne(ectx, segContent)
			if err != nil {
				return err
			}
			cleaned := cleanLLMJSON(raw)
			var parsed combinedExtraction
			if jerr := json.Unmarshal([]byte(cleaned), &parsed); jerr != nil {
				logger.Warnf(ectx,
					"wiki ingest: extraction segment %d/%d JSON parse failed: %v\nRaw: %s",
					idx+1, len(segments), jerr, cleaned)
				if fallbackOne == nil {
					return fmt.Errorf("parse extraction JSON (segment %d/%d): %w", idx+1, len(segments), jerr)
				}
				parseErrs[idx] = jerr
				return nil
			}
			perSeg[idx] = parsed
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, nil, err
	}

	// Collect segments whose primary parse failed. If EVERY segment failed,
	// return immediately so mapOneDocument switches cleanly to the legacy path
	// without double-running fallback calls here.
	var failedIdxs []int
	for i, pe := range parseErrs {
		if pe != nil {
			failedIdxs = append(failedIdxs, i)
		}
	}
	if len(failedIdxs) == len(segments) {
		return nil, nil, fmt.Errorf(
			"parse extraction JSON (all %d segments failed): %w",
			len(segments), parseErrs[failedIdxs[0]],
		)
	}
	if len(failedIdxs) > 0 {
		fg, fctx := errgroup.WithContext(ctx)
		fg.SetLimit(maxLongDocSegmentConcurrency)
		for _, failedIdx := range failedIdxs {
			idx := failedIdx
			segContent := formatSegmentForExtraction(segments[idx], idx, len(segments))
			fg.Go(func() error {
				if err := fctx.Err(); err != nil {
					return err
				}
				// Stop scheduling on failure, but drain started requests before the
				// legacy pass can coalesce with a canceled call for the same segment.
				raw, err := fallbackOne(ctx, segContent)
				if err != nil {
					return err
				}
				cleaned := cleanLLMJSON(raw)
				var parsed combinedExtraction
				if jerr := json.Unmarshal([]byte(cleaned), &parsed); jerr != nil {
					logger.Warnf(fctx,
						"wiki ingest: fallback extraction segment %d/%d JSON parse failed: %v\nRaw: %s",
						idx+1, len(segments), jerr, cleaned)
					return fmt.Errorf(
						"parse fallback extraction JSON (segment %d/%d): %w",
						idx+1, len(segments), jerr,
					)
				}
				perSeg[idx] = parsed
				return nil
			})
		}
		if err := fg.Wait(); err != nil {
			return nil, nil, err
		}
	}

	entities, concepts := mergeSegmentedExtractions(perSeg, combineDetails, oldPageSlugs)
	return entities, concepts, nil
}

// mergeSegmentedExtractions folds per-segment extractions in deterministic
// order, deduplicating transitively by both slug and normalized title identity
// so cross-type drifts (entity/X vs concept/X) and alternate romanizations for
// the same title converge before deduplicateExtractedBatch. When collapsing two
// slugs for the same title, a slug present in oldPageSlugs wins to preserve
// reparse continuity.
func mergeSegmentedExtractions(
	results []combinedExtraction,
	combineDetails bool,
	oldPageSlugs map[string]bool,
) ([]extractedItem, []extractedItem) {
	type mergedEntry struct {
		kind string // "" marks a tombstoned entry absorbed into another
		item extractedItem
	}
	var entries []mergedEntry
	bySlug := make(map[string]int)
	byIdentity := make(map[string]int)

	repoint := func(fromIdx, toIdx int) {
		for k, v := range bySlug {
			if v == fromIdx {
				bySlug[k] = toIdx
			}
		}
		for k, v := range byIdentity {
			if v == fromIdx {
				byIdentity[k] = toIdx
			}
		}
	}

	mergeInto := func(dstIdx int, src extractedItem, srcKind string) {
		entry := &entries[dstIdx]
		merged := mergeSegmentItem(entry.item, src, combineDetails)
		if merged.Slug != src.Slug && oldPageSlugs[src.Slug] && !oldPageSlugs[merged.Slug] {
			merged.Slug = src.Slug
			entry.kind = srcKind
		}
		entry.item = merged
		bySlug[src.Slug] = dstIdx
		bySlug[merged.Slug] = dstIdx
		if id := normalizeWikiIdentityTitle(src.Name); id != "" {
			byIdentity[id] = dstIdx
		}
		if id := normalizeWikiIdentityTitle(merged.Name); id != "" {
			byIdentity[id] = dstIdx
		}
	}

	fold := func(item extractedItem, kind string) {
		item.Slug = strings.TrimSpace(item.Slug)
		item.Name = strings.TrimSpace(item.Name)
		if item.Slug == "" || item.Name == "" {
			return
		}
		identity := normalizeWikiIdentityTitle(item.Name)

		slugIdx, hasSlug := bySlug[item.Slug]
		identIdx, hasIdent := -1, false
		if identity != "" {
			identIdx, hasIdent = byIdentity[identity]
		}

		switch {
		case hasSlug && hasIdent && slugIdx != identIdx:
			// Transitive bridge: item's slug matches one entry and its
			// normalized title matches another — collapse both into the earlier
			// index so no duplicate survives.
			keep, drop := slugIdx, identIdx
			if drop < keep {
				keep, drop = drop, keep
			}
			dropped := entries[drop]
			entries[drop].kind = ""
			repoint(drop, keep)
			mergeInto(keep, dropped.item, dropped.kind)
			mergeInto(keep, item, kind)
		case hasSlug:
			mergeInto(slugIdx, item, kind)
		case hasIdent:
			mergeInto(identIdx, item, kind)
		default:
			idx := len(entries)
			entries = append(entries, mergedEntry{kind: kind, item: item})
			bySlug[item.Slug] = idx
			if identity != "" {
				byIdentity[identity] = idx
			}
		}
	}

	for _, r := range results {
		for _, e := range r.Entities {
			fold(e, "entity")
		}
		for _, c := range r.Concepts {
			fold(c, "concept")
		}
	}

	var entities, concepts []extractedItem
	for _, entry := range entries {
		switch entry.kind {
		case "entity":
			entities = append(entities, entry.item)
		case "concept":
			concepts = append(concepts, entry.item)
		}
	}
	return entities, concepts
}

func mergeSegmentItem(dst, src extractedItem, combineDetails bool) extractedItem {
	oldDetails := strings.TrimSpace(dst.Details)
	merged := mergeExtractedIdentity(dst, src)
	if !combineDetails {
		return merged
	}
	newDetails := strings.TrimSpace(src.Details)
	if oldDetails == "" || newDetails == "" || strings.Contains(oldDetails, newDetails) {
		return merged
	}
	if strings.Contains(newDetails, oldDetails) {
		merged.Details = newDetails
		return merged
	}
	combined := oldDetails + "\n" + newDetails
	if utf8.RuneCountInString(combined) > legacyMergedDetailsMaxRunes {
		combined = combined[:byteOffsetAtRunes(combined, legacyMergedDetailsMaxRunes)]
	}
	merged.Details = combined
	return merged
}

// generateDocumentSummary creates the wiki summary page for a document.
// Single-segment documents use WikiSummaryPrompt directly (zero extra cost).
// Multi-segment documents map each segment into a coverage-preserving summary
// in parallel, hierarchically reduce if intermediate summaries still exceed
// maxContentForWiki, and synthesize the final summary page via
// WikiSummaryMergePrompt so tail sections are never silently dropped.
func (s *wikiIngestService) generateDocumentSummary(
	ctx context.Context,
	chatModel chat.Chat,
	segments []string,
	lang, slugListing string,
	batchCtx *WikiBatchContext,
) (string, int, error) {
	if len(segments) == 0 {
		return "", 0, errors.New("generate summary: empty document segments")
	}
	contentInstructions := ""
	if batchCtx != nil {
		contentInstructions = batchCtx.ContentInstructions
	}

	if len(segments) == 1 {
		res, err := s.generateWithTemplateResult(ctx, chatModel, agent.WikiSummaryPrompt, map[string]string{
			"Content":            segments[0],
			"Language":           lang,
			"ExtractedSlugs":     slugListing,
			"CustomInstructions": contentInstructions,
			"InstructionScope":   "wiki_content",
		})
		if err != nil {
			return "", 0, err
		}
		if err := validateSummaryLLMResult("document summary", res); err != nil {
			return "", 0, err
		}
		return res.Content, 0, nil
	}

	parts, err := s.summarizeDocumentSegments(ctx, chatModel, segments, lang, slugListing, contentInstructions)
	if err != nil {
		return "", 0, err
	}

	// Hierarchically condense intermediate summaries only when their combined
	// size exceeds maxContentForWiki (ultra-long documents with many segments).
	reduceRounds := 0
	for reduceRounds < maxSummaryReduceRounds {
		formatted := formatSummarySegments(parts)
		if utf8.RuneCountInString(formatted) <= maxContentForWiki {
			break
		}
		// If individual parts are each > half the window so neighbors cannot
		// pack together without pre-truncating tails, ask the model to condense
		// those oversized parts first so tail facts survive into merge.
		if anyPartExceedsHalfBudget(parts, maxContentForWiki) && reduceRounds == 0 {
			logger.Infof(ctx,
				"wiki ingest: condensing oversized segment summaries before grouping (%d parts)",
				len(parts))
			parts, err = s.condenseOversizedSummaryParts(
				ctx, chatModel, parts, maxContentForWiki/2-segmentWrapperOverhead,
				lang, slugListing, contentInstructions,
			)
			if err != nil {
				return "", reduceRounds, err
			}
			reduceRounds++
			continue
		}
		groups := groupSummaryPartsForReduce(parts, maxContentForWiki)
		if len(groups) <= 1 {
			break
		}
		logger.Infof(ctx,
			"wiki ingest: condensing %d segment summaries into %d intermediate groups (round %d)",
			len(parts), len(groups), reduceRounds+1)
		groupInputs := make([]string, len(groups))
		for i, g := range groups {
			groupInputs[i] = formatSummarySegments(g)
		}
		parts, err = s.summarizeDocumentSegments(
			ctx, chatModel, groupInputs, lang, slugListing, contentInstructions,
		)
		if err != nil {
			return "", reduceRounds, err
		}
		reduceRounds++
	}

	mergedInput := formatSummarySegmentsBounded(parts, maxContentForWiki)
	finalRes, err := s.generateWithTemplateResult(ctx, chatModel, agent.WikiSummaryMergePrompt, map[string]string{
		"SegmentSummaries":   mergedInput,
		"TotalParts":         strconv.Itoa(len(parts)),
		"Language":           lang,
		"ExtractedSlugs":     slugListing,
		"CustomInstructions": contentInstructions,
		"InstructionScope":   "wiki_content",
	})
	if err != nil {
		return "", reduceRounds + 1, err
	}
	if err := validateSummaryLLMResult("merged summary", finalRes); err != nil {
		return "", reduceRounds + 1, err
	}
	return finalRes.Content, reduceRounds + 1, nil
}

func validateSummaryLLMResult(label string, res wikiTemplateResult) error {
	if isLengthStopFinishReason(res.FinishReason) {
		return fmt.Errorf("%s truncated at completion budget (finish_reason=%s)", label, res.FinishReason)
	}
	if strings.TrimSpace(res.Content) == "" {
		return fmt.Errorf("%s returned empty content", label)
	}
	return nil
}

func anyPartExceedsHalfBudget(parts []string, maxRunes int) bool {
	threshold := maxRunes/2 - segmentWrapperOverhead
	for _, p := range parts {
		if utf8.RuneCountInString(p) > threshold {
			return true
		}
	}
	return false
}

// condenseOversizedSummaryParts asks the model to condense individual segment
// summaries that exceed threshold without dropping their tail before grouping.
func (s *wikiIngestService) condenseOversizedSummaryParts(
	ctx context.Context,
	chatModel chat.Chat,
	parts []string,
	threshold int,
	lang, slugListing, contentInstructions string,
) ([]string, error) {
	out := append([]string(nil), parts...)
	totalStr := strconv.Itoa(len(parts))

	eg, ectx := errgroup.WithContext(ctx)
	eg.SetLimit(maxLongDocSegmentConcurrency)

	for i, p := range parts {
		if utf8.RuneCountInString(p) <= threshold {
			continue
		}
		idx := i
		body := p
		eg.Go(func() error {
			if err := ectx.Err(); err != nil {
				return err
			}
			// If a single part itself exceeds maxContentForWiki, recursively
			// split and condense it rather than slicing off its tail.
			subSegs := splitWikiContentSegments(body, maxContentForWiki)
			if len(subSegs) > 1 {
				subParts, err := s.summarizeDocumentSegments(
					ectx, chatModel, subSegs, lang, slugListing, contentInstructions,
				)
				if err != nil {
					return err
				}
				body = formatSummarySegmentsBounded(subParts, maxContentForWiki)
			}
			res, err := s.generateWithTemplateResult(ectx, chatModel, agent.WikiSummarySegmentPrompt, map[string]string{
				"Content":            body,
				"PartIndex":          strconv.Itoa(idx + 1),
				"TotalParts":         totalStr,
				"Language":           lang,
				"ExtractedSlugs":     slugListing,
				"CustomInstructions": contentInstructions,
				"InstructionScope":   "wiki_content",
			})
			if err != nil {
				return fmt.Errorf("condense segment %d/%d: %w", idx+1, len(parts), err)
			}
			label := fmt.Sprintf("condense segment %d/%d", idx+1, len(parts))
			if err := validateSummaryLLMResult(label, res); err != nil {
				return err
			}
			out[idx] = strings.TrimSpace(res.Content)
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *wikiIngestService) summarizeDocumentSegments(
	ctx context.Context,
	chatModel chat.Chat,
	inputs []string,
	lang, slugListing, contentInstructions string,
) ([]string, error) {
	parts := make([]string, len(inputs))
	totalStr := strconv.Itoa(len(inputs))

	eg, ectx := errgroup.WithContext(ctx)
	eg.SetLimit(maxLongDocSegmentConcurrency)

	for i, seg := range inputs {
		idx := i
		segContent := seg
		eg.Go(func() error {
			if err := ectx.Err(); err != nil {
				return err
			}
			res, err := s.generateWithTemplateResult(ectx, chatModel, agent.WikiSummarySegmentPrompt, map[string]string{
				"Content":            segContent,
				"PartIndex":          strconv.Itoa(idx + 1),
				"TotalParts":         totalStr,
				"Language":           lang,
				"ExtractedSlugs":     slugListing,
				"CustomInstructions": contentInstructions,
				"InstructionScope":   "wiki_content",
			})
			if err != nil {
				return fmt.Errorf("segment %d/%d: %w", idx+1, len(inputs), err)
			}
			if err := validateSummaryLLMResult(fmt.Sprintf("segment %d/%d", idx+1, len(inputs)), res); err != nil {
				return err
			}
			parts[idx] = strings.TrimSpace(res.Content)
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}
	return parts, nil
}

func formatSummarySegments(parts []string) string {
	var sb strings.Builder
	total := len(parts)
	for i, p := range parts {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		fmt.Fprintf(&sb, "<segment part=\"%d\" total=\"%d\">\n%s\n</segment>", i+1, total, strings.TrimSpace(p))
	}
	return sb.String()
}

// formatSummarySegmentsBounded formats parts for the final merge call, capping
// each part proportionally only if intermediate reduction could not shrink the
// combined summaries below maxRunes (e.g. a pathological model repeating text).
func formatSummarySegmentsBounded(parts []string, maxRunes int) string {
	formatted := formatSummarySegments(parts)
	if maxRunes <= 0 || len(parts) == 0 || utf8.RuneCountInString(formatted) <= maxRunes {
		return formatted
	}
	perPart := (maxRunes / len(parts)) - segmentWrapperOverhead
	if perPart < 64 {
		perPart = 64
	}
	trimmed := make([]string, len(parts))
	for i, p := range parts {
		trimmed[i] = trimStringToRunes(strings.TrimSpace(p), perPart)
	}
	return formatSummarySegments(trimmed)
}

// groupSummaryPartsForReduce packs ordered segment summaries into groups whose
// formatted size stays within maxRunes while guaranteeing strict reduction in
// count whenever len(parts) >= 2.
func groupSummaryPartsForReduce(parts []string, maxRunes int) [][]string {
	if len(parts) <= 1 {
		return [][]string{parts}
	}

	var groups [][]string
	var cur []string
	curRunes := 0

	singleCap := maxRunes - segmentWrapperOverhead
	if singleCap < 64 {
		singleCap = 64
	}
	for _, p := range parts {
		p = trimStringToRunes(strings.TrimSpace(p), singleCap)
		pRunes := utf8.RuneCountInString(p) + segmentWrapperOverhead
		if len(cur) > 0 && curRunes+pRunes > maxRunes {
			groups = append(groups, cur)
			cur = nil
			curRunes = 0
		}
		cur = append(cur, p)
		curRunes += pRunes
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}

	// If individual segment summaries were each > maxRunes/2 so greedy packing
	// couldn't combine any neighbors, pair adjacent parts with bounded per-part
	// trimming so each reduction round halves the part count and converges.
	if len(groups) >= len(parts) {
		perPart := (maxRunes / 2) - segmentWrapperOverhead
		if perPart < 64 {
			perPart = 64
		}
		paired := make([][]string, 0, (len(parts)+1)/2)
		for i := 0; i < len(parts); i += 2 {
			end := i + 2
			if end > len(parts) {
				end = len(parts)
			}
			pair := make([]string, 0, end-i)
			for _, p := range parts[i:end] {
				pair = append(pair, trimStringToRunes(strings.TrimSpace(p), perPart))
			}
			paired = append(paired, pair)
		}
		return paired
	}
	return groups
}

func trimStringToRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	cut := chooseSegmentCut(s, byteOffsetAtRunes(s, maxRunes))
	if cut <= 0 {
		cut = byteOffsetAtRunes(s, maxRunes)
	}
	return strings.TrimSpace(s[:cut])
}
