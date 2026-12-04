package chunker

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// TokenBudgetLanguage is the configured estimation language, not a tokenizer.
func TokenBudgetLanguage(cfg SplitterConfig) string {
	if len(cfg.Languages) > 0 {
		return cfg.Languages[0]
	}
	return LangMixed
}

// EmbeddingRuneBudget is an approximate character allowance. A zero value
// disables the explicit allowance; it is not a model tokenizer guarantee.
func EmbeddingRuneBudget(cfg SplitterConfig) int {
	if cfg.TokenLimit <= 0 {
		return 0
	}
	return CharsForTokenLimit(cfg.TokenLimit, TokenBudgetLanguage(cfg))
}

// BudgetViolation describes a retained chunk that cannot fit without losing
// required context or cutting an indivisible technical token. Callers must
// reject embedding, retain the source and ask for a larger explicit allowance.
type BudgetViolation struct {
	Seq         int `json:"seq"`
	InputRunes  int `json:"input_runes"`
	BudgetRunes int `json:"budget_runes"`
}

// CheckEmbeddingBudget measures the complete configured input, including the
// caller's exact external prefix. It never edits or truncates source content.
func CheckEmbeddingBudget(chunks []Chunk, cfg SplitterConfig) []BudgetViolation {
	budget := EmbeddingRuneBudget(cfg)
	if budget == 0 {
		return nil
	}
	var violations []BudgetViolation
	for _, c := range chunks {
		n := runeLen(cfg.EmbeddingPrefix + c.EmbeddingContent())
		if n > budget {
			violations = append(violations, BudgetViolation{c.Seq, n, budget})
		}
	}
	return violations
}

type budgetTableRow struct {
	start, end  int
	header      string
	identity    string
	columns     []string
	text        []rune
	pipeOffsets []int
}

// budgetTableRows recognizes only unambiguous top-level pipe tables. Fenced
// code is excluded; unsupported table syntax remains source text and is never
// silently rewritten as a different table.
func budgetTableRows(text string) []budgetTableRow {
	lines := strings.SplitAfter(text, "\n")
	var rows []budgetTableRow
	offset := 0
	header := ""
	var columns []string
	var fence markdownFence
	for i, line := range lines {
		if code, _ := fence.consume(strings.TrimRight(line, "\r\n")); code {
			header = ""
			offset += runeLen(line)
			continue
		}
		if i+1 < len(lines) && tableRowColumnCount(line) > 0 && budgetSeparator(lines[i+1]) {
			header = line + lines[i+1]
			columns = budgetCells(line)
		} else if header != "" && !budgetSeparator(line) {
			cells := budgetCells(line)
			if tableRowColumnCount(line) != len(columns) {
				header = ""
			} else {
				identity := ""
				for _, cell := range cells {
					if strings.TrimSpace(cell) != "" {
						identity = strings.TrimSpace(cell)
						break
					}
				}
				row := budgetTableRow{
					start: offset, end: offset + runeLen(line), header: header,
					identity: identity, columns: columns, text: []rune(line),
				}
				backslashes := 0
				for pos, ch := range row.text {
					if ch == '\\' {
						backslashes++
						continue
					}
					if ch == '|' && backslashes%2 == 0 {
						row.pipeOffsets = append(row.pipeOffsets, pos)
					}
					backslashes = 0
				}
				rows = append(rows, row)
			}
		}
		offset += runeLen(line)
	}
	return rows
}

