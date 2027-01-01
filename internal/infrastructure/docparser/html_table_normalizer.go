package docparser

import (
	"regexp"
	"strings"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
)

var (
	// htmlTableBlockPattern matches a single (non-nested) <table>...</table>
	// block, the form OCR/layout engines such as PaddleOCR-VL emit tables in.
	htmlTableBlockPattern = regexp.MustCompile(`(?is)<table\b[^>]*>.*?</table>`)

	// htmlSpanAttrPattern detects rowspan/colspan values greater than 1, which
	// Markdown tables cannot represent; such tables keep their HTML form
	// (attributes stripped) instead. Span values of 1 (and the invalid 0) do
	// not merge anything and must stay convertible.
	htmlSpanAttrPattern = regexp.MustCompile(`(?i)\b(?:row|col)span\s*=\s*["']?(?:[2-9]|\d{2,})`)

	// htmlTableRowPattern matches the opening <tr> tag of each table row, used
	// to put every row on its own line so the chunker can split degraded HTML
	// tables at "\n" boundaries.
	htmlTableRowPattern = regexp.MustCompile(`(?i)<tr\b`)

	// markdownTableSeparatorPattern matches the |---| delimiter row that a
	// valid GFM table must contain. The repeating column group is optional so
	// single-column tables (|---|) are accepted; requiring two or more columns
	// discarded successful conversions of MinerU figure/TOC tables.
	markdownTableSeparatorPattern = regexp.MustCompile(`(?m)^\s*\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$`)
)

// NormalizeHTMLTables rewrites inline HTML <table> blocks embedded in OCR
// markdown output. PaddleOCR-VL emits tables as HTML with per-cell text-align
// styles, which (1) waste tokens on layout markup and (2) are not recognized
// by the chunker's table-protection logic, so large tables get split mid-row.
//
// Each table block is converted to a GFM Markdown table when possible. Tables
// that use rowspan/colspan (which Markdown cannot express), or that the
// converter cannot turn into a valid GFM table (cell <br>, nested lists, …),
// fall back to presentational-attribute stripping plus one row per line so
// the chunker can still split on "\n". Tables inside fenced code blocks are
// left unchanged.
func NormalizeHTMLTables(md string) string {
	if !strings.Contains(strings.ToLower(md), "<table") {
		return md
	}

	locs := findHTMLTablesOutsideFences(md)
	if len(locs) == 0 {
		return md
	}

	conv := converter.NewConverter(
		converter.WithPlugins(
			base.NewBasePlugin(),
			commonmark.NewCommonmarkPlugin(),
			table.NewTablePlugin(),
		),
	)
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		b.WriteString(md[last:loc[0]])
		block := md[loc[0]:loc[1]]
		// Isolate the rewritten table with blank lines without stacking pads
		// on repeated NormalizeHTMLTables calls.
		out := strings.TrimRight(b.String(), "\n")
		b.Reset()
		b.WriteString(out)
		b.WriteString("\n\n")
		b.WriteString(normalizeOneHTMLTable(conv, block))
		last = loc[1]
		for last < len(md) && md[last] == '\n' {
			last++
		}
		b.WriteString("\n\n")
	}
	b.WriteString(md[last:])
	return b.String()
}

func normalizeOneHTMLTable(conv *converter.Converter, block string) string {
	fallback := func() string {
		return splitHTMLTableRows(stripHTMLLayoutAttrs(block))
	}
	if htmlSpanAttrPattern.MatchString(block) {
		return fallback()
	}
	converted, err := conv.ConvertString(block)
	if err != nil {
		return fallback()
	}
	converted = unescapeMarkdownImageSyntax(strings.TrimSpace(converted))
	if converted == "" || !markdownTableSeparatorPattern.MatchString(converted) {
		return fallback()
	}
	return converted
}

func findHTMLTablesOutsideFences(md string) [][]int {
	if !strings.Contains(md, "```") && !strings.Contains(md, "~~~") {
		return htmlTableBlockPattern.FindAllStringIndex(md, -1)
	}
	var matches [][]int
	start := 0
	appendMatches := func(end int) {
		for _, loc := range htmlTableBlockPattern.FindAllStringIndex(md[start:end], -1) {
			loc[0] += start
			loc[1] += start
			matches = append(matches, loc)
		}
	}
	doc := goldmark.DefaultParser().Parse(text.NewReader([]byte(md)))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		fence, ok := node.(*ast.FencedCodeBlock)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		// Search separate source regions so a literal <table> cannot consume
		// the closing tag of a real table that follows the code block.
		if fence.Info != nil {
			appendMatches(fence.Info.Segment.Start)
			start = fence.Info.Segment.Stop
		}
		if lines := fence.Lines(); lines.Len() > 0 {
			appendMatches(lines.At(0).Start)
			start = lines.At(lines.Len() - 1).Stop
		}
		return ast.WalkSkipChildren, nil
	})
	appendMatches(len(md))
	return matches
}

// stripHTMLLayoutAttrs removes presentational attributes from an HTML fragment
// while preserving structural attributes (rowspan/colspan) and text content.
func stripHTMLLayoutAttrs(fragment string) string {
	// Tokenize so text, comments and values of semantic attributes cannot be
	// mistaken for layout attributes. Keep text and comments verbatim.
	tokenizer := html.NewTokenizer(strings.NewReader(fragment))
	var out strings.Builder
	for {
		kind := tokenizer.Next()
		raw := string(tokenizer.Raw())
		if kind == html.ErrorToken {
			out.WriteString(raw)
			return out.String()
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			out.WriteString(raw)
			continue
		}
		token := tokenizer.Token()
		attrs := token.Attr[:0]
		changed := false
		for _, attr := range token.Attr {
			switch attr.Key {
			case "style", "class", "align", "valign", "width", "height", "bgcolor":
				changed = true
			default:
				attrs = append(attrs, attr)
			}
		}
		if changed {
			token.Attr = attrs
			out.WriteString(token.String())
		} else {
			out.WriteString(raw)
		}
	}
}

// splitHTMLTableRows puts each table row on its own line. The chunker splits
// on "\n", so a single-line HTML table would otherwise be unsplittable and get
// force-cut at the absolute max size. Whitespace between tags is insignificant
// in HTML, and newlines are only inserted before <tr> (never inside a tag).
// A <tr> that already starts on its own line is left alone.
func splitHTMLTableRows(block string) string {
	locs := htmlTableRowPattern.FindAllStringIndex(block, -1)
	if len(locs) == 0 {
		return strings.TrimSpace(block)
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		b.WriteString(block[last:loc[0]])
		if loc[0] == 0 || block[loc[0]-1] != '\n' {
			b.WriteByte('\n')
		}
		b.WriteString(block[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(block[last:])
	return strings.TrimSpace(b.String())
}
