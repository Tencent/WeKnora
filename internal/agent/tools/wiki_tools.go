package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// wikiIndexAgentTopK is the per-type cap applied when synthesizing the
// index overview for wiki_read_page('index'). The agent uses the overview
// to get a sense of the wiki's shape; any deeper exploration should go
// through wiki_search. Keeping the cap small bounds the content envelope
// served to the LLM, which is the main reason this synthesis exists.
const wikiIndexAgentTopK = 20

// renderIndexOverviewForAgent formats a WikiIndexResponse as a compact
// markdown block suitable for embedding inside the <content> tag that
// wiki_read_page returns. We deliberately keep the structure almost
// identical to the legacy "intro + ## Type (N)\n[[slug]] — summary"
// markdown so existing agent prompts (prompts_wiki.go) that reason
// about index layouts do not need retraining.
func renderIndexOverviewForAgent(resp *types.WikiIndexResponse) string {
	var sb strings.Builder
	// Intro may still carry a legacy inline directory on KBs that
	// haven't been re-ingested since the index refactor — clip
	// everything from the first "\n## " heading onwards so the model
	// doesn't see the old directory alongside the live top-K below.
	intro := strings.TrimSpace(resp.Intro)
	if idx := strings.Index(intro, "\n## "); idx >= 0 {
		intro = strings.TrimSpace(intro[:idx])
	}
	if intro != "" {
		sb.WriteString(intro)
		sb.WriteString("\n")
	}

	typeLabels := map[string]string{
		types.WikiPageTypeSummary:    "Summary",
		types.WikiPageTypeEntity:     "Entity",
		types.WikiPageTypeConcept:    "Concept",
		types.WikiPageTypeSynthesis:  "Synthesis",
		types.WikiPageTypeComparison: "Comparison",
	}

	nonEmpty := 0
	for _, g := range resp.Groups {
		if g.Total == 0 {
			continue
		}
		label := typeLabels[g.Type]
		if label == "" {
			label = g.Type
		}
		if int64(len(g.Items)) < g.Total {
			fmt.Fprintf(&sb, "\n## %s (%d total, showing top %d)\n\n", label, g.Total, len(g.Items))
		} else {
			fmt.Fprintf(&sb, "\n## %s (%d)\n\n", label, g.Total)
		}
		for _, item := range g.Items {
			// Emit [[slug|title]] so the LLM sees the human-readable
			// name next to the slug it needs for downstream tool calls
			// (wiki_read_page, wiki_search by title, etc.). Falling back
			// to the slug when a page has no title keeps the wiki-link
			// syntactically valid either way.
			display := item.Title
			if display == "" {
				display = item.Slug
			}
			if item.Summary != "" {
				fmt.Fprintf(&sb, "[[%s|%s]] — %s\n", item.Slug, display, item.Summary)
			} else {
				fmt.Fprintf(&sb, "[[%s|%s]]\n", item.Slug, display)
			}
		}
		nonEmpty++
	}

	if nonEmpty == 0 {
		sb.WriteString("\n*No wiki pages yet. Upload documents to get started.*\n")
	} else {
		sb.WriteString("\n_To explore more pages under any category, use wiki_search with a query, or read a specific slug directly._\n")
	}
	return sb.String()
}

// ---- wiki_read_page ----

// WikiScope describes the effective retrieval scope for a single wiki
// knowledge base within an agent session.
//
//   - KnowledgeBaseID: the wiki KB to search.
//   - KnowledgeIDs: OPTIONAL whitelist of source knowledge (document) IDs.
//     When non-empty, a wiki page is only surfaced if its SourceRefs
//     intersect this set. Used to honour user-level @mentions that pin the
//     search to specific documents inside a KB.
//   - TagIDs: OPTIONAL whitelist of document tags. When non-empty, a wiki page
//     is only surfaced if at least one of its SourceRefs belongs to any tag.
type WikiScope struct {
	SemanticSearch  bool
	KnowledgeBaseID string
	KnowledgeIDs    []string
	TagIDs          []string
}

// NewWikiScopesFromKBIDs is a convenience constructor for callers that only
// carry plain KB IDs and don't need per-document filtering (e.g. legacy tests).
func NewWikiScopesFromKBIDs(kbIDs []string) []WikiScope {
	// Deduplicate defensively: resolveUniqueWikiPage counts one hit per scope
	// as a distinct owner, so a duplicated KB ID would misreport a unique slug
	// as ambiguous.
	deduped := dedupNonEmptyStrings(kbIDs)
	scopes := make([]WikiScope, 0, len(deduped))
	for _, id := range deduped {
		scopes = append(scopes, WikiScope{KnowledgeBaseID: id})
	}
	return scopes
}

// NewWikiScopesFromSearchTargets merges all targets for a Wiki KB into one
// scope. SearchTargets are alternatives selected by the user, so document and
// tag constraints are combined as a union; an unrestricted whole-KB target
// supersedes narrower targets for that KB.
func NewWikiScopesFromSearchTargets(searchTargets types.SearchTargets, wikiKBIDs []string) []WikiScope {
	allowed := make(map[string]struct{}, len(wikiKBIDs))
	for _, kbID := range dedupNonEmptyStrings(wikiKBIDs) {
		allowed[kbID] = struct{}{}
	}
	type accumulatedScope struct {
		WikiScope
		unrestricted bool
	}
	byKB := make(map[string]*accumulatedScope, len(allowed))
	for _, target := range searchTargets {
		if target == nil {
			continue
		}
		if _, ok := allowed[target.KnowledgeBaseID]; !ok {
			continue
		}
		targetKnowledgeIDs, targetTagIDs := searchTargetScope(target)
		wholeKB := searchTargetIsWholeKB(target)
		if !wholeKB && len(targetKnowledgeIDs) == 0 && len(targetTagIDs) == 0 {
			// A malformed empty document target must not silently become
			// whole-KB authorization.
			continue
		}
		scope := byKB[target.KnowledgeBaseID]
		if scope == nil {
			scope = &accumulatedScope{WikiScope: WikiScope{KnowledgeBaseID: target.KnowledgeBaseID}}
			byKB[target.KnowledgeBaseID] = scope
		}
		if wholeKB {
			scope.unrestricted = true
			continue
		}
		scope.KnowledgeIDs = append(scope.KnowledgeIDs, targetKnowledgeIDs...)
		scope.TagIDs = append(scope.TagIDs, targetTagIDs...)
	}

	scopes := make([]WikiScope, 0, len(allowed))
	for _, kbID := range dedupNonEmptyStrings(wikiKBIDs) {
		scope := byKB[kbID]
		if scope == nil {
			continue
		}
		if scope.unrestricted {
			scopes = append(scopes, WikiScope{KnowledgeBaseID: kbID})
			continue
		}
		scope.KnowledgeIDs = dedupNonEmptyStrings(scope.KnowledgeIDs)
		scope.TagIDs = dedupNonEmptyStrings(scope.TagIDs)
		scopes = append(scopes, scope.WikiScope)
	}
	return scopes
}

