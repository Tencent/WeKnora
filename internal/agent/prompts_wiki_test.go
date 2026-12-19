package agent

import (
	"strings"
	"testing"
	"text/template"
)

func TestWikiGranularityGuidance_RoutesByKey(t *testing.T) {
	cases := map[string]string{
		"focused":    WikiGranularityGuidanceFocused,
		"standard":   WikiGranularityGuidanceStandard,
		"exhaustive": WikiGranularityGuidanceExhaustive,
	}
	for key, want := range cases {
		if got := WikiGranularityGuidance(key); got != want {
			t.Errorf("WikiGranularityGuidance(%q) returned unexpected block", key)
			_ = got
		}
	}
}

func TestWikiPageModifyRemovalNoticeOnlyForPureRetraction(t *testing.T) {
	tmpl, err := template.New("modify").Parse(WikiPageModifyUserPrompt)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		additions   string
		retractions string
		remaining   string
		wantNotice  bool
	}{
		{name: "new contribution", additions: "1", remaining: "1"},
		{name: "reparse swap", additions: "1", retractions: "1", remaining: "1"},
		{name: "deleted source", retractions: "1", wantNotice: true},
		{name: "deleted source with other sources left", retractions: "1", remaining: "1"},
		{name: "no source changes", remaining: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			if err := tmpl.Execute(&b, map[string]string{
				"HasAdditions": tc.additions, "HasRetractions": tc.retractions,
				"HasRemainingSources": tc.remaining,
			}); err != nil {
				t.Fatal(err)
			}
			got := strings.Contains(b.String(), "This page's primary source document was removed.")
			if got != tc.wantNotice {
				t.Errorf("removal notice present = %v, want %v", got, tc.wantNotice)
			}
		})
	}
}

func TestWikiGranularityGuidance_UnknownDefaultsToStandard(t *testing.T) {
	unknowns := []string{"", "FOCUSED", "detailed", "minimal", "full", "unknown"}
	for _, k := range unknowns {
		if WikiGranularityGuidance(k) != WikiGranularityGuidanceStandard {
			t.Errorf("WikiGranularityGuidance(%q) should fall back to STANDARD block", k)
		}
	}
}

// Sanity check that the three guidance blocks are meaningfully different.
// A regression (e.g. two constants accidentally pointing at the same string)
// would silently disable the user-facing level control.
func TestWikiGranularityGuidance_BlocksAreDistinct(t *testing.T) {
	blocks := []string{
		WikiGranularityGuidanceFocused,
		WikiGranularityGuidanceStandard,
		WikiGranularityGuidanceExhaustive,
	}
	seen := make(map[string]bool, len(blocks))
	for _, b := range blocks {
		if b == "" {
			t.Error("granularity guidance block must not be empty")
			continue
		}
		if seen[b] {
			t.Error("granularity guidance blocks must be distinct")
		}
		seen[b] = true
	}

	// Each block should name its mode, so the LLM can't silently get the
	// wrong guidance without us noticing in review.
	if !strings.Contains(WikiGranularityGuidanceFocused, "FOCUSED") {
		t.Error("focused block should self-identify")
	}
	if !strings.Contains(WikiGranularityGuidanceStandard, "STANDARD") {
		t.Error("standard block should self-identify")
	}
	if !strings.Contains(WikiGranularityGuidanceExhaustive, "EXHAUSTIVE") {
		t.Error("exhaustive block should self-identify")
	}
}

func renderWikiChunkCitation(t *testing.T, candidateSlugs, chunksXML, lang string) string {
	t.Helper()
	tmpl, err := template.New("cite").Parse(WikiChunkCitationPrompt)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, map[string]string{
		"CandidateSlugs": candidateSlugs,
		"ChunksXML":      chunksXML,
		"Language":       lang,
	}); err != nil {
		t.Fatalf("execute template: %v", err)
	}
	return b.String()
}

