package modelcontext

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func newBracketRefRegistry() *sourceRegistry {
	registry := newSourceRegistry()
	registry.RegisterChunk(ChunkReference{ChunkID: "chunk-1", DocumentTitle: "Doc"})
	registry.RegisterWeb("https://example.com", "Example")
	return registry
}

func TestBracketRefNormalizationExpandsLikeAngleForm(t *testing.T) {
	registry := newBracketRefRegistry()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "scheme citation expands",
			in:   `依据 [ref id="chunk://1"]。`,
			want: `依据 <kb doc="Doc" chunk_id="chunk-1" />。`,
		},
		{
			name: "dropped-scheme number recovers the chunk",
			in:   `依据 [ref id="1"]。`,
			want: `依据 <kb doc="Doc" chunk_id="chunk-1" />。`,
		},
		{
			name: "single quotes expand",
			in:   `依据 [ref id='chunk://1']。`,
			want: `依据 <kb doc="Doc" chunk_id="chunk-1" />。`,
		},
		{
			name: "extra whitespace expands",
			in:   `依据 [ref  ID =  'chunk://1' ]。`,
			want: `依据 <kb doc="Doc" chunk_id="chunk-1" />。`,
		},
		{
			name: "legacy web spelling expands",
			in:   `来源 [ref id="w1"]。`,
			want: `来源 <web url="https://example.com" title="Example" />。`,
		},
		{
			name: "multiple citations expand",
			in:   `依据 [ref id="chunk://1"]，来源 [ref id="w1"]。`,
			want: `依据 <kb doc="Doc" chunk_id="chunk-1" />，来源 <web url="https://example.com" title="Example" />。`,
		},
		{
			name: "unregistered number is dropped",
			in:   `依据 [ref id="999"]。`,
			want: `依据 。`,
		},
		{
			name: "fabricated scheme is dropped",
			in:   `依据 [ref id="chunk://999"]。`,
			want: `依据 。`,
		},
		{
			name: "non-handle id stays literal bracket text",
			in:   `写法是 [ref id="example"]。`,
			want: `写法是 [ref id="example"]。`,
		},
		{
			name: "unquoted id stays literal bracket text",
			in:   `写法是 [ref id=example]。`,
			want: `写法是 [ref id=example]。`,
		},
		{
			name: "markdown link stays untouched",
			in:   `看 [这里](https://example.com/a) 与 [ref id="chunk://1"]。`,
			want: `看 [这里](https://example.com/a) 与 <kb doc="Doc" chunk_id="chunk-1" />。`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, registry.ExpandText(tc.in))
			var streamed strings.Builder
			decoder := newCitationStreamExpander(registry)
			for i := range len(tc.in) {
				streamed.WriteString(decoder.Feed(tc.in[i : i+1]))
			}
			streamed.WriteString(decoder.Flush())
			require.Equal(t, tc.want, streamed.String())
		})
	}
}

func TestBracketRefSplitAcrossChunks(t *testing.T) {
	registry := newBracketRefRegistry()
	text := `示例 [ref id="example"]，依据 [ref id="chunk://1"]，来源 [ref id="1"]。`
	want := registry.ExpandText(text)
	for split := 0; split <= len(text); split++ {
		decoder := newCitationStreamExpander(registry)
		got := decoder.Feed(text[:split]) + decoder.Feed(text[split:]) + decoder.Flush()
		require.Equal(t, want, got, "split at %d", split)
	}
}

func TestLiteralBracketSuffixIsPreserved(t *testing.T) {
	registry := newBracketRefRegistry()
	for _, tail := range []string{`[`, `[r`, `[re`, `[ref`, `[ref `, `[ref id`} {
		in := "Literal suffix: " + tail
		require.Equal(t, in, registry.ExpandText(in))
		require.Equal(t, in, streamText(t, registry, in))
	}
}

func TestTruncatedBracketRefIsDroppedAtFlush(t *testing.T) {
	registry := newBracketRefRegistry()
	for _, tail := range []string{
		`[ref id=`,
		`[ref id="`,
		`[ref id="chunk://1`,
		`[ref id="chunk://1"`,
		`[ref id="chunk://1" `,
	} {
		decoder := newCitationStreamExpander(registry)
		got := decoder.Feed("依据 ") + decoder.Feed(tail) + decoder.Flush()
		require.Equal(t, "依据 ", got, "tail %q", tail)
	}
}