// scopeKnowledgeFilter returns the server-enforced knowledge-ID whitelist for
// a KB, derived purely from the agent scope (never from tool arguments).
// The model does not see this filter; it is applied silently by Execute.
//
// Returns (filterSet, hasFilter). When hasFilter is false, no filtering is
// applied to pages from this KB.
func scopeKnowledgeFilter(scope WikiScope) (map[string]bool, bool) {
	if len(scope.KnowledgeIDs) == 0 {
		return nil, false
	}
	set := make(map[string]bool, len(scope.KnowledgeIDs))
	for _, id := range scope.KnowledgeIDs {
		if id != "" {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return nil, false
	}
	return set, true
}

// isStructuralPage reports whether a page is the wiki-level index rather than
// a content page tied to specific source documents. The index is never
// filtered by knowledge_ids scope because it describes wiki topology.
func isStructuralPage(page *types.WikiPage) bool {
	if page == nil {
		return false
	}
	return page.PageType == types.WikiPageTypeIndex
}

// registerLinkedSlugs records the KB that owns this page for every slug the
// page links to (outbound) or is linked from (inbound). Wiki links are
// KB-local — a `[[slug]]` inside page X in KB A always refers to another
// page in KB A — so sharing the KB mapping with neighbours is safe and lets
// the frontend resolve a slug the model echoed from a page body (e.g. an
// `index` page's table of contents) without an extra round trip.
func registerLinkedSlugs(foundKBs map[string][]string, page *types.WikiPage, kbID string) {
	if page == nil || kbID == "" {
		return
	}
	add := func(slug string) {
		if slug == "" {
			return
		}
		for _, existing := range foundKBs[slug] {
			if existing == kbID {
				return
			}
		}
		foundKBs[slug] = append(foundKBs[slug], kbID)
	}
	for _, s := range page.OutLinks {
		add(s)
	}
	for _, s := range page.InLinks {
		add(s)
	}
}

// pageIntersectsKnowledgeIDs reports whether at least one of the page's source
// documents is in the allowed whitelist. Callers must already have established
// that the page has attributable provenance; pagePassesWikiScope owns the
// fail-closed handling of structural and uncited pages.
func pageIntersectsKnowledgeIDs(page *types.WikiPage, allowed map[string]bool) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, kid := range page.SourceKnowledgeIDs() {
		if allowed[kid] {
			return true
		}
	}
	return false
}

const (
	// wikiScopedSearchOverfetch and wikiScopedSearchMaxFetch bound how many
	// pages a scoped wiki_search asks for before filtering by scope.
	wikiScopedSearchOverfetch = 5
	wikiScopedSearchMaxFetch  = 100
)

// WikiPageInScope applies the same source-document and tag restrictions used
// by Wiki reads to page metadata surfaced outside the tool execution path.
func WikiPageInScope(
	ctx context.Context, page *types.WikiPage, scope WikiScope, knowledgeService interfaces.KnowledgeService,
) (bool, error) {
	if page == nil || (page.KnowledgeBaseID != "" && page.KnowledgeBaseID != scope.KnowledgeBaseID) {
		return false, nil
	}
	var fetchTags knowledgeTagsFetcher
	if knowledgeService != nil {
		fetchTags = knowledgeService.GetKnowledgeTags
	}
	return pagePassesWikiScope(ctx, page, scope, fetchTags)
}

func pagePassesWikiScope(
	ctx context.Context,
	page *types.WikiPage,
	scope WikiScope,
	fetchTags knowledgeTagsFetcher,
) (bool, error) {
	allowed, hasKnowledgeFilter := scopeKnowledgeFilter(scope)
	tagIDs := dedupNonEmptyStrings(scope.TagIDs)
	if !hasKnowledgeFilter && len(tagIDs) == 0 {
		return true, nil
	}
	// Under a document/tag-constrained scope, every surfaced page must prove
	// provenance. Structural pages and uncited pages describe the whole Wiki
	// and cannot be safely attributed to the selected subset; wiki_search is
	// still available for scoped discovery.
	if isStructuralPage(page) {
		return false, nil
	}
	sourceKnowledgeIDs := page.SourceKnowledgeIDs()
	if len(sourceKnowledgeIDs) == 0 {
		return false, nil
	}
	if hasKnowledgeFilter && pageIntersectsKnowledgeIDs(page, allowed) {
		return true, nil
	}
	if len(tagIDs) == 0 {
		return false, nil
	}
	matches, err := knowledgeIDsMatchingAnyTag(ctx, sourceKnowledgeIDs, tagIDs, fetchTags)
	if err != nil {
		return false, err
	}
	return len(matches) > 0, nil
}

// A shared root may pass a scoped read via just one document. Only render
// the selected documents' individual notes, including in resource discovery.
func scopedWikiSections(
	ctx context.Context, page *types.WikiPage, scope WikiScope, fetch knowledgeTagsFetcher,
) (*types.WikiPage, error) {
	if len(page.Contributions) == 0 {
		return page, nil
	}
	allowed, filtered := scopeKnowledgeFilter(scope)
	tags := dedupNonEmptyStrings(scope.TagIDs)
	if !filtered && len(tags) == 0 {
		return page, nil
	}
	matches, err := knowledgeIDsMatchingAnyTag(ctx, page.SourceKnowledgeIDs(), tags, fetch)
	if err != nil {
		return nil, err
	}
	view := *page
	view.SourceRefs = nil
	view.Contributions = nil
	for _, ref := range page.SourceRefs {
		id := types.WikiSourceKnowledgeID(ref)
		if allowed[id] || matches[id] {
			view.SourceRefs = append(view.SourceRefs, ref)
		}
	}
	for _, note := range page.Contributions {
		if allowed[note.KnowledgeID] || matches[note.KnowledgeID] {
			view.Contributions = append(view.Contributions, note)
		}
	}
	return &view, nil
}

const (
	// wikiMaxLinkSummaries bounds how many neighbour summaries are inlined per
	// link section, and wikiLinkSummaryMaxRunes bounds each one. A hub page can
	// carry dozens of links, and inlining every full summary used to spend more
	// of the output budget than the page bodies the caller asked for.
	wikiMaxLinkSummaries    = 20
	wikiLinkSummaryMaxRunes = 150

	// wikiMinPageBody is the smallest body slice worth rendering. When the
	// budget cannot give every resolved page at least this much, trailing pages
	// are named in <omitted_pages> instead of being cut mid-tag: a half-rendered
	// <wiki_page> is unparseable for the UI and silently misleading to the model.
	wikiMinPageBody = 400

	// wikiBudgetReserve holds back room for the <errors>, <truncated_pages> and
	// <omitted_pages> trailers appended after the pages are rendered. It covers
	// their fixed text and the few slugs an ordinary batch names; the slug lines
	// themselves are charged exactly once they outgrow this reserve, because a
	// wide batch can name a page per line (wikiReadPageTrailerBound).
	wikiBudgetReserve = 600

	// wikiOmittedBodyMarker stands in for a body the budget cannot start to
	// hold. A page carrying it is the smallest render the page section can
	// produce, so it also sets the floor below which a page is dropped by name
	// instead of being emitted oversized.
	wikiOmittedBodyMarker = "(body omitted: output budget exhausted)"

	// wikiCompactTrailerMaxLines is the most slug lines the compact trailers
	// list in total once the full trailers no longer fit the ceiling. Each list
	// names up to its share of the allowance and summarises the rest as
	// "... and N more": the count still tells the model that pages were cut or
	// dropped, and the block keeps a size the page budget can be charged for.
	wikiCompactTrailerMaxLines = 12

	// wikiCompactErrorRunes clips one error line of the compact trailers.
	// Errors carry free text, so a fixed per-line width is what keeps that
	// block bounded.
	wikiCompactErrorRunes = 80

	// The trailers appended after the pages. Each names one slug per line, so
	// their size grows with the batch and wikiBudgetReserve is only a floor.
	wikiTruncatedTrailer = "\n\n<truncated_pages reason=\"output budget exceeded\">\n%s\n</truncated_pages>" +
		"\n<hint>Only the head and tail of these pages are shown; the middle was cut to " +
		"fit the output budget. Read each slug on its own before rewriting it with " +
		"wiki_write_page, which replaces the whole page.</hint>"
	wikiOmittedTrailer = "\n\n<omitted_pages reason=\"output budget exceeded\">\n%s\n</omitted_pages>" +
		"\n<hint>These pages were resolved but not rendered. " +
		"Call wiki_read_page again with fewer slugs to read them.</hint>"
	wikiErrorsTrailer = "\n\n<errors>\n%s\n</errors>"

	// The same trailers with one-line hints, used only when the ceiling is too
	// small for the full text plus the page it describes. The tag names, order
	// and reason attribute stay identical so the UI and the model read them the
	// same way.
	wikiTruncatedTrailerCompact = "\n\n<truncated_pages reason=\"output budget exceeded\">\n%s\n</truncated_pages>" +
		"\n<hint>Only the head and tail of these pages are shown; read each one on its own " +
		"before rewriting it with wiki_write_page.</hint>"
	wikiOmittedTrailerCompact = "\n\n<omitted_pages reason=\"output budget exceeded\">\n%s\n</omitted_pages>" +
		"\n<hint>These pages were not rendered; read them with fewer slugs at a time.</hint>"

	// wikiTrailerMoreFormat summarises the slugs a compact trailer cannot name.
	wikiTrailerMoreFormat = "... and %d more"
)