// TestWikiChunkCitationPrompt_StablePrefixAcrossBatches verifies the property
// that enables provider prefix caching (issue #1687): within one document the
// candidate slugs and the static rules are constant and only the per-batch
// <chunks> block changes, so everything up to <chunks> must be byte-identical
// across batches. If the static rules trailed <chunks> they would be re-billed
// on every batch and this prefix would diverge.
func TestWikiChunkCitationPrompt_StablePrefixAcrossBatches(t *testing.T) {
	const slugs = "entity/acme = Acme Corp\nconcept/rag = Retrieval-Augmented Generation"

	a := renderWikiChunkCitation(t, slugs, `<c id="c001">first batch text</c>`, "English")
	b := renderWikiChunkCitation(t, slugs, `<c id="c099">a completely different second batch</c>`, "English")

	// Match the standalone <chunks> tag line (the per-batch data block), not the
	// inline "<chunks> block" references inside the instructions prose.
	const marker = "\n<chunks>\n"
	ia := strings.Index(a, marker)
	ib := strings.Index(b, marker)
	if ia < 0 || ib < 0 {
		t.Fatalf("rendered prompt missing %q block", marker)
	}

	if a[:ia] != b[:ib] {
		t.Errorf("prompt prefix before <chunks> differs across batches — provider prefix cache will miss.\nA-prefix:\n%s\n---\nB-prefix:\n%s", a[:ia], b[:ib])
	}

	// The static rules and per-document candidate-slug block must live inside
	// that shared prefix, not after the varying chunks.
	for _, must := range []string{"### Primary task", "### JSON Formatting Rules", "\n<candidate_slugs>\n"} {
		if idx := strings.Index(a, must); idx < 0 || idx > ia {
			t.Errorf("%q must appear before <chunks> to be part of the cached prefix (idx=%d, chunks=%d)", must, idx, ia)
		}
	}
}

// TestWikiChunkCitationPrompt_PreservesPlaceholders guards against accidental
// loss of a template field during future reorders.
func TestWikiChunkCitationPrompt_PreservesPlaceholders(t *testing.T) {
	for _, field := range []string{"{{.Language}}", "{{.CandidateSlugs}}", "{{.ChunksXML}}"} {
		if !strings.Contains(WikiChunkCitationPrompt, field) {
			t.Errorf("WikiChunkCitationPrompt lost template field %q", field)
		}
	}
}

func TestWikiPageModifyUserPrompt_HidesInternalChunkHandles(t *testing.T) {
	combined := WikiPageModifySystemPrompt + "\n" + WikiPageModifyUserPrompt
	for _, guidance := range []string{
		"NEVER output them in the page body or summary",
		"Source associations are stored separately by the system",
		"clean Markdown without inline chunk IDs",
	} {
		if !strings.Contains(combined, guidance) {
			t.Errorf("WikiPageModifyUserPrompt missing chunk-handle guidance %q", guidance)
		}
	}

	for _, obsolete := range []string{"Preserve Citations", "followed by an inline citation"} {
		if strings.Contains(combined, obsolete) {
			t.Errorf("WikiPageModifyUserPrompt still contains obsolete inline-citation rule %q", obsolete)
		}
	}
}

func renderWikiPageModify(t *testing.T, sourceContexts, title string) string {
	t.Helper()
	tmpl, err := template.New("modify").Parse(WikiPageModifyUserPrompt)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, map[string]string{
		"HasAdditions":         "1",
		"SharedSourceContexts": sourceContexts,
		"PageSlug":             "concept/" + strings.ToLower(title),
		"PageTitle":            title,
		"PageType":             "concept",
		"ExistingContent":      "(New page)",
		"NewContent":           "page-specific chunks for " + title,
		"Language":             "English",
	}); err != nil {
		t.Fatalf("execute template: %v", err)
	}
	return b.String()
}

func TestWikiPageModifyUserPrompt_SharedSourceContextPrecedesPageVariables(t *testing.T) {
	const shared = "<document><title>Same Source</title><context>long shared summary</context></document>"
	a := renderWikiPageModify(t, shared, "Alpha")
	b := renderWikiPageModify(t, shared, "Beta")
	marker := "\n<page_metadata>\n"
	ia, ib := strings.Index(a, marker), strings.Index(b, marker)
	if ia < 0 || ib < 0 {
		t.Fatalf("rendered prompt missing page metadata marker")
	}
	if a[:ia] != b[:ib] {
		t.Fatalf("shared source prefix differs across pages\nA: %s\nB: %s", a[:ia], b[:ib])
	}
	if !strings.Contains(a[:ia], shared) {
		t.Fatalf("shared source context is not part of the cacheable prefix: %s", a[:ia])
	}
}

func renderWikiPrompt(t *testing.T, name, tpl string, data map[string]string) string {
	t.Helper()
	parsed, err := template.New(name).Parse(tpl)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	var b strings.Builder
	if err := parsed.Execute(&b, data); err != nil {
		t.Fatalf("execute %s: %v", name, err)
	}
	return b.String()
}

