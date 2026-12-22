package searchutil

import "testing"

func TestScanMarkdownImageSpans(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []markdownImageSpan // nil: expect no span at all
	}{
		{
			name:    "plain destination",
			content: "![a](u1)",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 8, targetStart: 5, targetEnd: 7}},
		},
		{
			name:    "title containing closing paren stays inside the span",
			content: `![a](u1 "phase 1) done")`,
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 24, targetStart: 5, targetEnd: 23}},
		},
		{
			name:    "single-quoted title containing closing paren",
			content: `![a](u1 'x) y')`,
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 15, targetStart: 5, targetEnd: 14}},
		},
		{
			name:    "parenthesized title",
			content: `![a](u1 (x))`,
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 12, targetStart: 5, targetEnd: 11}},
		},
		{
			name:    "angle destination containing parens",
			content: "![a](<u(1).png>)",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 16, targetStart: 5, targetEnd: 15}},
		},
		{
			name:    "angle destination plus quoted title containing paren",
			content: `![a](<local://x.png> "stage 1) ok")`,
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 35, targetStart: 5, targetEnd: 34}},
		},
		{
			name:    "bare destination with balanced parens",
			content: "![a](u(1).png)",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 14, targetStart: 5, targetEnd: 13}},
		},
		{
			name:    "newline-separated title",
			content: "![a](u1\n\"title\")",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 16, targetStart: 5, targetEnd: 15}},
		},
		{
			name:    "escaped bang is not an image",
			content: `\![a](u1)`,
			want:    nil,
		},
		{
			name:    "unterminated title quote is not an image",
			content: `![a](u1 "unclosed)`,
			want:    nil,
		},
		{
			name:    "unterminated angle destination is not an image",
			content: "![a](<u1",
			want:    nil,
		},
		{
			name:    "empty destination still yields a span for callers to skip",
			content: "![a]()",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 6, targetStart: 5, targetEnd: 5}},
		},
		{
			name:    "adjacent images do not overlap",
			content: "![a](u1)![b](u2)",
			want: []markdownImageSpan{
				{imageStart: 0, imageEnd: 8, targetStart: 5, targetEnd: 7},
				{imageStart: 8, imageEnd: 16, targetStart: 13, targetEnd: 15},
			},
		},
		{
			name:    "trailing parentheses are not swallowed",
			content: "![a](u1) tail (text)",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 8, targetStart: 5, targetEnd: 7}},
		},
		{
			name:    "plain text before a link is not an image",
			content: "see ![note] and [docs](u1) inline",
			want:    nil,
		},
		{
			name:    "earlier unclosed image marker does not swallow a later image",
			content: "![note] and ![b](u2)",
			want:    []markdownImageSpan{{imageStart: 12, imageEnd: 20, targetStart: 17, targetEnd: 19}},
		},
		{
			name:    "balanced brackets in alt stay inside one image",
			content: "![a [b] c](u1)",
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 14, targetStart: 11, targetEnd: 13}},
		},
		{
			name:    "escaped bracket in alt does not close the label",
			content: `![a \] b](u1)`,
			want:    []markdownImageSpan{{imageStart: 0, imageEnd: 13, targetStart: 10, targetEnd: 12}},
		},
		{
			name:    "closing bracket not followed by target ends the search",
			content: "![a] text ](u1)",
			want:    nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := scanMarkdownImageSpans(c.content)
			if len(got) != len(c.want) {
				t.Fatalf("scanMarkdownImageSpans(%q) = %+v, want %+v", c.content, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("scanMarkdownImageSpans(%q)[%d] = %+v, want %+v", c.content, i, got[i], c.want[i])
				}
				if c.content[got[i].imageStart] != '!' || c.content[got[i].imageEnd-1] != ')' {
					t.Fatalf("span %+v does not start with '!' or end with ')' in %q", got[i], c.content)
				}
			}
		})
	}
}
