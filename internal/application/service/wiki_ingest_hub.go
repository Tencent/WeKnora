package service

import (
	"context"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent/compaction"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

func wikiPositiveSetting(name string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// Switch before fetching all remaining summaries and assembling the editor
// prompt. The fully rendered budget is checked separately for smaller pages.
func wikiNeedsSourceSections(page *types.WikiPage, additions []SlugUpdate) bool {
	if page.ContributionVersion > 0 {
		return true
	}
	threshold := wikiPositiveSetting("WEKNORA_WIKI_HUB_MAX_BYTES", 64*1024)
	if len(page.Content) >= threshold {
		return true
	}
	ids := make(map[string]struct{}, len(page.SourceRefs))
	for _, ref := range page.SourceRefs {
		ids[types.WikiSourceKnowledgeID(ref)] = struct{}{}
	}
	for _, add := range additions {
		ids[add.KnowledgeID] = struct{}{}
	}
	return len(ids) >= wikiPositiveSetting("WEKNORA_WIKI_HUB_MAX_SOURCES", 32)
}

func wikiRewriteTooLarge(err error) bool {
	return errors.Is(err, errWikiInputLimit) || errors.Is(err, errWikiModelWindow) ||
		(errors.Is(err, errWikiModelStopped) && !errors.Is(err, api.ErrEmptyResponse) &&
			!wikiAuthorizationDenied(err) && !wikiRateLimitError(err) &&
			compaction.IsOverflowError(err))
}

// Map already extracted a source-specific account of this topic. Keep it in
// a separate section, with its full citations, rather than asking the editor
// to reproduce the history of every source. Reparse emits retract + addition
// for the same source. Fold them into one replacement regardless of order.
func wikiSourceChanges(page *types.WikiPage, retracts, additions []SlugUpdate) []types.WikiPageContribution {
	changes := make(map[string]types.WikiPageContribution)
	for _, r := range retracts {
		changes[r.KnowledgeID] = types.WikiPageContribution{KnowledgeID: r.KnowledgeID}
	}
	refs := make(map[string]string)
	for _, a := range additions {
		id := a.KnowledgeID
		refs[id] = types.FormatWikiSourceRef(id, a.DocTitle)
		if types.WikiSourceKnowledgeID(a.SourceRef) == id {
			refs[id] = a.SourceRef
		}
		parts := []string{}
		for _, part := range []string{a.Item.Description, a.Item.Details} {
			if text := strings.TrimSpace(stripWikiInlineChunkCitations(part)); text != "" {
				parts = appendUnique(parts, text)
			}
		}
		if len(parts) == 0 {
			parts = append(parts, strings.TrimSpace(a.DocSummary))
		}
		text := strings.TrimSpace(strings.Join(parts, "\n\n"))
		if text == "" {
			text = a.Item.Name
		}
		if text == "" {
			text = page.Slug
		}
		row := changes[id]
		row.KnowledgeID = id
		if row.Content == "" {
			row.Content = text
		} else if row.Content != text {
			row.Content += "\n\n" + text
		}
		row.ChunkRefs = mergeChunkRefs(row.ChunkRefs, []SlugUpdate{a})
		changes[id] = row
		if page.Title == "" {
			page.Title = a.Item.Name
		}
		if page.PageType == "" {
			page.PageType = a.Type
		}
		for _, alias := range a.Item.Aliases {
			page.Aliases = appendUnique(page.Aliases, alias)
		}
	}
	kept := make(types.StringArray, 0, len(page.SourceRefs)+len(refs))
	for _, ref := range page.SourceRefs {
		if _, replaced := changes[types.WikiSourceKnowledgeID(ref)]; !replaced {
			kept = append(kept, ref)
		}
	}
	ids := make([]string, 0, len(changes))
	for id := range changes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rows := make([]types.WikiPageContribution, 0, len(ids))
	for _, id := range ids {
		if ref, ok := refs[id]; ok {
			kept = append(kept, ref)
		}
		rows = append(rows, changes[id])
	}
	page.SourceRefs = kept
	return rows
}

// Keep the editable root (including un-attributable legacy prose and tables)
// byte-for-byte intact. The same progress transaction commits source changes,
// page metadata and all receipts. There is no second queue or dual write.
func (s *wikiIngestService) writeWikiSourceSections(
	ctx context.Context, page *types.WikiPage, exists bool,
	updates, retracts, additions []SlugUpdate, batch *WikiBatchContext,
) error {
	if err := s.checkWikiPageRetrySources(ctx, page.KnowledgeBaseID, updates); err != nil {
		return err
	}
	commit := *types.WikiPageProgressCommitFromContext(ctx)
	commit.Contributions = wikiSourceChanges(page, retracts, additions)
	ctx = types.WithWikiPageProgressCommit(ctx, &commit)
	if exists {
		return s.wikiService.UpdatePageMeta(ctx, page)
	}
	if batch != nil {
		page.FolderID = batch.PlannedFolderID[page.Slug]
	}
	if page.Title == "" {
		page.Title = page.Slug
	}
	page.Content = "# " + page.Title
	_, err := s.createWikiPageOrUpdate(ctx, ctx, page)
	return err
}
