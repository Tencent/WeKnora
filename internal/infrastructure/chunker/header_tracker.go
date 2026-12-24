// Package chunker - header_tracker.go implements context-preserving header
// tracking for document chunking, ported from docreader/splitter/header_hook.py.
//
// When a large Markdown table is split across multiple chunks, each chunk after
// the first would lose the table header context. The headerTracker detects table
// headers and signals the merge logic to prepend them to subsequent chunks.
package chunker

import (
	"regexp"
	"sort"
	"strings"
)

// headerTrackerHook defines a pattern pair for detecting contextual headers.
// When startPattern matches a unit's text, that text becomes an "active header".
// The header stays active until endPattern matches a subsequent unit.
type headerTrackerHook struct {
	startPattern *regexp.Regexp
	endPattern   *regexp.Regexp
	priority     int
}

// htmlTableHeaderPattern matches an HTML table opener plus its header row:
// an optional caption/colgroup, then either a <thead> block or a first <tr>
// (optionally inside <tbody>) whose cells are all <th>. The <th> content
// pattern refuses to cross a <td> cell: with a plain .*? a label/value first
// row ("<tr><th>name</th><td>value</td></tr>") would keep matching until
// some later table's </th></tr>, swallowing everything in between into one
// protected span. A first row that mixes <th> and <td> has no header row to
// track, so it simply does not match.
const htmlTableHeaderPattern = `<table\b[^>]*>\s*` +
	`(?:<caption\b[^>]*>.*?</caption>\s*)?` +
	`(?:<colgroup\b[^>]*>.*?</colgroup>\s*)?` +
	`(?:<thead\b[^>]*>.*?</thead>|` +
	`(?:<tbody\b[^>]*>\s*)?<tr\b[^>]*>(?:\s*<th\b[^>]*>(?:[^<]|<[^t][^>]*>|<t[^d][^>]*>)*</th>)+\s*</tr>)`

// htmlTableHookPriority matches the HTML table hook in defaultHeaderHooks.
const htmlTableHookPriority = 14

// defaultHeaderHooks returns header tracking hooks matching the Python defaults
// in docreader/splitter/header_hook.py, plus the HTML table hook below (see
// #4272: the Python defaults only cover Markdown pipe tables).
var defaultHeaderHooks = []headerTrackerHook{
	{
		// Markdown table: header row + separator row (e.g. "| A | B |\n| --- | --- |\n")
		startPattern: regexp.MustCompile(`(?si)^\s*(?:\|[^|\n]*)+[\r\n]+\s*(?:\|\s*:?-{3,}:?\s*)+\|?[\r\n]+$`),
		// Empty/whitespace line or a line that doesn't start with | or whitespace
		endPattern: regexp.MustCompile(`(?si)^\s*$|^\s*[^|\s].*$`),
		priority:   15,
	},
	{
		// HTML table: <table> plus its header row, either a <thead> block or a
		// first <tr> whose cells are all <th>. The match keeps the <table>
		// opener so later chunks still render as a table instead of bare rows.
		// A table whose first row has no <th> has no header to track.
		startPattern: regexp.MustCompile(`(?si)^\s*` + htmlTableHeaderPattern),
		// The closing </table>, a blank line, or prose that does not start
		// with a tag. A lone line break must NOT end the header: rows arrive
		// as "<tr>...</tr>" and "\n" units, and the Markdown hook's blank
		// rule would end the header on the first break (see #4272).
		endPattern: regexp.MustCompile(`(?si)</table>|\n\s*\n|^\s*[^<\s]`),
		priority:   htmlTableHookPriority,
	},
}

// tableRowPattern matches a single Markdown table row: "| cell | cell | ... |\n"
var tableRowPattern = regexp.MustCompile(`(?m)^\s*(?:\|[^|\n]*)+\|\s*$`)

// markdownTableHookPriority matches DEFAULT_CONFIGS / defaultHeaderHooks table hook.
const markdownTableHookPriority = 15