func budgetCells(line string) []string {
	parts := splitTableCells(strings.TrimSpace(line))
	if len(parts) > 0 && parts[0] == "" {
		parts = parts[1:]
	}
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func budgetSeparator(line string) bool {
	if tableRowColumnCount(line) == 0 {
		return false
	}
	for _, cell := range budgetCells(line) {
		cell = strings.Trim(strings.TrimSpace(cell), ":")
		if len(cell) < 3 || strings.Trim(cell, "-") != "" {
			return false
		}
	}
	return true
}

func (r budgetTableRow) context(at int) string {
	// Rune position disambiguates duplicate/empty business identifiers. The
	// current column is explicit when a long field continues in another chunk.
	column := sort.SearchInts(r.pipeOffsets, max(0, at-r.start)) - 1
	column = max(0, min(column, len(r.columns)-1))
	return r.header + fmt.Sprintf("[input-row@%d identity=%s; field=%s]", r.start, r.identity, r.columns[column])
}

// enforceEmbeddingBudget runs after a strategy has established valid source
// spans. Every output retains its complete synthetic/heading context. Tables
// use row-scoped pieces and repeat field names plus a source row identity.
// Impossible pieces are retained intact and reported by CheckEmbeddingBudget;
// the ingestion boundary must refuse them before indexing or model calls.
func enforceEmbeddingBudget(text string, chunks []Chunk, cfg SplitterConfig) []Chunk {
	budget := EmbeddingRuneBudget(cfg)
	if budget == 0 {
		return chunks
	}
	rows := budgetTableRows(text)
	headings := findHeadingBoundaries(text, 6)
	hierarchy := NewHeadingHierarchy()
	contexts := make([]string, len(headings))
	for i, heading := range headings {
		if heading.line != "" {
			hierarchy.Observe(heading.line)
		}
		contexts[i] = hierarchy.BreadcrumbWithHashes()
	}
	var out []Chunk
	for _, c := range chunks {
		// Parent-child finalization may run the same enforcement again after
		// merging the parent breadcrumb. Replace only the exact row context
		// previously produced for this source start, rather than stacking it.
		for _, row := range rows[sort.Search(len(rows), func(i int) bool { return rows[i].end > c.Start }):] {
			if c.Start >= row.start && c.Start < row.end {
				old := row.context(c.Start)
				if strings.HasSuffix(c.ContextHeader, old) {
					c.ContextHeader = strings.TrimSuffix(strings.TrimSuffix(c.ContextHeader, old), "\n")
				}
				break
			}
			if row.start > c.Start {
				break
			}
		}
		content := []rune(c.Content)
		spanLen := c.End - c.Start
		prefixLen := len(content) - spanLen
		if spanLen <= 0 || prefixLen < 0 {
			c.Seq = len(out)
			out = append(out, c)
			continue
		}
		prefix, body := string(content[:prefixLen]), content[prefixLen:]
		for offset := 0; offset < len(body); {
			at, segmentEnd := c.Start+offset, len(body)
			heading := c.ContextHeader
			knownRow := false
			hi := sort.Search(len(headings), func(i int) bool { return headings[i].runeStart > at })
			if hi < len(headings) {
				segmentEnd = min(segmentEnd, headings[hi].runeStart-c.Start)
			}
			if heading == "" && hi > 0 {
				heading = contexts[hi-1]
			}
			for _, row := range rows[sort.Search(len(rows), func(i int) bool { return rows[i].end > at }):] {
				if row.start > at {
					segmentEnd = min(segmentEnd, row.start-c.Start)
					break
				}
				heading = mergeBreadcrumbs(heading, row.context(at))
				knownRow = true
				segmentEnd = min(segmentEnd, row.end-c.Start)
				break
			}
			contextSize := runeLen(cfg.EmbeddingPrefix) + runeLen(prefix)
			if heading != "" {
				contextSize += runeLen(heading) + 2
			}
			allowance := budget - contextSize
			end := segmentEnd
			ambiguousTable := !knownRow && strings.HasPrefix(strings.TrimSpace(string(body[offset:segmentEnd])), "|")
			if allowance > 0 && segmentEnd-offset > allowance && !ambiguousTable {
				end = budgetSplitEnd(body, offset, min(segmentEnd, offset+allowance))
			}
			if allowance <= 0 || end <= offset {
				// Preserve this segment and all required context. It remains
				// visibly over allowance rather than losing any source data.
				end = segmentEnd
			}
			out = append(out, Chunk{
				Content: prefix + string(body[offset:end]), ContextHeader: heading,
				Seq: len(out), Start: at, End: c.Start + end,
			})
			offset = end
		}
	}
	return out
}

// budgetSplitEnd prefers a line boundary, then whitespace. An ASCII technical
// identifier is indivisible: never cut a date, zero-padded ID, percentage or
// code token merely to satisfy an approximate character allowance.
func budgetSplitEnd(body []rune, start, end int) int {
	for i := end - 1; i > start; i-- {
		if body[i] == '\n' {
			return i + 1
		}
	}
	for i := end - 1; i > start; i-- {
		if unicode.IsSpace(body[i]) {
			return i + 1
		}
	}
	if end < len(body) && budgetTechnicalRune(body[end-1]) && budgetTechnicalRune(body[end]) {
		for end > start && budgetTechnicalRune(body[end-1]) {
			end--
		}
	}
	return end
}

func budgetTechnicalRune(r rune) bool {
	return r < 128 &&
		(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:%+", r))
}

// An explicit input allowance can legitimately create many small chunks or
// retain a blocked oversized heading. Falling back on size heuristics would
// silently discard that heading. Accept only complete, exact source spans;
// synthetic context is allowed solely as a prefix, never inside source text.
func budgetSourceValid(text string, chunks []Chunk) bool {
	source := []rune(text)
	covered := 0
	for _, c := range chunks {
		if c.Start < 0 || c.Start > covered || c.End <= c.Start || c.End > len(source) {
			return false
		}
		content := []rune(c.Content)
		span := c.End - c.Start
		if span > len(content) || string(content[len(content)-span:]) != string(source[c.Start:c.End]) {
			return false
		}
		covered = max(covered, c.End)
	}
	return len(chunks) > 0 && covered == len(source)
}