// pendingWikiPage is a resolved page whose neighbour summaries, sources and
// body have been gathered but whose rendered size is not yet decided.
type pendingWikiPage struct {
	page     *types.WikiPage
	kbID     string
	outLinks []string
	inLinks  []string
	sources  []string
	body     string
}

func (p pendingWikiPage) render(body string) string {
	return fmt.Sprintf(`<wiki_page>
<metadata>
<knowledge_base_id>%s</knowledge_base_id>
<link>[[%s|%s]]</link>
<type>%s</type>
<aliases>%s</aliases>
</metadata>
<relationships>
<links_to>%s</links_to>
<linked_from>%s</linked_from>
</relationships>
<sources>
%s
</sources>
<summary>
%s
</summary>
<content>
%s
</content>
</wiki_page>`,
		p.kbID,
		p.page.Slug, p.page.Title, p.page.PageType,
		strings.Join(p.page.Aliases, ", "),
		strings.Join(p.outLinks, ", "),
		strings.Join(p.inLinks, ", "),
		strings.Join(p.sources, "\n"),
		p.page.Summary,
		body,
	)
}

// renderWikiPagesWithinBudget renders a batch of pages so that the result fits
// the tool output ceiling with every page still well-formed. Pages are trimmed
// by fair-sharing the body budget, and only when even a minimal body no longer
// fits are trailing pages dropped — by name, so the model knows to re-read them.
// The last page survives on a stub body; below that floor it is dropped by name
// too, so the result never overruns the ceiling.
//
// reserve is the room held back for the trailers appended after the pages
// (wikiBudgetReserve for a normal batch).
//
// It returns the joined output plus the slugs whose body was trimmed and the
// slugs that were not rendered at all.
// wikiResourceRefCollector deduplicates canonical resource:// handles returned
// in rendered wiki output, pairing each handle with the exact knowledge base
// that produced it so multi-KB batches never cross-attribute evidence.
type wikiResourceRefCollector struct {
	seen map[string]struct{}
	refs []map[string]interface{}
}

func (c *wikiResourceRefCollector) addFromText(kbID, text string) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" || text == "" {
		return
	}
	for _, ref := range types.ScanResourceReferences(text) {
		key := kbID + "\x00" + ref
		if c.seen == nil {
			c.seen = make(map[string]struct{})
		}
		if _, exists := c.seen[key]; exists {
			continue
		}
		c.seen[key] = struct{}{}
		c.refs = append(c.refs, map[string]interface{}{
			"knowledge_base_id": kbID,
			"url":               ref,
		})
	}
}

func renderWikiPagesWithinBudget(
	pages []pendingWikiPage, budget, reserve int,
) (string, []string, []string, []map[string]interface{}) {
	if len(pages) == 0 {
		return "", nil, nil, nil
	}

	const separator = "\n\n"
	separatorCost := utf8.RuneCountInString(separator)

	rendered := make([]string, len(pages))
	bodySizes := make([]int, len(pages))
	overheads := make([]int, len(pages))
	total := separatorCost * (len(pages) - 1)
	for i, p := range pages {
		rendered[i] = p.render(p.body)
		size := utf8.RuneCountInString(rendered[i])
		bodySizes[i] = utf8.RuneCountInString(p.body)
		overheads[i] = size - bodySizes[i]
		total += size
	}

	usable := budget - reserve
	if usable <= 0 {
		// No room for a page at all: name them all as omitted rather than hand
		// back an oversized render for the registry to cut mid-tag.
		omitted := make([]string, 0, len(pages))
		for _, p := range pages {
			omitted = append(omitted, p.page.Slug)
		}
		return "", nil, omitted, nil
	}
	if total <= usable {
		var refs wikiResourceRefCollector
		for i, p := range pages {
			refs.addFromText(p.kbID, rendered[i])
		}
		return strings.Join(rendered, separator), nil, nil, refs.refs
	}

	fixedCost := func(keep int) int {
		cost := separatorCost * (keep - 1)
		for i := 0; i < keep; i++ {
			cost += overheads[i]
		}
		return cost
	}

	keep := len(pages)
	for keep > 1 && fixedCost(keep)+keep*wikiMinPageBody > usable {
		keep--
	}
	// The last page survives on a stub body; when even that would overrun the
	// ceiling the page is dropped by name instead of being emitted oversized.
	if fixedCost(1)+utf8.RuneCountInString(wikiOmittedBodyMarker) > usable {
		keep = 0
	}
	var omitted []string
	for _, p := range pages[keep:] {
		omitted = append(omitted, p.page.Slug)
	}
	if keep == 0 {
		return "", nil, omitted, nil
	}

	caps := splitBudgetFairly(usable-fixedCost(keep), bodySizes[:keep])
	outputs := make([]string, keep)
	var truncated []string
	var refs wikiResourceRefCollector
	for i := 0; i < keep; i++ {
		if caps[i] >= bodySizes[i] {
			outputs[i] = rendered[i]
			refs.addFromText(pages[i].kbID, outputs[i])
			continue
		}
		body := wikiOmittedBodyMarker
		if caps[i] > 0 {
			body = TruncateToolOutput(pages[i].body, caps[i])
		}
		outputs[i] = pages[i].render(body)
		refs.addFromText(pages[i].kbID, outputs[i])
		truncated = append(truncated, pages[i].page.Slug)
	}
	return strings.Join(outputs, separator), truncated, omitted, refs.refs
}

// wikiReadPageTrailers renders the trailers appended after the pages: the slugs
// whose body was cut, the slugs that were not rendered at all, and the lookup
// errors.
func wikiReadPageTrailers(errs, truncatedSlugs, omittedSlugs []string) string {
	var trailers strings.Builder
	if len(truncatedSlugs) > 0 {
		fmt.Fprintf(&trailers, wikiTruncatedTrailer, strings.Join(truncatedSlugs, "\n"))
	}
	if len(omittedSlugs) > 0 {
		fmt.Fprintf(&trailers, wikiOmittedTrailer, strings.Join(omittedSlugs, "\n"))
	}
	if len(errs) > 0 {
		fmt.Fprintf(&trailers, wikiErrorsTrailer, strings.Join(errs, "\n"))
	}
	return trailers.String()
}

