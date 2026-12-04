package access

import (
	"html"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"
)

const portalInvalidPercentSpanLimit = 2048

// No whitespace/brackets/URL terminators: a surrounding destination must stay
// contiguous so the original URL/path redactors consume its entire suffix.
const portalInvalidPercentMarker = "ENCODED-BYTE-OMITTED"

// Quarantine percent runs whose decoded bytes make the existing detection view
// invalid UTF8 or contain NUL. Raw invalid UTF8/NUL still fail. The caller must
// re-run the complete original projection; no forbidden byte reaches output.
func redactInvalidPortalPercentSpans(text string) (string, error) {
	if len(text) > 64*1024 || !utf8.ValidString(text) || strings.ContainsRune(text, '\x00') {
		return "", ErrForbidden
	}
	v := portalTextView{text: text}
	v = v.replace(portalFormat, func(string) string { return "" })
	var spans []portalTextSpan
	for pass := 0; pass < 3; pass++ {
		before := v.text
		v = v.replace(portalEntity, html.UnescapeString)
		matches := portalPercent.FindAllStringIndex(v.text, portalInvalidPercentSpanLimit+1)
		if len(matches) > portalInvalidPercentSpanLimit {
			return "", ErrForbidden
		}
		originalView, index, invalidMapping := v, 0, false
		v = v.replace(portalPercent, func(encoded string) string {
			match := matches[index]
			index++
			decoded, err := url.PathUnescape(encoded)
			if err != nil {
				invalidMapping = true
				return encoded
			}
			if !utf8.ValidString(decoded) || strings.ContainsRune(decoded, '\x00') {
				start, end := originalView.sourceRange(match[0], match[1])
				if start < 0 || end <= start || end > len(text) || len(spans) >= portalInvalidPercentSpanLimit {
					invalidMapping = true
				} else {
					spans = append(spans, portalTextSpan{start: start, end: end})
				}
			}
			return decoded
		})
		if invalidMapping {
			return "", ErrForbidden
		}
		v = v.replace(portalFormat, func(string) string { return "" })
		if v.text == before {
			break
		}
	}
	// Do not erase independent depth failures merely because they happen to
	// coexist with an invalid byte. Unknown or valid-view failures stay denied.
	if decoded, err := url.PathUnescape(v.text); err == nil && decoded != v.text {
		return "", ErrForbidden
	}
	if html.UnescapeString(v.text) != v.text ||
		(utf8.ValidString(v.text) && !strings.ContainsRune(v.text, '\x00')) || len(spans) == 0 {
		return "", ErrForbidden
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	merged := spans[:0]
	for _, span := range spans {
		if len(merged) == 0 || span.start > merged[len(merged)-1].end {
			merged = append(merged, span)
		} else if span.end > merged[len(merged)-1].end {
			merged[len(merged)-1].end = span.end
		}
	}
	var out strings.Builder
	last := 0
	for _, span := range merged {
		out.WriteString(text[last:span.start])
		out.WriteString(portalInvalidPercentMarker)
		last = span.end
	}
	out.WriteString(text[last:])
	if out.Len() > 2*1024*1024 {
		return "", ErrForbidden
	}
	return out.String(), nil
}