// headerTracker maintains the state of active headers across split units.
type headerTracker struct {
	hooks         []headerTrackerHook
	activeHeaders map[int]string // priority -> header text
	endedHeaders  map[int]bool   // priorities that have been ended
	pendingExtend map[int]bool   // headers with empty column names awaiting first data row
	// pendingTableBreak is set when a table row unit ends with a paragraph break
	// (the blank line between tables is consumed by \n\n splitting). The header
	// stays active until the next unit is seen so we can detect a new table.
	pendingTableBreak bool
	// headerEndedThisUnit tells mergeUnits to flush before the current unit when a
	// new table starts (column mismatch or pendingTableBreak + table row).
	headerEndedThisUnit bool
	// pendingEndHeaders holds priorities whose header ends after the current
	// unit: the unit still carries table data rows before its </table>, so
	// the header must stay available while mergeUnits places that unit and
	// only clear before the next one.
	pendingEndHeaders map[int]bool
}

func newHeaderTracker() *headerTracker {
	return &headerTracker{
		hooks:             defaultHeaderHooks,
		activeHeaders:     make(map[int]string),
		endedHeaders:      make(map[int]bool),
		pendingExtend:     make(map[int]bool),
		pendingEndHeaders: make(map[int]bool),
	}
}

// update checks split text for header start/end markers and updates internal state.
func (ht *headerTracker) update(split string) {
	ht.headerEndedThisUnit = false

	// Headers deferred by the previous unit end now, before this unit is
	// placed: their table's last data rows were in that unit.
	for p := range ht.pendingEndHeaders {
		ht.endedHeaders[p] = true
		delete(ht.activeHeaders, p)
		delete(ht.pendingExtend, p)
		delete(ht.pendingEndHeaders, p)
	}

	if ht.pendingTableBreak {
		ht.pendingTableBreak = false
		if _, active := ht.activeHeaders[markdownTableHookPriority]; active {
			if firstTableRowColumnCount(split) > 0 {
				ht.clearTableHeader()
				ht.headerEndedThisUnit = true
			} else {
				ht.clearTableHeader()
			}
		}
	}

	// 1. Check for header-end markers among currently active headers
	for _, hook := range ht.hooks {
		if _, active := ht.activeHeaders[hook.priority]; active {
			if hook.endPattern.MatchString(split) {
				// An HTML unit that still carries data rows before its
				// </table> needs the header while mergeUnits places it:
				// ending here would leave a small table's data chunk
				// headerless whenever the header row is longer than the
				// overlap that could carry it over. End after this unit.
				if hook.priority == htmlTableHookPriority && htmlUnitHasRowsBeforeTableClose(split) {
					ht.pendingEndHeaders[hook.priority] = true
					continue
				}
				ht.endedHeaders[hook.priority] = true
				delete(ht.activeHeaders, hook.priority)
				delete(ht.pendingExtend, hook.priority)
			}
		}
	}

	// 1b. Paragraph splits consume the blank line between tables. Mark a break
	// after "| last row |\n\n" and resolve on the next unit; also end when a new
	// table row has a different column count than the active header.
	if _, active := ht.activeHeaders[markdownTableHookPriority]; active {
		if !ht.pendingExtend[markdownTableHookPriority] {
			if splitEndsWithParagraphBreak(split) {
				ht.pendingTableBreak = true
			} else {
				ht.endTableHeaderOnColumnMismatch(split)
			}
		}
	}

	// 2. If a header has an empty column-name row (e.g. "||"), replace it with
	//    a proper Markdown table header using the first data row as column names.
	//
	//    Before: "||"           + "| --- | --- |\n"
	//    After:  "| col1 | col2 |\n" + "| --- | --- |\n"
	for p := range ht.pendingExtend {
		if _, active := ht.activeHeaders[p]; active && tableRowPattern.MatchString(split) {
			sep := extractSeparatorLine(ht.activeHeaders[p])
			ht.activeHeaders[p] = split + sep
		}
		delete(ht.pendingExtend, p)
	}

	// 3. Check for new header-start markers (only for hooks that are neither active nor ended)
	for _, hook := range ht.hooks {
		if _, active := ht.activeHeaders[hook.priority]; active {
			continue
		}
		if ht.endedHeaders[hook.priority] {
			continue
		}
		if loc := hook.startPattern.FindString(split); loc != "" {
			ht.activeHeaders[hook.priority] = loc
			if isEmptyTableHeaderRow(loc) {
				ht.pendingExtend[hook.priority] = true
			}
		}
	}

	// 4. If all headers ended, clear the ended set so future tables can be tracked
	if len(ht.activeHeaders) == 0 {
		for k := range ht.endedHeaders {
			delete(ht.endedHeaders, k)
		}
	}
}

