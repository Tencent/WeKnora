package service

import (
	"context"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"golang.org/x/sync/errgroup"
)

type PersonalWikiReader interface {
	VerifiedPages(context.Context, uint64, string, []string) ([]*types.WikiPage, bool, error)
	RevalidatePages(context.Context, uint64, string, []string, []*types.WikiPage) error
}

const portalWikiCandidateConcurrency = 2

type portalWikiCandidate struct {
	pages   []*types.WikiPage
	partial bool
	err     error
	window  *repository.WikiCursorWindow
}

func (s *PortalMCPKnowledge) wikiCandidatePages(
	ctx context.Context, target *access.PortalKBTarget, operation, query, slug string, limit, offset int,
) ([]*types.WikiPage, bool, error) {
	var err error
	ctx, err = access.PortalWikiContext(ctx, target)
	if err != nil {
		return nil, false, err
	}
	d := target.Descriptor()
	if search, ok := s.Wiki.(interface {
		VerifiedSearchPages(context.Context, uint64, string, []string, string) ([]*types.WikiPage, bool, error)
	}); ok && operation == "wiki_search" {
		return search.VerifiedSearchPages(ctx, d.TenantID, d.ID, target.DocumentIDs(), query)
	}
	if bounded, ok := s.Wiki.(interface {
		VerifiedPagesWindow(context.Context, uint64, string, []string, string, int) ([]*types.WikiPage, bool, error)
	}); ok && operation != "wiki_search" {
		take, exactSlug := min(200, offset+limit+1), ""
		if operation == "wiki_read_page" {
			exactSlug, take = slug, 1
		}
		return bounded.VerifiedPagesWindow(ctx, d.TenantID, d.ID, target.DocumentIDs(), exactSlug, take)
	}
	return s.Wiki.VerifiedPages(ctx, d.TenantID, d.ID, target.DocumentIDs())
}

type PortalWikiPage struct {
	TenantID   uint64                 `json:"tenant_id"`
	KBID       string                 `json:"knowledge_base_id"`
	Slug       string                 `json:"slug"`
	Title      string                 `json:"title"`
	Content    string                 `json:"content,omitempty"`
	Truncated  bool                   `json:"truncated,omitempty"`
	Provenance *types.WikiPageLineage `json:"provenance,omitempty"`
}
type PortalWikiResult struct {
	Pages            []PortalWikiPage `json:"pages"`
	Status           string           `json:"status"`
	Warning          string           `json:"warning,omitempty"`
	Truncated        bool             `json:"truncated"`
	NextOffset       int              `json:"next_offset,omitempty"`
	PartialReasons   []string         `json:"partial_reasons,omitempty"`
	NextCursor       string           `json:"next_cursor,omitempty"`
	CoverageSnapshot string           `json:"coverage_snapshot,omitempty"`
	RestartRequired  bool             `json:"restart_required,omitempty"`
}

var (
	personalWikiLink = regexp.MustCompile(`\[\[[^\]]*\]\]`)
	personalWikiSlug = regexp.MustCompile(`^[\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_.-]+)*$`)
)

// PersonalWiki shares the five-tool resolver and live grants. It never calls
// GetIndex/GetIndexView or any create/update/Agent entry point.
func (s *PortalMCPKnowledge) PersonalWiki(
	ctx context.Context,
	operation, query, kb, slug string,
	limit, offset int,
	requested ...string,
) (*PortalWikiResult, error) {
	return s.personalWiki(ctx, operation, query, kb, slug, limit, offset, nil, requested...)
}

// PersonalWikiCursor performs a bounded read with an optional stable continuation.
func (s *PortalMCPKnowledge) PersonalWikiCursor(ctx context.Context, operation, query, kb, slug string,
	limit, offset int, cursor string, requested ...string,
) (*PortalWikiResult, error) {
	// wiki_search advertises the established knowledge_base_ids selector.
	// One exact scope is sufficient for stable cursor traversal; plural
	// cross-KB search retains the legacy bounded composition.
	if operation == "wiki_search" && kb == "" && len(requested) == 1 {
		kb, requested = requested[0], nil
	}
	if cursor != "" && (offset != 0 || kb == "" || operation == "wiki_read_page") {
		return nil, access.ErrForbidden
	}
	return s.personalWiki(ctx, operation, query, kb, slug, limit, offset, &cursor, requested...)
}