// wikiReadPageTrailerBound returns the rune size of the largest trailer this
// batch can produce, for charging the slugs' lines to the page budget up front.
// A page is either trimmed or dropped but never both, so even though either
// list can grow to the whole batch, at most one line per resolved page is ever
// named. The bound is therefore the fixed trailer text plus one line per slug.
func wikiReadPageTrailerBound(pages []pendingWikiPage, errs []string) int {
	// Formatting each trailer with an empty slug list yields its fixed text.
	bound := utf8.RuneCountInString(fmt.Sprintf(wikiTruncatedTrailer, "")) +
		utf8.RuneCountInString(fmt.Sprintf(wikiOmittedTrailer, ""))
	if len(errs) > 0 {
		bound += utf8.RuneCountInString(fmt.Sprintf(wikiErrorsTrailer, strings.Join(errs, "\n")))
	}
	for _, p := range pages {
		bound += utf8.RuneCountInString(p.page.Slug) + 1
	}
	return bound
}

// wikiTrailerSlugBlock renders one entry per line, naming at most maxLines of
// them and summarising the remainder by count. Nothing is dropped silently: the
// entries left out are still reported through the tool's Data and the count
// keeps the truncation visible in the output.
func wikiTrailerSlugBlock(items []string, maxLines int) string {
	if maxLines >= len(items) {
		return strings.Join(items, "\n")
	}
	more := fmt.Sprintf(wikiTrailerMoreFormat, len(items)-maxLines)
	if maxLines <= 0 {
		return more
	}
	return strings.Join(items[:maxLines], "\n") + "\n" + more
}

// wikiCompactAllowance splits the compact line allowance between the two slug
// lists, so a batch that both cuts and drops pages still names a page from each
// category before either list falls back to a count.
func wikiCompactAllowance(maxLines int) (truncated, omitted int) {
	truncated = (maxLines + 1) / 2
	return truncated, maxLines - truncated
}

// wikiCompactErrorsBlock renders the <errors> body of the compact trailers: one
// clipped line per error, with the overflow counted.
func wikiCompactErrorsBlock(errs []string, maxLines int) string {
	lines := make([]string, 0, len(errs))
	for _, err := range errs {
		lines = append(lines, truncateRunes(err, wikiCompactErrorRunes))
	}
	return wikiTrailerSlugBlock(lines, maxLines)
}

// wikiReadPageCompactTrailers renders the same three trailers with bounded
// lists: each of <truncated_pages> and <omitted_pages> names up to its share of
// maxLines slugs and counts the rest.
func wikiReadPageCompactTrailers(errs, truncatedSlugs, omittedSlugs []string, maxLines int) string {
	truncatedLines, omittedLines := wikiCompactAllowance(maxLines)
	var trailers strings.Builder
	if len(truncatedSlugs) > 0 {
		fmt.Fprintf(&trailers, wikiTruncatedTrailerCompact, wikiTrailerSlugBlock(truncatedSlugs, truncatedLines))
	}
	if len(omittedSlugs) > 0 {
		fmt.Fprintf(&trailers, wikiOmittedTrailerCompact, wikiTrailerSlugBlock(omittedSlugs, omittedLines))
	}
	if len(errs) > 0 {
		fmt.Fprintf(&trailers, wikiErrorsTrailer, wikiCompactErrorsBlock(errs, maxLines))
	}
	return trailers.String()
}

// wikiCompactTrailerBound returns the rune size of the largest trailer the
// compact form can produce for this batch, so the page budget can be charged
// for it before rendering. The split between cut and dropped pages is only
// known after rendering, so both lists are charged their full allowance and
// both summary lines, even though only one list may end up needing them.
func wikiCompactTrailerBound(pages []pendingWikiPage, errs []string, maxLines int) int {
	bound := utf8.RuneCountInString(fmt.Sprintf(wikiTruncatedTrailerCompact, "")) +
		utf8.RuneCountInString(fmt.Sprintf(wikiOmittedTrailerCompact, ""))
	if len(errs) > 0 {
		// The errors are known before the pages are rendered, so their block is
		// charged exactly rather than bounded.
		bound += utf8.RuneCountInString(fmt.Sprintf(wikiErrorsTrailer, wikiCompactErrorsBlock(errs, maxLines)))
	}
	longest := 0
	for _, p := range pages {
		if n := utf8.RuneCountInString(p.page.Slug); n > longest {
			longest = n
		}
	}
	truncatedLines, omittedLines := wikiCompactAllowance(maxLines)
	bound += truncatedLines*(longest+1) + omittedLines*(longest+1)
	more := utf8.RuneCountInString(fmt.Sprintf(wikiTrailerMoreFormat, len(pages))) + 1
	if truncatedLines < len(pages) {
		bound += more
	}
	if omittedLines < len(pages) {
		bound += more
	}
	return bound
}

// wikiReadPageRender is one candidate rendering of a batch: the joined output,
// the slugs it cut and dropped, and whether it stayed within the ceiling. Every
// candidate renders a different amount of trailer text, so each one leaves the
// page section a different amount of room; renderWikiReadPageOutput measures
// them and keeps the one that shows the model the most pages.
type wikiReadPageRender struct {
	output    string
	truncated []string
	omitted   []string
	refs      []map[string]interface{}
	ok        bool
}

// betterThan reports whether r shows the model strictly more pages than other,
// or other did not fit the ceiling at all. Ties are not better: the caller
// keeps the candidate whose trailers say more.
func (r wikiReadPageRender) betterThan(other wikiReadPageRender) bool {
	if !r.ok {
		return false
	}
	if !other.ok {
		return true
	}
	return len(r.omitted) < len(other.omitted)
}

// wikiReadPageFullRender renders the pages and their complete trailers, charging
// reserve to the trailers.
func wikiReadPageFullRender(pages []pendingWikiPage, errs []string, budget, reserve int) wikiReadPageRender {
	output, truncatedSlugs, omittedSlugs, refs := renderWikiPagesWithinBudget(pages, budget, reserve)
	trailers := wikiReadPageTrailers(errs, truncatedSlugs, omittedSlugs)
	return wikiReadPageRender{
		output:    output + trailers,
		truncated: truncatedSlugs,
		omitted:   omittedSlugs,
		refs:      refs,
		ok:        utf8.RuneCountInString(output)+utf8.RuneCountInString(trailers) <= budget,
	}
}

// wikiCompactLines returns the largest slug-line allowance whose trailer bound
// still fits room, or 0 when not even one line does.
func wikiCompactLines(pages []pendingWikiPage, errs []string, room int) int {
	for lines := wikiCompactTrailerMaxLines; lines > 0; lines-- {
		if wikiCompactTrailerBound(pages, errs, lines) <= room {
			return lines
		}
	}
	return 0
}

