package searchutil

// markdownImageSpan locates one complete Markdown image construct in
// content. The syntax is ![alt](destination "title") and a valid CommonMark
// destination or title may contain parentheses — ![alt](<u(1).png>) or
// ![alt](u1 "phase 1) done") — so a scan that stops at the first ')'
// truncates the construct mid-syntax. Spans produced here always cover the
// whole ![...](...) range, title included, which is the range splicing and
// pruning must operate on; the plain URL key for image_info lookups is
// derived from [targetStart, targetEnd) via NormalizeMarkdownImageTarget.
//
// The scan mirrors the document parser's markdown image reader
// (internal/infrastructure/docparser/markdown_image_scanner.go), which is
// what stored the image_info entries in the first place. docparser already
// imports this package, so the semantics are duplicated here rather than
// imported back.
type markdownImageSpan struct {
	imageStart  int // offset of the leading '!'
	imageEnd    int // offset just past the closing ')'
	targetStart int // first byte inside the parentheses
	targetEnd   int // offset of the closing ')'
}

// scanMarkdownImageSpans returns the non-overlapping image spans of content
// in document order. Constructs that never terminate — an unterminated
// angle-bracket destination, an unclosed title quote or an unclosed
// parenthesis — are not images under CommonMark and yield no span, matching
// the parser that stored the metadata.
func scanMarkdownImageSpans(content string) []markdownImageSpan {
	var spans []markdownImageSpan
	for i := 0; i+1 < len(content); i++ {
		if content[i] != '!' || content[i+1] != '[' || isEscapedAt(content, i) {
			continue
		}
		altEnd := findImageAltEnd(content, i+2)
		if altEnd == -1 {
			continue
		}
		targetStart := altEnd + 2
		targetEnd, ok := findImageTargetEnd(content, targetStart)
		if !ok {
			i = altEnd
			continue
		}
		spans = append(spans, markdownImageSpan{
			imageStart:  i,
			imageEnd:    targetEnd + 1,
			targetStart: targetStart,
			targetEnd:   targetEnd,
		})
		i = targetEnd
	}
	return spans
}

// findImageAltEnd returns the offset of the ']' that closes the alt text of
// an image whose '!' sits before start, or -1 when there is none. Brackets in
// the alt text are tracked by depth (and backslash escapes are skipped), so a
// closing ']' that is not followed by '(' ends the label instead of scanning
// ahead to a later link's '](' — otherwise plain text such as
// "see ![note] and [link](u)" would be treated as one image and pruned away.
func findImageAltEnd(content string, start int) int {
	depth := 1
	for i := start; i < len(content); i++ {
		switch content[i] {
		case '\\':
			i++ // escaped byte: never a bracket boundary
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				if i+1 < len(content) && content[i+1] == '(' {
					return i
				}
				return -1
			}
		}
	}
	return -1
}

// findImageTargetEnd returns the offset of the ')' that closes the target
// part of an image, or false when the construct never terminates. The scan
// recognizes the three ways a legitimate ')' can appear inside a target: an
// angle-bracket destination <...> may contain any character up to the first
// unescaped '>', a quoted title may contain parentheses, and a bare
// destination may contain balanced parentheses. A title quote opens only
// after whitespace, because a quote in the middle of a bare destination is
// part of the destination.
func findImageTargetEnd(content string, start int) (int, bool) {
	parenDepth := 1
	inAngleDestination := false
	seenNonSpace := false
	var inQuote byte

	for i := start; i < len(content); i++ {
		ch := content[i]
		if ch == '\\' {
			i++ // escaped byte: never a boundary
			continue
		}

		if !seenNonSpace && !isMarkdownImageSpace(ch) {
			seenNonSpace = true
			if ch == '<' {
				inAngleDestination = true
				continue
			}
		}

		if inAngleDestination {
			if ch == '>' {
				inAngleDestination = false
			}
			continue
		}

		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}

		if (ch == '"' || ch == '\'') && i > start && isMarkdownImageSpace(content[i-1]) {
			inQuote = ch
			continue
		}

		switch ch {
		case '(':
			parenDepth++
		case ')':
			parenDepth--
			if parenDepth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// isMarkdownImageSpace reports whether b is CommonMark whitespace.
func isMarkdownImageSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// isEscapedAt reports whether the byte at pos is preceded by an odd number
// of backslashes.
func isEscapedAt(s string, pos int) bool {
	backslashes := 0
	for i := pos - 1; i >= 0 && s[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 1
}