// TestWikiPrompts_StablePrefixAcrossDynamicInputs verifies that the reordered
// wiki templates place static instructions and output schemas before per-call
// dynamic payloads so providers can reuse the shared prefix across requests
// (issue #6775, following #1705).
func TestWikiPrompts_StablePrefixAcrossDynamicInputs(t *testing.T) {
	cases := []struct {
		name         string
		tpl          string
		marker       string
		dataA        map[string]string
		dataB        map[string]string
		mustInPrefix []string
		mustInA      []string
		mustInB      []string
	}{
		{
			name:   "WikiTaxonomyPlanPrompt",
			tpl:    WikiTaxonomyPlanPrompt,
			marker: "\n<existing_folders>\n",
			dataA: map[string]string{
				"Language":         "English",
				"ExistingTaxonomy": "- Organizations",
				"Items":            "- slug: entity/acme | title: Acme",
			},
			dataB: map[string]string{
				"Language":         "English",
				"ExistingTaxonomy": "- People\n- Places",
				"Items":            "- slug: concept/rag | title: RAG",
			},
			mustInPrefix: []string{"<instructions>", "### JSON Formatting Rules", "Output format:"},
			mustInA:      []string{"- Organizations", "entity/acme"},
			mustInB:      []string{"- People", "concept/rag"},
		},
		{
			name:   "WikiSummaryPrompt",
			tpl:    WikiSummaryPrompt,
			marker: "\n<document>\n",
			dataA: map[string]string{
				"Language":       "English",
				"Content":        "First document body about Acme.",
				"ExtractedSlugs": "[[entity/acme]] = Acme",
			},
			dataB: map[string]string{
				"Language":       "English",
				"Content":        "Completely different second document body.",
				"ExtractedSlugs": "[[concept/rag]] = RAG",
			},
			mustInPrefix: []string{
				"<instructions>",
				"**Wiki-link rule**",
				"**Empty content rule**",
				"Output the SUMMARY line first",
			},
			mustInA: []string{"First document body about Acme.", "[[entity/acme]] = Acme"},
			mustInB: []string{"Completely different second document body.", "[[concept/rag]] = RAG"},
		},
		{
			name:   "WikiKnowledgeExtractPrompt",
			tpl:    WikiKnowledgeExtractPrompt,
			marker: "\n<previous_slugs>\n",
			dataA: map[string]string{
				"Language":      "English",
				"PreviousSlugs": "- entity/acme",
				"Content":       "Document A text.",
			},
			dataB: map[string]string{
				"Language":      "English",
				"PreviousSlugs": "(none — this is a new document)",
				"Content":       "Document B text.",
			},
			mustInPrefix: []string{
				"<instructions>",
				"### Slug Continuity Rules",
				"### Deduplication Rules",
				"### JSON Formatting Rules",
				"Output ONLY valid JSON.",
			},
			mustInA: []string{"- entity/acme", "Document A text."},
			mustInB: []string{"(none — this is a new document)", "Document B text."},
		},
		{
			name:   "WikiCandidateSlugPrompt",
			tpl:    WikiCandidateSlugPrompt,
			marker: "\n<previous_slugs>\n",
			dataA: map[string]string{
				"Language":            "English",
				"Granularity":         "standard",
				"GranularityGuidance": WikiGranularityGuidance("standard"),
				"PreviousSlugs":       "- entity/acme",
				"Content":             "Document A text.",
			},
			dataB: map[string]string{
				"Language":            "English",
				"Granularity":         "standard",
				"GranularityGuidance": WikiGranularityGuidance("standard"),
				"PreviousSlugs":       "(none — this is a new document)",
				"Content":             "Document B text.",
			},
			mustInPrefix: []string{
				"<instructions>",
				"### Extraction Scope (Granularity: standard)",
				"### Slug Continuity Rules",
				"### JSON Formatting Rules",
				"Output ONLY valid JSON.",
			},
			mustInA: []string{"- entity/acme", "Document A text."},
			mustInB: []string{"(none — this is a new document)", "Document B text."},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := renderWikiPrompt(t, tc.name+"-a", tc.tpl, tc.dataA)
			b := renderWikiPrompt(t, tc.name+"-b", tc.tpl, tc.dataB)

			ia := strings.Index(a, tc.marker)
			ib := strings.Index(b, tc.marker)
			if ia < 0 || ib < 0 {
				t.Fatalf("rendered prompt missing dynamic marker %q", tc.marker)
			}
			if a[:ia] != b[:ib] {
				t.Errorf("prefix before %q differs across dynamic inputs", tc.marker)
			}
			for _, must := range tc.mustInPrefix {
				if idx := strings.Index(a, must); idx < 0 || idx > ia {
					t.Errorf("%q must appear before %q (idx=%d, marker=%d)", must, tc.marker, idx, ia)
				}
			}
			for _, want := range tc.mustInA {
				if !strings.Contains(a, want) {
					t.Errorf("rendered output A missing dynamic content %q", want)
				}
			}
			for _, want := range tc.mustInB {
				if !strings.Contains(b, want) {
					t.Errorf("rendered output B missing dynamic content %q", want)
				}
			}
		})
	}
}