// renderWikiPagesCompact renders a batch against a ceiling too small to hold
// the pages plus the full trailers. The largest compact trailer that still
// leaves the first page its stub body is charged up front, so pages plus
// trailers are within budget by construction. When even the compact trailers do
// not fit, a plain sentence stands in for the whole result: it carries no paired
// markup, so nothing can be left unbalanced.
func renderWikiPagesCompact(pages []pendingWikiPage, errs []string, budget int) wikiReadPageRender {
	pageFloor := utf8.RuneCountInString(pages[0].render(wikiOmittedBodyMarker))
	maxLines := wikiCompactLines(pages, errs, budget-pageFloor)
	if maxLines == 0 {
		// No line fits beside the page floor, so the page is out of reach
		// either way; spend the ceiling on naming as many dropped pages as the
		// summaries allow.
		maxLines = wikiCompactLines(pages, errs, budget)
	}
	reserve := wikiCompactTrailerBound(pages, errs, maxLines)
	output, truncatedSlugs, omittedSlugs, refs := renderWikiPagesWithinBudget(pages, budget, reserve)
	trailers := wikiReadPageCompactTrailers(errs, truncatedSlugs, omittedSlugs, maxLines)
	if utf8.RuneCountInString(output)+utf8.RuneCountInString(trailers) <= budget {
		return wikiReadPageRender{
			output:    output + trailers,
			truncated: truncatedSlugs,
			omitted:   omittedSlugs,
			refs:      refs,
			ok:        true,
		}
	}
	return wikiReadPageRender{
		output:    wikiReadPageTinyBudgetNote(len(pages), budget),
		truncated: truncatedSlugs,
		omitted:   omittedSlugs,
		ok:        true,
	}
}

// renderWikiReadPageOutput renders the resolved pages and their trailers into
// one result of at most budget runes, with every <wiki_page> still paired.
//
// wikiBudgetReserve is only a floor: <truncated_pages> and <omitted_pages> name
// one slug per line, so a wide batch outgrows it. The render is therefore also
// charged the batch-wide trailer bound. When even that leaves room for no page
// at all, a compact trailer form — capped lists with "... and N more" — is
// measured too, because a ceiling too small for the full trailers may still
// hold a page plus the compact ones. Whichever candidate survives shows the
// model the most pages; the registry's head/tail fallback, which cuts through
// the page pairs, is never reached.
func renderWikiReadPageOutput(
	ctx context.Context,
	pages []pendingWikiPage,
	errs []string,
	budget int,
) (string, []string, []string, []map[string]interface{}) {
	first := wikiReadPageFullRender(pages, errs, budget, wikiBudgetReserve)
	if first.ok && len(first.omitted) == 0 {
		return first.output, first.truncated, first.omitted, first.refs
	}

	best := first
	if reserve := wikiReadPageTrailerBound(pages, errs); reserve < budget {
		if full := wikiReadPageFullRender(pages, errs, budget, reserve); full.betterThan(best) {
			best = full
		}
	}
	compacted := false
	if !best.ok || len(best.omitted) == len(pages) {
		// The full trailers showed no page at all. The compact ones cost less,
		// so they may still fit one; when they do not either, the full result
		// stands because it names every slug in full.
		if compact := renderWikiPagesCompact(pages, errs, budget); !best.ok || len(compact.omitted) < len(pages) {
			best, compacted = compact, true
		}
	}
	if compacted {
		logger.Warnf(ctx, "[Tool][WikiReadPage] output ceiling %d is too small for the full trailers; "+
			"compacted them over %d resolved page(s), %d rendered",
			budget, len(pages), len(pages)-len(best.omitted))
	}
	return best.output, best.truncated, best.omitted, best.refs
}

// wikiReadPageTinyBudgetNote is the last resort for a ceiling smaller than the
// compact trailers themselves. It deliberately uses no tags: a paired tag would
// have to be cut somewhere, and a half tag is worse than a clipped sentence.
func wikiReadPageTinyBudgetNote(pages, budget int) string {
	note := fmt.Sprintf(
		"wiki_read_page: %d resolved page(s) not shown; the %d rune output budget is too small.",
		pages, budget,
	)
	runes := []rune(note)
	if budget < len(runes) {
		runes = runes[:max(budget, 0)]
	}
	return string(runes)
}

type wikiReadPageTool struct {
	BaseTool
	wikiService      interfaces.WikiPageService
	knowledgeService interfaces.KnowledgeService
	scopes           []WikiScope
	routes           *WikiRouteResolver
	seenLinks        map[string]bool
	mu               sync.Mutex
}

func NewWikiReadPageTool(
	wikiService interfaces.WikiPageService,
	knowledgeService interfaces.KnowledgeService,
	scopes []WikiScope,
	routes *WikiRouteResolver,
) types.Tool {
	if routes == nil {
		routes = NewWikiRouteResolver()
	}
	return &wikiReadPageTool{
		BaseTool: NewBaseTool(
			ToolWikiReadPage,
			`Read one or more wiki pages by their slugs. Returns the full markdown content, metadata, and links.
Use this to read specific wiki pages when you know their slug (e.g. "entity/acme-corp", "concept/rag").
Knowledge-base routing is automatic. Known link/search provenance is preferred; otherwise every wiki knowledge base in scope is checked and ambiguous matches are returned.`,
			json.RawMessage(`{
  "type": "object",
  "properties": {
    "slugs": {
      "type": "array",
      "items": { "type": "string" },
      "description": "List of wiki page slugs to read (e.g. ['entity/acme-corp', 'index'])"
    }
  },
  "required": ["slugs"]
}`),
		),
		wikiService:      wikiService,
		knowledgeService: knowledgeService,
		scopes:           scopes,
		routes:           routes,
		seenLinks:        make(map[string]bool),
	}
}

// seenLinkKey builds a dedupe key scoped to a knowledge base so that identical
// slugs from different KBs are not collapsed into a single "already seen" entry.
func seenLinkKey(kbID, slug string) string {
	return kbID + "\x00" + slug
}