// getHeaders returns all active headers concatenated, sorted by priority descending.
func (ht *headerTracker) getHeaders() string {
	if len(ht.activeHeaders) == 0 {
		return ""
	}

	type entry struct {
		priority int
		text     string
	}
	entries := make([]entry, 0, len(ht.activeHeaders))
	for p, t := range ht.activeHeaders {
		entries = append(entries, entry{p, t})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].priority > entries[j].priority
	})

	parts := make([]string, len(entries))
	for i, e := range entries {
		parts[i] = e.text
	}
	return strings.Join(parts, "\n")
}

// isEmptyTableHeaderRow checks if the header row (the line before the separator)
// contains only pipes and whitespace — meaning the column names are empty.
// This is common with MarkItDown and similar converters that produce tables like:
//
//	||
//	| --- | --- |
//	| real column A | real column B |
func isEmptyTableHeaderRow(header string) bool {
	idx := strings.IndexByte(header, '\n')
	if idx < 0 {
		return false
	}
	row := strings.TrimSpace(header[:idx])
	for _, r := range row {
		if r != '|' && r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

// extractSeparatorLine returns the separator line (e.g. "| --- | --- |\n") from
// a table header string. It looks for the line containing "---".
func extractSeparatorLine(header string) string {
	for _, line := range strings.Split(header, "\n") {
		if strings.Contains(line, "---") {
			return line + "\n"
		}
	}
	return ""
}

func (ht *headerTracker) clearTableHeader() {
	ht.endedHeaders[markdownTableHookPriority] = true
	delete(ht.activeHeaders, markdownTableHookPriority)
	delete(ht.pendingExtend, markdownTableHookPriority)
}

func (ht *headerTracker) endTableHeaderOnColumnMismatch(split string) {
	header, ok := ht.activeHeaders[markdownTableHookPriority]
	if !ok {
		return
	}
	rowCols := firstTableRowColumnCount(split)
	headerCols := headerTableColumnCount(header)
	if rowCols > 0 && headerCols > 0 && rowCols != headerCols {
		ht.clearTableHeader()
		ht.headerEndedThisUnit = true
	}
}

func splitEndsWithParagraphBreak(split string) bool {
	trimmed := strings.TrimRight(split, " \t\r")
	return strings.HasSuffix(trimmed, "\n\n") || strings.HasSuffix(trimmed, "\r\n\r\n")
}

func tableRowColumnCount(line string) int {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") {
		return 0
	}
	parts := splitTableCells(line)
	if len(parts) > 0 && strings.TrimSpace(parts[0]) == "" {
		parts = parts[1:]
	}
	if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == "" {
		parts = parts[:len(parts)-1]
	}
	return len(parts)
}

// splitTableCells splits a table row at its cell delimiters. As in GFM, a pipe
// escaped as `\|` is text inside a cell, so a row whose cell holds one still
// matches the width of its header.
func splitTableCells(line string) []string {
	var parts []string
	start, backslashes := 0, 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			backslashes++
			continue
		case '|':
			if backslashes%2 == 0 {
				parts = append(parts, line[start:i])
				start = i + 1
			}
		}
		backslashes = 0
	}
	return append(parts, line[start:])
}

func firstTableRowColumnCount(text string) int {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && tableRowPattern.MatchString(line) {
			return tableRowColumnCount(line)
		}
	}
	return 0
}

func headerTableColumnCount(header string) int {
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "---") {
			continue
		}
		if n := tableRowColumnCount(line); n > 0 {
			return n
		}
	}
	return 0
}

// headerColumnMismatch reports whether the next split unit starts a new table
// whose width differs from the active markdown table header.
func headerColumnMismatch(headers, nextUnit string) bool {
	headerCols := headerTableColumnCount(headers)
	rowCols := firstTableRowColumnCount(nextUnit)
	return headerCols > 0 && rowCols > 0 && headerCols != rowCols
}

// htmlUnitHasRowsBeforeTableClose reports whether the unit carries table
// data rows ahead of its closing </table>, i.e. the header is still needed
// for this unit itself.
func htmlUnitHasRowsBeforeTableClose(split string) bool {
	lower := strings.ToLower(split)
	idx := strings.Index(lower, "</table>")
	if idx < 0 {
		return false
	}
	before := lower[:idx]
	return strings.Contains(before, "<tr") || strings.Contains(before, "<td")
}