// TestWikiPrompts_PreservesPlaceholders guards against accidental loss of
// template variables or stale directional references during prompt reorders.
func TestWikiPrompts_PreservesPlaceholders(t *testing.T) {
	cases := []struct {
		name   string
		tpl    string
		fields []string
	}{
		{
			name:   "WikiTaxonomyPlanPrompt",
			tpl:    WikiTaxonomyPlanPrompt,
			fields: []string{"{{.Language}}", "{{.ExistingTaxonomy}}", "{{.Items}}"},
		},
		{
			name:   "WikiSummaryPrompt",
			tpl:    WikiSummaryPrompt,
			fields: []string{"{{.Language}}", "{{.Content}}", "{{.ExtractedSlugs}}"},
		},
		{
			name:   "WikiKnowledgeExtractPrompt",
			tpl:    WikiKnowledgeExtractPrompt,
			fields: []string{"{{.Language}}", "{{.PreviousSlugs}}", "{{.Content}}"},
		},
		{
			name: "WikiCandidateSlugPrompt",
			tpl:  WikiCandidateSlugPrompt,
			fields: []string{
				"{{.Language}}",
				"{{.Granularity}}",
				"{{.GranularityGuidance}}",
				"{{.PreviousSlugs}}",
				"{{.Content}}",
			},
		},
	}

	staleRefs := []string{
		"<content> block above",
		"available_wiki_pages list above",
		"previous slugs are provided above",
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, field := range tc.fields {
				if !strings.Contains(tc.tpl, field) {
					t.Errorf("%s lost template field %q", tc.name, field)
				}
			}
			for _, stale := range staleRefs {
				if strings.Contains(tc.tpl, stale) {
					t.Errorf("%s still contains stale directional phrase %q", tc.name, stale)
				}
			}
		})
	}
}

func TestWikiSummarySegmentPrompt_StablePrefixAcrossSegments(t *testing.T) {
	tmpl, err := template.New("segment").Parse(WikiSummarySegmentPrompt)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	render := func(part, content string) string {
		var b strings.Builder
		if err := tmpl.Execute(&b, map[string]string{
			"Language":       "Chinese",
			"ExtractedSlugs": "- [[entity/order-svc]] = 订单服务\n",
			"PartIndex":      part,
			"TotalParts":     "4",
			"Content":        content,
		}); err != nil {
			t.Fatalf("execute template: %v", err)
		}
		return b.String()
	}

	a := render("1", "四月故障记录")
	b := render("4", "六月故障记录")
	const marker = "\n<document_segment "
	ia, ib := strings.Index(a, marker), strings.Index(b, marker)
	if ia < 0 || ib < 0 {
		t.Fatalf("rendered prompt missing %q marker", marker)
	}
	if a[:ia] != b[:ib] {
		t.Errorf("segment summary prompt prefix differs across parts — provider prefix cache will miss")
	}
	for _, must := range []string{"<instructions>", "\n<available_wiki_pages>\n"} {
		if idx := strings.Index(a, must); idx < 0 || idx > ia {
			t.Errorf("%q must appear before <document_segment> for prefix caching", must)
		}
	}
}

func TestWikiSummaryMergePrompt_PreservesContract(t *testing.T) {
	for _, field := range []string{
		"{{.TotalParts}}",
		"{{.SegmentSummaries}}",
		"{{.ExtractedSlugs}}",
		"{{.Language}}",
		"SUMMARY:",
		"## Key Takeaways",
	} {
		if !strings.Contains(WikiSummaryMergePrompt, field) {
			t.Errorf("WikiSummaryMergePrompt missing required token %q", field)
		}
	}
}