func (t *wikiReadPageTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var params struct {
		Slug  any `json:"slug"`
		Slugs any `json:"slugs"`
	}
	if err := json.Unmarshal(args, &params); err != nil {
		return &types.ToolResult{Success: false, Error: "Invalid parameters: " + err.Error()}, nil
	}

	var slugsToFetch []string
	slugsToFetch = append(slugsToFetch, parseStringOrArray(params.Slugs)...)
	slugsToFetch = append(slugsToFetch, parseStringOrArray(params.Slug)...)
	// A slug repeated inside `slugs`, or echoed in both `slug` and `slugs`,
	// would otherwise be rendered twice and spend budget a distinct page needs.
	slugsToFetch = dedupNonEmptyStrings(slugsToFetch)

	if len(slugsToFetch) == 0 {
		return &types.ToolResult{Success: false, Error: "Missing 'slugs' parameter"}, nil
	}

	var pending []pendingWikiPage
	var errs []string
	// Per-slug list of KB IDs where the slug was found. A slug may exist in
	// multiple KBs when the agent has several wiki KBs in scope.
	foundKBs := make(map[string][]string)

	formatLinks := func(slugs []string, kbID string) []string {
		var descs []string
		inlined := 0
		for _, s := range slugs {
			if s == "" {
				continue
			}
			// Past the cap the slug alone is enough: the model can always read
			// a neighbour explicitly, whereas an unbounded link section costs
			// one query per entry and crowds out the bodies actually requested.
			if inlined >= wikiMaxLinkSummaries {
				descs = append(descs, fmt.Sprintf("[[%s]]", s))
				continue
			}

			key := seenLinkKey(kbID, s)
			t.mu.Lock()
			seen := t.seenLinks[key]
			t.mu.Unlock()
			if seen {
				// We already injected the summary for this link in this session (within the same KB)
				descs = append(descs, fmt.Sprintf("[[%s]] (summary omitted, already seen)", s))
				continue
			}

			linkPage, err := t.wikiService.GetPageBySlug(ctx, kbID, s)
			if err != nil || linkPage == nil || linkPage.Summary == "" {
				descs = append(descs, fmt.Sprintf("[[%s]]", s))
				continue
			}
			descs = append(descs, fmt.Sprintf("[[%s]] (%s)", s, truncateRunes(linkPage.Summary, wikiLinkSummaryMaxRunes)))
			inlined++
			t.mu.Lock()
			t.seenLinks[key] = true
			t.mu.Unlock()
		}
		if len(descs) == 0 {
			return []string{"(none)"}
		}
		return descs
	}

	// resolvePage gathers everything needed to render a page except its final
	// size. Rendering is deferred until every requested slug has been resolved
	// so the output budget can be shared across the whole batch.
	resolvePage := func(page *types.WikiPage, kbID string) pendingWikiPage {
		resolved := pendingWikiPage{
			page:     page,
			kbID:     kbID,
			outLinks: formatLinks(page.OutLinks, kbID),
			inLinks:  formatLinks(page.InLinks, kbID),
			body:     page.Content,
		}

		// Source sections count against the existing page body budget.
		// They are read-only and must never be sent back as part of a root edit.
		if len(page.Contributions) > 0 {
			var body strings.Builder
			body.WriteString(page.Content)
			body.WriteString("\n\nRead-only source notes (exclude from page edits):")
			for _, c := range page.Contributions {
				fmt.Fprintf(&body, "\n\n[%s] %s", c.KnowledgeID, c.Content)
			}
			resolved.body = body.String()
		}
		for _, ref := range page.SourceRefs {
			kid, title := types.ParseWikiSourceRef(ref)
			if kid == "" {
				continue
			}
			if title != "" {
				resolved.sources = append(resolved.sources, fmt.Sprintf(`<source knowledge_id="%s">%s</source>`, kid, title))
			} else {
				resolved.sources = append(resolved.sources, fmt.Sprintf(`<source knowledge_id="%s"/>`, kid))
			}
		}

		// Index page special-case. wiki_pages.content used to hold
		// "intro + full directory" markdown; on big KBs that was a
		// multi-MB blob the LLM had no hope of reading end-to-end.
		// After the index refactor, content holds only the intro, and
		// the directory is assembled on demand. Surface a bounded
		// top-K overview so the agent still sees the wiki's shape
		// without overflowing its context window — the explicit hint
		// steers the model to wiki_search for deeper exploration.
		if page.PageType == types.WikiPageTypeIndex {
			if overview, err := t.wikiService.GetIndexView(ctx, kbID, nil, wikiIndexAgentTopK, ""); err == nil && overview != nil {
				resolved.body = renderIndexOverviewForAgent(overview)
				for _, group := range overview.Groups {
					for _, item := range group.Items {
						t.routes.remember(item.Slug, kbID)
					}
				}
			}
		}

		return resolved
	}

	// Track slugs that were found in the raw lookup but filtered out by a
	// knowledge_ids whitelist, so we can surface a clearer error.
	filteredOut := make(map[string][]string) // slug -> list of KB IDs where filtered
	lookupFailed := make(map[string]bool)
	var fetchTags knowledgeTagsFetcher
	if t.knowledgeService != nil {
		fetchTags = t.knowledgeService.GetKnowledgeTags
	}
	for _, slug := range slugsToFetch {
		var hits []struct {
			page *types.WikiPage
			kbID string
		}
		cachedScopes := t.routes.scopesForSlug(slug, t.scopes)
		// Provenance is an ordering hint, never an authority boundary. Always
		// inspect every legal scope so a cached hit cannot hide a duplicate slug
		// in another Wiki KB and make the model act on an apparently unique page.
		effectiveScopes := append(
			append([]WikiScope(nil), cachedScopes...),
			scopesOutsideKBs(t.scopes, cachedScopes)...,
		)

		lookupScopes := func(scopes []WikiScope) {
			for _, sc := range scopes {
				kbID := sc.KnowledgeBaseID
				if kbID == "" {
					continue
				}
				page, err := t.wikiService.GetPageBySlug(ctx, kbID, slug)
				if err != nil {
					if !errors.Is(err, repository.ErrWikiPageNotFound) {
						lookupFailed[slug] = true
						errs = append(errs, fmt.Sprintf("Failed to read Wiki page '%s' in KB %s: %v", slug, kbID, err))
					}
					continue
				}
				if page == nil {
					continue
				}
				if page.KnowledgeBaseID != "" && page.KnowledgeBaseID != kbID {
					lookupFailed[slug] = true
					errs = append(errs, fmt.Sprintf(
						"Wiki page '%s' returned KB %s while resolving allowed KB %s",
						slug, page.KnowledgeBaseID, kbID,
					))
					continue
				}
				actualKBID := kbID

				// Apply server-enforced source-document / tag scope (silent; never
				// exposed to the model as a tool argument).
				passesScope, scopeErr := pagePassesWikiScope(ctx, page, sc, fetchTags)
				if scopeErr != nil {
					errs = append(errs, fmt.Sprintf("Failed to validate wiki scope for '%s' in KB %s: %v", slug, actualKBID, scopeErr))
					continue
				}
				if !passesScope {
					filteredOut[slug] = append(filteredOut[slug], actualKBID)
					continue
				}

				page, scopeErr = scopedWikiSections(ctx, page, sc, fetchTags)
				if scopeErr != nil {
					errs = append(errs, fmt.Sprintf(
						"Failed to validate Wiki source notes in KB %s: %v", kbID, scopeErr))
					continue
				}
				hits = append(hits, struct {
					page *types.WikiPage
					kbID string
				}{page, actualKBID})
				t.routes.rememberPage(page, actualKBID)
				foundKBs[slug] = append(foundKBs[slug], actualKBID)
				// Also register the page's neighbours so that when the model
				// echoes a link like `[[summary/xyz]]` from this page's body,
				// the frontend can resolve it to the same KB without guessing.
				registerLinkedSlugs(foundKBs, page, actualKBID)
				t.mu.Lock()
				t.seenLinks[seenLinkKey(actualKBID, slug)] = true
				t.mu.Unlock()
			}
		}

		lookupScopes(effectiveScopes)

		if len(hits) == 0 {
			if kbs := filteredOut[slug]; len(kbs) > 0 {
				errs = append(errs, fmt.Sprintf(
					"Wiki page '%s' exists in %v but none of its source documents are within the scope pinned by the user",
					slug, kbs,
				))
			} else if !lookupFailed[slug] {
				errs = append(errs, fmt.Sprintf("Wiki page '%s' not found", slug))
			}
			continue
		}

		// When routing remains ambiguous, emit every matched page so the model
		// can use or compare them explicitly.
		for _, h := range hits {
			pending = append(pending, resolvePage(h.page, h.kbID))
		}
	}

	if len(pending) == 0 {
		return &types.ToolResult{Success: false, Error: strings.Join(errs, "; ")}, nil
	}

	budget := OutputBudget(ctx)
	finalOutput, truncatedSlugs, omittedSlugs, resourceRefs := renderWikiReadPageOutput(ctx, pending, errs, budget)

	// Surface ambiguous slugs so the caller (and logs) can see when a slug
	// resolved to more than one KB.
	ambiguous := make(map[string][]string)
	for slug, kbs := range foundKBs {
		if len(kbs) > 1 {
			ambiguous[slug] = kbs
		}
	}

	data := map[string]interface{}{
		"found_kbs":       foundKBs,
		"ambiguous_slugs": ambiguous,
		"truncated_slugs": truncatedSlugs,
		"omitted_slugs":   omittedSlugs,
	}
	if len(resourceRefs) > 0 {
		data["resource_references"] = resourceRefs
	}
	return &types.ToolResult{
		Success: true,
		Output:  finalOutput,
		Data:    data,
	}, nil
}

