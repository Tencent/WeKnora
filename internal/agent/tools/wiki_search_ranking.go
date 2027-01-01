package tools

import (
	"slices"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

func visibleWikiPages(pages []*types.WikiPage, limit int, eligible func(*types.WikiPage) bool) []*types.WikiPage {
	out := make([]*types.WikiPage, 0, min(limit, len(pages)))
	for _, page := range pages {
		if eligible(page) {
			out = append(out, page)
		}
		if len(out) == limit {
			break
		}
	}
	return out
}

// fuseWikiPages gives each page at most one vote per retriever. Keep exact page
// names ahead of related pages, and retain lexical order when rank scores tie.
func fuseWikiPages(query string, lexical, semantic []*types.WikiPage) []*types.WikiPage {
	type candidate struct {
		page  *types.WikiPage
		score float64
		exact bool
	}
	positions := make(map[string]int, len(lexical)+len(semantic))
	candidates := make([]candidate, 0, len(lexical)+len(semantic))
	query = strings.TrimSpace(query)
	equal := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), query) }
	for _, list := range [][]*types.WikiPage{lexical, semantic} {
		seen := make(map[string]bool, len(list))
		for _, p := range list {
			if p == nil || p.ID == "" || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			i, ok := positions[p.ID]
			if !ok {
				i = len(candidates)
				positions[p.ID] = i
				candidates = append(candidates, candidate{page: p, exact: equal(p.Title) || equal(p.Slug) ||
					slices.ContainsFunc(p.Aliases, equal)})
			}
			candidates[i].score += 1 / float64(60+len(seen))
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].exact != candidates[j].exact {
			return candidates[i].exact
		}
		return candidates[i].score > candidates[j].score
	})
	pages := make([]*types.WikiPage, 0, len(candidates))
	for _, c := range candidates {
		pages = append(pages, c.page)
	}
	return pages
}