func streamText(t *testing.T, registry *sourceRegistry, in string) string {
	t.Helper()
	var streamed strings.Builder
	decoder := newCitationStreamExpander(registry)
	for i := range len(in) {
		streamed.WriteString(decoder.Feed(in[i : i+1]))
	}
	streamed.WriteString(decoder.Flush())
	return streamed.String()
}

// A bracket candidate whose id quote never closes must not hold the rest of
// the answer: a "]" inside the open quote terminates the candidate, and the
// text after it streams through untouched (issue #6925 models regularly
// break the markup protocol).
func TestUnclosedQuoteKeepsFollowingText(t *testing.T) {
	registry := newBracketRefRegistry()
	in := `未闭合 [ref id="chunk://1] 的说法继续，没有再出现引号。`
	require.Equal(t, in, registry.ExpandText(in))
	require.Equal(t, in, streamText(t, registry, in))
}

// A candidate that is truncated by the end of the stream is dropped, and the
// non-streaming ExpandText path drops it the same way.
func TestTruncatedBracketRefMatchesExpandText(t *testing.T) {
	registry := newBracketRefRegistry()
	for _, tail := range []string{
		`[ref id=`,
		`[ref id="chunk://1`,
		`[ref id="chunk://1"`,
	} {
		in := `依据 ` + tail
		require.Equal(t, "依据 ", registry.ExpandText(in), "tail %q", tail)
		require.Equal(t, registry.ExpandText(in), streamText(t, registry, in), "tail %q", tail)
	}
}

// An unclosed candidate must not swallow the text that follows it, and a
// valid citation after it still expands on both paths.
func TestUnclosedQuoteDoesNotSwallowFollowingCitation(t *testing.T) {
	registry := newBracketRefRegistry()
	in := `未闭合 [ref id="chunk://1] 的说法，依据 [ref id="chunk://1"]。`
	want := `未闭合 [ref id="chunk://1] 的说法，依据 <kb doc="Doc" chunk_id="chunk-1" />。`
	require.Equal(t, want, registry.ExpandText(in))
	require.Equal(t, want, streamText(t, registry, in))
}

// The malformed-candidate handling must agree between the stream expander
// at every split point and the one-shot ExpandText path.
func TestUnclosedQuoteStreamMatchesExpandTextAtEverySplit(t *testing.T) {
	registry := newBracketRefRegistry()
	in := `未闭合 [ref id="chunk://1] 的说法，依据 [ref id="chunk://1"]。`
	want := registry.ExpandText(in)
	for split := 0; split <= len(in); split++ {
		decoder := newCitationStreamExpander(registry)
		got := decoder.Feed(in[:split]) + decoder.Feed(in[split:]) + decoder.Flush()
		require.Equal(t, want, got, "split at %d", split)
	}
}

func TestAngleRefWithDroppedSchemeRecoversChunk(t *testing.T) {
	registry := newBracketRefRegistry()
	require.Equal(t, `依据 <kb doc="Doc" chunk_id="chunk-1" />。`,
		registry.ExpandText(`依据 <ref id="1"/>。`))
}

func TestDroppedSchemePrefersChunkOverWeb(t *testing.T) {
	chunkOnly := newSourceRegistry()
	chunkOnly.RegisterChunk(ChunkReference{ChunkID: "chunk-1", DocumentTitle: "Doc"})
	require.Equal(t, `<kb doc="Doc" chunk_id="chunk-1" />`, chunkOnly.ExpandText(`[ref id="1"]`))

	webOnly := newSourceRegistry()
	webOnly.RegisterWeb("https://example.com", "Example")
	require.Equal(t, `<web url="https://example.com" title="Example" />`, webOnly.ExpandText(`[ref id="1"]`))
}

func TestDisabledCitationsStillNormalizeBracketRefs(t *testing.T) {
	registry := newSourceRegistry(false)
	registry.RegisterChunk(ChunkReference{ChunkID: "chunk-1", DocumentTitle: "Doc"})
	require.Equal(t, "protocol  done",
		registry.ExpandText("protocol [ref id=\"chunk://1\"] done"))
	require.Equal(t, "literal [ref id=\"example\"] done",
		registry.ExpandText("literal [ref id=\"example\"] done"))
}

func TestMalformedBracketBeforeAngleDoesNotStallStream(t *testing.T) {
	registry := newBracketRefRegistry()
	in := `prefix [ref id="chunk://1"<angle suffix`
	require.Equal(t, in, registry.ExpandText(in))
	require.Equal(t, in, streamText(t, registry, in))
}