// ---- wiki_search ----

type wikiSearchTool struct {
	BaseTool
	wikiService      interfaces.WikiPageService
	knowledgeService interfaces.KnowledgeService
	scopes           []WikiScope
	routes           *WikiRouteResolver
	seenSlugs        map[string]bool
	mu               sync.Mutex
}

func NewWikiSearchTool(
	wikiService interfaces.WikiPageService,
	knowledgeService interfaces.KnowledgeService,
	scopes []WikiScope,
	routes *WikiRouteResolver,
) types.Tool {
	if routes == nil {
		routes = NewWikiRouteResolver()
	}
	return &wikiSearchTool{
		BaseTool: NewBaseTool(
			ToolWikiSearch,
			"Search the wiki pages of the knowledge bases in scope by title, slug, alias, summary and content. "+
				"Returns page slugs with summaries; read a page with wiki_read_page.\n"+
				"query is a case-insensitive POSIX regular expression (for example \"stardust|skyvault\" matches "+
				"either term); text that is not a valid regular expression, such as \"C++\", is matched literally. "+
				"Set regex=false to force a literal match. Plain queries can also recall related pages "+
				"in opted-in KBs. "+
				"Pass knowledge_base_ids to restrict the search.",
			json.RawMessage(`{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "Case-insensitive POSIX regular expression; invalid patterns are matched literally",
      "minLength": 1
    },
    "regex": {
      "type": "boolean",
      "description": "false forces a literal match; true requires a valid regular expression (default: auto)"
    },
    "knowledge_base_ids": {
      "type": "array",
      "items": { "type": "string" },
      "description": "Optional kb://N knowledge-base handles to restrict the search"
    },
    "limit": {
      "type": "integer",
      "description": "Maximum pages to return per knowledge base (default 10, max 50)",
      "minimum": 1,
      "maximum": 50
    }
  },
  "required": ["query"]
}`),
		),
		wikiService:      wikiService,
		knowledgeService: knowledgeService,
		scopes:           scopes,
		routes:           routes,
		seenSlugs:        make(map[string]bool),
	}
}

