package access

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPortalPercentUTF8QuarantinesOnlyMappedOriginalSpans(t *testing.T) {
	for _, tc := range []struct{ name, encoded string }{
		{"direct", "%FF"},
		{"nested", "%25FF"},
		{"third_pass", "%2525FF"},
		{"html_percent", "&#37;FF"},
		{"nested_html", "&amp;#37;FF"},
		{"percent_html", "%26%23x25%3BFF"},
		{"incomplete_multibyte", "%E4%B8"},
		{"overlong_utf8", "%C0%AF"},
		{"encoded_nul", "%00"},
		{"nested_nul", "%2500"},
		{"third_pass_nul", "%252500"},
		{"html_nul", "&#37;00"},
		{"mixed_invalid_and_nul", "%FF%00"},
		{"mixed_nul_and_invalid", "%00%FF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix, suffix := "技术 value=%2F &lt;get&gt; ", " literal=%25 <rpc/> unchanged"
			input := prefix + tc.encoded + suffix
			if _, err := sanitizePortalTextProjection(input); !errors.Is(err, ErrForbidden) {
				t.Fatal("fixture must fail the original strict projection")
			}
			got, err := SanitizePortalText(input)
			if err != nil || got != prefix+portalInvalidPercentMarker+suffix || !utf8.ValidString(got) {
				t.Fatal("only the mapped invalid percent span should change")
			}
			if _, err := sanitizePortalTextProjection(got); err != nil {
				t.Fatal("repaired output must pass the entire original strict chain")
			}
			again, err := SanitizePortalText(got)
			if err != nil || again != got {
				t.Fatal("projection must be idempotent")
			}
			if ValidatePortalQuery(input) == nil {
				t.Fatal("a redacted query must not become authorized search input")
			}
		})
	}
}

func TestPortalPercentUTF8KeepsStrictIndependentFailures(t *testing.T) {
	for _, input := range []string{
		string([]byte{0xff}), strings.Repeat("x", 2*1024*1024+1),
		"%252525FF", "%FF %252525253A", "%FF &amp;amp;amp;amp;lt;",
		"\x00", "%FF\x00", "%00\x00", "![unfinished %FF", "%00 %252525253A",
		"%FF " + strings.Repeat("%41 ", portalInvalidPercentSpanLimit+1),
	} {
		if _, err := SanitizePortalText(input); !errors.Is(err, ErrForbidden) {
			t.Fatal("invalid input, depth, raw NUL, image and repair-budget failures must remain denied")
		}
	}
	for _, input := range []string{"ordinary", "value=%2F literal=%25", "literal %zz", "%E4%B8%AD", "%25E4%25B8%25AD"} {
		got, err := SanitizePortalText(input)
		if err != nil || got != input {
			t.Fatal("valid technical literals must retain their original bytes")
		}
	}
}

func TestPortalPercentEncodedNULCannotIntroduceAUsableDestination(t *testing.T) {
	for _, encoded := range []string{"%00", "%2500", "&#37;00", "%FF%00"} {
		for _, template := range []string{
			"before https://example.invalid/BAD?token=SECRET after",
			"before [label](https://example.invalid/BAD?token=SECRET) after",
			"before /files/BAD?token=SECRET after",
			"before C:\\private\\BAD\\SECRET after",
			"before %2Fprivate%2FBAD%2FSECRET after",
		} {
			got, err := SanitizePortalOutputText(strings.ReplaceAll(template, "BAD", encoded))
			if err != nil || strings.Contains(got, "SECRET") || strings.Contains(got, "example.invalid") {
				t.Fatal("quarantining an encoded control byte must preserve complete destination redaction")
			}
			if _, err = sanitizePortalTextProjection(got); err != nil {
				t.Fatal("encoded control-byte repair must pass the unchanged strict projection")
			}
		}
	}
}

func TestPortalPercentUTF8DestinationsRemainFullyRedacted(t *testing.T) {
	for _, input := range []string{
		"before https://example.invalid/%FF?token=SECRET after",
		"before https%3A%2F%2Fexample.invalid%2F%FF%3Ftoken%3DSECRET after",
		"before https%253A%252F%252Fexample.invalid%252F%25FF%253Ftoken%253DSECRET after",
		"before [label](https://example.invalid/%FF?token=SECRET) after",
		"before /files/%FF?token=SECRET after",
		"before C:\\private\\%FF\\SECRET after",
		"before %2Fprivate%2F%FF%2FSECRET after",
		"before https://example.invalid/path?token=SECRET %FF after",
	} {
		got, err := SanitizePortalOutputText(input)
		if err != nil || strings.Contains(got, "SECRET") || strings.Contains(got, "example.invalid") {
			t.Fatal("inert marker must not terminate a destination before its private suffix")
		}
		view, err := portalDetectionView(got)
		if err != nil || !SafeDocumentText(view.text) || strings.ContainsRune(view.text, '\x00') {
			t.Fatal("output must still satisfy the original strict final predicate")
		}
	}
}

func TestPortalPercentUTF8MultipleAndAdjacentMappedRanges(t *testing.T) {
	got, err := SanitizePortalText("one=%FF two=%25FF three=%FF%FE")
	if err != nil || got != "one="+portalInvalidPercentMarker+" two="+portalInvalidPercentMarker+
		" three="+portalInvalidPercentMarker {
		t.Fatal("mapped invalid runs must be bounded and preserve all surrounding text")
	}
	// First-pass valid %C3%A9 plus invalid %FF is one contiguous percent run.
	// Quarantine the whole corrupted encoded run, not an unsafe byte substring.
	got, err = SanitizePortalText("%C3%A9%FF")
	if err != nil || got != portalInvalidPercentMarker {
		t.Fatal("a partially invalid encoded run must be wholly inert")
	}
	// One first-pass run expands to a percent escape plus an invalid byte.
	// The second-pass invalid escape maps inside that same original span.
	got, err = SanitizePortalText("%25%46%46%FF")
	if err != nil || got != portalInvalidPercentMarker {
		t.Fatal("overlapping spans from different decode passes must merge into one marker")
	}
}

func TestPortalPercentUTF8RepairBudgetPreservesNormalLargeText(t *testing.T) {
	text := strings.Repeat("x", 64*1024+1)
	got, err := SanitizePortalText(text)
	if err != nil || got != text {
		t.Fatal("normal text above the repair budget must keep the original 2MiB contract")
	}
	if _, err := SanitizePortalText(text + "%FF"); !errors.Is(err, ErrForbidden) {
		t.Fatal("already-failed text above the repair budget must remain rejected")
	}
}