func (s *PortalMCPKnowledge) personalWiki(ctx context.Context, operation, query, kb, slug string,
	limit, offset int, cursor *string, requested ...string,
) (*PortalWikiResult, error) {
	if s == nil || s.Wiki == nil || limit < 1 || limit > 200 || offset < 0 || offset > 1000 || len(query) > 4096 ||
		len(slug) > 255 ||
		len(kb) > 512 {
		return nil, access.ErrForbidden
	}
	if operation != "wiki_search" && operation != "wiki_read_page" && operation != "wiki_index" {
		return nil, access.ErrForbidden
	}
	if operation == "wiki_search" && strings.TrimSpace(query) == "" || operation == "wiki_read_page" && slug == "" ||
		operation == "wiki_index" && kb == "" {
		return nil, access.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ctx = repository.WithWikiReadProofSession(ctx)
	ctx, wikiDiagnostics := repository.WithWikiReadDiagnostics(ctx)
	ctx = access.WithPortalSnapshotReads(access.WithoutPortalSnapshotReads(ctx))
	ctx, diagnostics := access.WithPortalDiagnostics(ctx)
	if len(requested) > 128 || len(requested) > 0 && operation != "wiki_search" ||
		operation == "wiki_search" && limit > 50 {
		return nil, access.ErrForbidden
	}
	// A single selected Wiki must not authorize every unrelated knowledge base
	// before filtering by its name/ID. The resolver still checks live authority.
	if kb != "" && len(requested) == 0 {
		requested = []string{kb}
	}
	targets, e := s.Resolve(ctx, requested)
	if e != nil {
		return nil, e
	}
	// Each target keeps its complete source proof. Bound parallel reads rather
	// than spending the entire unchanged deadline on an early serial prefix.
	candidates := make([]portalWikiCandidate, len(targets))
	group, candidateCtx := errgroup.WithContext(ctx)
	group.SetLimit(portalWikiCandidateConcurrency)
	for i, target := range targets {
		d := target.Descriptor()
		if kb != "" && d.ID != kb && d.Name != kb {
			continue
		}
		group.Go(func() error {
			if err := target.Revalidate(candidateCtx); err != nil {
				return err
			}
			types.ObserveMCPKnowledgeBase(candidateCtx, d.ID)
			out := &candidates[i]
			if reader, ok := s.Wiki.(interface {
				VerifiedPagesCursor(context.Context, uint64, string, []string, string, string, int, string) (
					*repository.WikiCursorWindow, error)
				WikiCursorSupported() bool
			}); ok && cursor != nil && kb == d.ID && len(targets) == 1 && offset == 0 && operation != "wiki_read_page" {
				identity, valid := access.PortalWikiCursorIdentity(candidateCtx, []*access.PortalKBTarget{target})
				if valid && reader.WikiCursorSupported() {
					out.window, out.err = reader.VerifiedPagesCursor(
						candidateCtx,
						d.TenantID,
						d.ID,
						target.DocumentIDs(),
						hex.EncodeToString(identity[:]),
						query,
						limit,
						*cursor,
					)
					if out.err != nil {
						return out.err
					}
					out.pages = out.window.Pages
					out.partial = len(out.window.Reasons) > 0 || out.window.NextCursor != ""
					return nil
				}
			}
			if cursor != nil && *cursor != "" {
				return repository.ErrWikiCursorInvalid
			}
			out.pages, out.partial, out.err = s.wikiCandidatePages(
				candidateCtx, target, operation, query, slug, limit, offset,
			)
			if out.err != nil && !errors.Is(out.err, types.ErrLegacySourceRestricted) &&
				!errors.Is(out.err, repository.ErrWikiMCPUnverified) {
				return out.err
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	result := &PortalWikiResult{Pages: []PortalWikiPage{}, Status: "complete"}
	var used []*access.PortalKBTarget
	type readSet struct {
		target *access.PortalKBTarget
		pages  []*types.WikiPage
	}
	var readSets []readSet
	matchedKB := false
	for i, target := range targets {
		d := target.Descriptor()
		if kb != "" && d.ID != kb && d.Name != kb {
			continue
		}
		matchedKB = true
		if window := candidates[i].window; window != nil {
			result.NextCursor = window.NextCursor
			result.CoverageSnapshot = window.Snapshot
			result.RestartRequired = window.RestartRequired
			for _, reason := range window.Reasons {
				repository.RecordWikiReadReason(ctx, reason)
			}
			if window.NextCursor != "" && len(window.Reasons) == 0 {
				repository.RecordWikiReadReason(ctx, "result_page_limit_reached")
			}
		}
		if len(used) >= 128 {
			return nil, access.ErrForbidden
		}
		pages, partial, err := candidates[i].pages, candidates[i].partial, candidates[i].err
		if err != nil {
			if errors.Is(err, types.ErrLegacySourceRestricted) || errors.Is(err, repository.ErrWikiMCPUnverified) {
				result.Status = "partial"
				continue
			}
			return nil, err
		}
		if partial {
			result.Status = "partial"
			result.Truncated = true
		}
		pageCtx, err := access.PortalWikiContext(ctx, target)
		if err != nil {
			return nil, err
		}
		linksDone := perftrace.Measure(pageCtx, perftrace.WikiLinkedPages)
		visibleLinks, linkedPages, linksPartial, err := s.visibleWikiLinks(
			pageCtx, target, pages, operation == "wiki_read_page",
		)
		linksDone()
		if err != nil {
			return nil, err
		}
		if linksPartial {
			result.Status = "partial"
			result.Truncated = true
			repository.RecordWikiReadReason(ctx, "verification_required")
		}
		if len(linkedPages) > 0 {
			readSets = append(readSets, readSet{target: target, pages: linkedPages})
		}
		for _, page := range pages {
			if !personalWikiSlug.MatchString(page.Slug) || strings.Contains(page.Slug, "..") {
				result.Status = "partial"
				repository.RecordWikiReadReason(ctx, "page_validation_failed")
				continue
			}
			if operation == "wiki_read_page" && page.Slug != slug {
				continue
			}
			if operation == "wiki_search" &&
				!strings.Contains(
					strings.ToLower(page.Title+"\n"+page.Summary+"\n"+page.Content),
					strings.ToLower(query),
				) {
				continue
			}
			title, err := access.SanitizePortalText(renderVisibleWikiLinks(page.Title, visibleLinks))
			if err != nil {
				return nil, err
			}
			row := PortalWikiPage{TenantID: d.TenantID, KBID: d.ID, Slug: page.Slug, Title: title}
			if operation == "wiki_read_page" {
				body, err := access.SanitizePortalText(renderVisibleWikiLinks(page.Content, visibleLinks))
				if err != nil {
					return nil, err
				}
				text := []rune(body)
				if len(text) > 65536 {
					text = text[:65536]
					row.Truncated = true
				}
				row.Content = string(text)
				if reader, ok := s.Wiki.(interface {
					VerifiedPageLineage(context.Context, uint64, string, []string, *types.WikiPage) (
						*types.WikiPageLineage, error,
					)
				}); ok {
					row.Provenance, err = reader.VerifiedPageLineage(pageCtx, d.TenantID, d.ID,
						target.DocumentIDs(), page)
					if err != nil {
						return nil, err
					}
					if row.Provenance == nil {
						return nil, access.ErrForbidden
					}
					for i := range row.Provenance.Sources {
						source := &row.Provenance.Sources[i]
						source.Title, err = access.SanitizePortalText(source.Title)
						if err != nil {
							return nil, err
						}
					}
					if row.Provenance.Status != "complete" {
						result.Status = "partial"
					}
				}
			}
			result.Pages = append(result.Pages, row)
		}
		used = append(used, target)
		// No page body or title was read when verification returned an empty
		// set. Live target/Key checks below remain mandatory for every target.
		if len(pages) > 0 {
			readSets = append(readSets, readSet{target: target, pages: pages})
		}
		if e = target.Revalidate(ctx); e != nil {
			return nil, e
		}
	}
	if kb != "" && !matchedKB {
		return nil, access.ErrForbidden
	}
	if operation == "wiki_read_page" {
		if len(result.Pages) == 0 {
			return nil, access.ErrForbidden
		}
		if len(result.Pages) > 1 {
			result.Status = "ambiguous"
			result.Warning = "Slug exists in multiple authorized knowledge bases; specify knowledge_base_id."
			for i := range result.Pages {
				result.Pages[i].Content = ""
			}
		}
	}
	if kb != "" && operation != "wiki_search" && len(used) > 1 {
		result.Status = "ambiguous"
		result.Warning = "Knowledge base name matches multiple authorized KBs; specify the exact knowledge_base_id."
		for i := range result.Pages {
			result.Pages[i].Content = ""
		}
	}
	if len(result.Pages) > offset+limit {
		result.Truncated = true
		result.NextOffset = offset + limit
	}
	if offset > len(result.Pages) {
		offset = len(result.Pages)
	}
	end := offset + limit
	if end > len(result.Pages) {
		end = len(result.Pages)
	}
	result.Pages = result.Pages[offset:end]
	if diagnostics.Partial() {
		result.Status = "partial"
		repository.RecordWikiReadReason(ctx, "source_verification_required")
	}
	if result.Status == "partial" {
		result.Warning = "Source or page verification is incomplete, or the bounded candidate window was reached; " +
			"this is not the complete knowledge scope. " +
			"Use a narrower search or an exact page read for additional coverage."
	}
	// Output authorization is a fresh phase; candidate snapshots never
	// authorize a returned title or body after a concurrent policy change.
	ctx = access.WithoutPortalSnapshotReads(ctx)
	if e = validatePortalTargets(ctx, used); e != nil {
		return nil, e
	}
	for _, set := range readSets {
		d := set.target.Descriptor()
		pageCtx, err := access.PortalWikiContext(ctx, set.target)
		if err != nil {
			return nil, err
		}
		if e = s.Wiki.RevalidatePages(pageCtx, d.TenantID, d.ID, set.target.DocumentIDs(), set.pages); e != nil {
			// Do not return any assembled title/body after a failed output guard.
			repository.RecordWikiReadReason(ctx, "output_revalidation_failed")
			return nil, e
		}
	}
	if result.Status == "partial" {
		result.PartialReasons = wikiDiagnostics.Reasons()
		if len(result.PartialReasons) == 0 {
			result.PartialReasons = []string{"verification_required"}
		}
		if result.NextCursor != "" {
			result.NextCursor, e = repository.ExtendWikiCursorReasons(result.NextCursor, result.PartialReasons)
			if e != nil {
				return nil, e
			}
		}
	}
	return result, nil
}