func (t *wikiSearchTool) Execute(ctx context.Context, args json.RawMessage) (result *types.ToolResult, err error) {
	var params struct {
		Query            any      `json:"query"`
		Queries          any      `json:"queries"` // legacy alias
		Regex            *bool    `json:"regex"`
		Limit            int      `json:"limit"`
		KnowledgeBaseIDs []string `json:"knowledge_base_ids"`
		KnowledgeBaseID  string   `json:"knowledge_base_id"` // legacy alias
	}
	if err := json.Unmarshal(args, &params); err != nil {
		return &types.ToolResult{Success: false, Error: "Invalid parameters: " + err.Error()}, nil
	}

	var queriesToRun []string
	queriesToRun = append(queriesToRun, parseStringOrArray(params.Query)...)
	queriesToRun = append(queriesToRun, parseStringOrArray(params.Queries)...)
	queriesToRun = dedupNonEmptyStrings(queriesToRun)

	if len(queriesToRun) == 0 {
		return &types.ToolResult{Success: false, Error: "Missing 'query' parameter"}, nil
	}

	if params.Limit <= 0 {
		params.Limit = 10
	}
	if params.Limit > 50 {
		params.Limit = 50
	}

	// Restrict scopes by knowledge_base_ids if provided.
	requestedKBs := dedupNonEmptyStrings(append(append([]string{}, params.KnowledgeBaseIDs...), params.KnowledgeBaseID))
	effectiveScopes := t.scopes
	if len(requestedKBs) > 0 {
		wanted := make(map[string]bool, len(requestedKBs))
		for _, kbID := range requestedKBs {
			wanted[kbID] = true
		}
		filtered := make([]WikiScope, 0, len(requestedKBs))
		for _, sc := range t.scopes {
			if wanted[sc.KnowledgeBaseID] {
				filtered = append(filtered, sc)
				delete(wanted, sc.KnowledgeBaseID)
			}
		}
		if len(wanted) > 0 || len(filtered) == 0 {
			missing := make([]string, 0, len(wanted))
			for kbID := range wanted {
				missing = append(missing, kbID)
			}
			sort.Strings(missing)
			return &types.ToolResult{
				Success: false,
				Error: fmt.Sprintf(
					"knowledge base %s is not within the current wiki scope", strings.Join(missing, ", "),
				),
			}, nil
		}
		effectiveScopes = filtered
	}

	var outputBuilder strings.Builder
	outputRunes := 0
	appendOutput := func(s string) {
		outputBuilder.WriteString(s)
		outputRunes += utf8.RuneCountInString(s)
	}
	type wikiSearchHitSpan struct {
		kbID      string
		text      string
		startRune int
		endRune   int
	}
	var hitSpans []wikiSearchHitSpan
	var searchErrors []string
	var semanticFallbackKBs, semanticEmptyKBs []string
	defer func() {
		if result == nil || !result.Success {
			return
		}
		if len(semanticEmptyKBs) > 0 {
			result.Data["semantic_empty_kbs"] = dedupNonEmptyStrings(semanticEmptyKBs)
		}
		if len(semanticFallbackKBs) > 0 {
			result.Data["semantic_fallback_kbs"] = dedupNonEmptyStrings(semanticFallbackKBs)
		}
	}()
	// Bound the optional work across the whole batch, including multiple queries and knowledge bases.
	semanticCtx, stopSemantic := context.WithTimeout(ctx, 5*time.Second)
	defer stopSemantic()
	successfulSearchCalls := 0
	// Per-slug list of KB IDs that produced a match. Multiple KBs may share a
	// slug when the agent has several wiki KBs in scope, so we keep the full list.
	foundKBs := make(map[string][]string)

	type searchHit struct {
		page *types.WikiPage
		kbID string
	}
	var fetchTags knowledgeTagsFetcher
	if t.knowledgeService != nil {
		fetchTags = t.knowledgeService.GetKnowledgeTags
	}

	for _, query := range queriesToRun {
		var allHits []searchHit
		filteredCount := 0
		pattern, literal, perr := wikiSearchPattern(query, params.Regex)
		if perr != nil {
			return &types.ToolResult{Success: false, Error: perr.Error()}, nil
		}
		for _, sc := range effectiveScopes {
			kbID := sc.KnowledgeBaseID
			if kbID == "" {
				continue
			}
			hybrid := sc.SemanticSearch && params.Regex == nil && regexp.QuoteMeta(query) == query
			// Leave room for the two page rankings to overlap below the requested output cutoff.
			fetchLimit := params.Limit
			if hybrid {
				fetchLimit = min(max(3*params.Limit, 10), wikiScopedSearchMaxFetch)
			}
			if _, pinned := scopeKnowledgeFilter(sc); pinned || len(sc.TagIDs) > 0 {
				fetchLimit = max(fetchLimit, min(params.Limit*wikiScopedSearchOverfetch, wikiScopedSearchMaxFetch))
			}
			var pages, semantic []*types.WikiPage
			var err error
			if literal {
				pages, err = t.wikiService.SearchPagesLiteral(ctx, kbID, query, fetchLimit)
			} else {
				pages, err = t.wikiService.SearchPages(ctx, kbID, pattern, fetchLimit)
			}
			if err != nil {
				searchErrors = append(searchErrors, fmt.Sprintf("Wiki search %q failed in KB %s: %v", query, kbID, err))
				continue
			}
			if hybrid {
				semantic, err = t.wikiService.SearchSemanticPages(semanticCtx, kbID, query, fetchLimit)
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if err != nil {
					logger.Warnf(ctx, "Wiki semantic search unavailable for KB %s: %v", kbID, err)
					semanticFallbackKBs = append(semanticFallbackKBs, kbID)
					semantic = nil
				} else if len(semantic) == 0 {
					semanticEmptyKBs = append(semanticEmptyKBs, kbID)
				}
			}
			successfulSearchCalls++
			// Apply the same provenance rules before assigning ranks to either channel.
			// Reuse the decision when both channels return the same page.
			checked := make(map[string]bool)
			eligible := func(p *types.WikiPage) bool {
				if p == nil {
					return false
				}
				if p.KnowledgeBaseID != "" && p.KnowledgeBaseID != kbID {
					searchErrors = append(searchErrors, fmt.Sprintf(
						"Wiki search result %q returned KB %s while resolving allowed KB %s",
						p.Slug, p.KnowledgeBaseID, kbID))
					return false
				}
				if allowed, ok := checked[p.ID]; ok && p.ID != "" {
					return allowed
				}
				allowed, scopeErr := pagePassesWikiScope(ctx, p, sc, fetchTags)
				if scopeErr != nil {
					searchErrors = append(searchErrors, fmt.Sprintf(
						"Failed to validate Wiki search result %q in KB %s: %v", p.Slug, kbID, scopeErr))
					allowed = false
				} else if !allowed {
					filteredCount++
				}
				if p.ID != "" {
					checked[p.ID] = allowed
				}
				return allowed
			}
			if len(semantic) > 0 {
				pages = fuseWikiPages(query, visibleWikiPages(pages, fetchLimit, eligible),
					visibleWikiPages(semantic, fetchLimit, eligible))
			} else {
				pages = visibleWikiPages(pages, params.Limit, eligible)
			}
			for _, p := range pages[:min(params.Limit, len(pages))] {
				actualKBID := kbID
				allHits = append(allHits, searchHit{page: p, kbID: actualKBID})
				t.routes.rememberPage(p, actualKBID)
				foundKBs[p.Slug] = append(foundKBs[p.Slug], actualKBID)
				// Register neighbour slugs so links surfaced from this
				// page's body can be routed to the same KB by the frontend.
				registerLinkedSlugs(foundKBs, p, actualKBID)
			}
		}
		if outputBuilder.Len() > 0 {
			appendOutput("\n\n")
		}
		if len(allHits) == 0 {
			if filteredCount > 0 {
				// Say why the result is empty: pages matched, but none cites
				// the selected documents or tags.
				appendOutput(fmt.Sprintf(
					"<search_results count=\"0\" query=\"%s\" filtered_out_of_scope=\"%d\" />",
					query, filteredCount))
				continue
			}
			appendOutput(fmt.Sprintf("<search_results count=\"0\" query=\"%s\" />", query))
			continue
		}

		appendOutput(fmt.Sprintf("<search_results count=\"%d\" query=\"%s\">\n", len(allHits), query))
		for _, h := range allHits {
			p := h.page
			key := seenLinkKey(h.kbID, p.Slug)
			t.mu.Lock()
			seen := t.seenSlugs[key]
			t.seenSlugs[key] = true
			t.mu.Unlock()

			snippet := searchutil.ExtractSnippet(p.Content, pattern)
			snippetTag := ""
			if snippet != "" {
				snippetTag = fmt.Sprintf("\n<match_snippet>%s</match_snippet>", snippet)
			}

			aliasesTag := ""
			if len(p.Aliases) > 0 {
				aliasesTag = fmt.Sprintf("\n<aliases>%s</aliases>", strings.Join(p.Aliases, ", "))
			}

			summary := p.Summary
			if seen {
				summary = "(summary omitted, already seen in previous search)"
			}
			entry := fmt.Sprintf(
				"<page>\n<knowledge_base_id>%s</knowledge_base_id>\n<link>[[%s|%s]]</link>\n<type>%s</type>%s\n<summary>%s</summary>%s\n</page>\n",
				h.kbID, p.Slug, p.Title, p.PageType, aliasesTag, summary, snippetTag,
			)
			startRune := outputRunes
			appendOutput(entry)
			hitSpans = append(hitSpans, wikiSearchHitSpan{
				kbID:      h.kbID,
				text:      entry,
				startRune: startRune,
				endRune:   outputRunes,
			})
		}
		appendOutput("</search_results>")
	}

	if successfulSearchCalls == 0 && len(searchErrors) > 0 {
		return &types.ToolResult{Success: false, Error: strings.Join(searchErrors, "; ")}, nil
	}
	if len(searchErrors) > 0 {
		appendOutput("\n\n<errors>\n" + strings.Join(searchErrors, "\n") + "\n</errors>")
	}
	output := outputBuilder.String()
	budget := OutputBudget(ctx)
	keptRanges := truncatedOutputKeptRanges(outputRunes, budget)
	if budget > 0 && outputRunes > budget {
		output = TruncateToolOutput(output, budget)
	}
	var resourceRefs wikiResourceRefCollector
	for _, span := range hitSpans {
		var spanRunes []rune
		for _, kept := range keptRanges {
			lo := max(span.startRune, kept[0])
			hi := min(span.endRune, kept[1])
			if lo >= hi {
				continue
			}
			if lo == span.startRune && hi == span.endRune {
				resourceRefs.addFromText(span.kbID, span.text)
				continue
			}
			if spanRunes == nil {
				spanRunes = []rune(span.text)
			}
			resourceRefs.addFromText(span.kbID, string(spanRunes[lo-span.startRune:hi-span.startRune]))
		}
	}
	data := map[string]interface{}{
		"found_kbs": foundKBs,
	}
	if len(resourceRefs.refs) > 0 {
		data["resource_references"] = resourceRefs.refs
	}
	return &types.ToolResult{
		Success: true,
		Output:  output,
		Data:    data,
	}, nil
}

// wikiSearchPattern turns the query into the POSIX pattern the repository
// runs with ~*. Without an explicit regex flag the query keeps its historical
// meaning as a regular expression, and only text that does not compile (for
// example "C++") is escaped and matched literally, so every query that worked
// before still behaves the same. regex=false always escapes; regex=true
// rejects an invalid pattern instead of silently changing its meaning.
func wikiSearchPattern(query string, regex *bool) (string, bool, error) {
	if regex != nil && !*regex {
		return regexp.QuoteMeta(query), true, nil
	}
	if _, err := regexp.Compile("(?i)" + query); err != nil {
		if regex != nil && *regex {
			return "", false, fmt.Errorf("invalid regular expression %q: %v", query, err)
		}
		return regexp.QuoteMeta(query), true, nil
	}
	return query, false, nil
}

// --- Helper ---

func truncateForSummary(content string, maxLen int) string {
	// Take first paragraph or first maxLen chars
	lines := strings.SplitN(content, "\n\n", 2)
	summary := strings.TrimSpace(lines[0])
	summary = strings.TrimPrefix(summary, "# ")
	summary = strings.TrimPrefix(summary, "## ")
	runes := []rune(summary)
	if len(runes) > maxLen {
		return string(runes[:maxLen]) + "..."
	}
	return summary
}

func parseStringOrArray(val any) []string {
	if val == nil {
		return nil
	}
	switch v := val.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []interface{}:
		var res []string
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				res = append(res, s)
			}
		}
		return res
	}
	return nil
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}
