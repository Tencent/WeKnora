package searchutil

import "github.com/Tencent/WeKnora/internal/types"

// CollapseParentSlots gives a retrieved parent and its children one result slot.
// Only already-authorized hits are considered; this never fetches parent content.
// The best child's coordinates and source proof remain intact when no resolved
// parent is present. Returned rows are copies, so scoring and citation updates
// cannot mutate another request's results.
func CollapseParentSlots(results []*types.SearchResult) []*types.SearchResult {
	type key struct{ kb, knowledge, chunk string }
	type group struct {
		best, parent *types.SearchResult
		ids          []string
	}
	groups := make(map[key]*group, len(results))
	order := make([]*group, 0, len(results))
	for _, row := range results {
		if row == nil {
			continue
		}
		id := row.ID
		if row.ParentChunkID != "" {
			id = row.ParentChunkID
		}
		k := key{row.KnowledgeBaseID, row.KnowledgeID, id}
		g := groups[k]
		// Missing IDs do not prove a shared parent; keep those rows separate.
		if g == nil || id == "" {
			g = &group{}
			groups[k] = g
			order = append(order, g)
		}
		if g.best == nil || row.Score > g.best.Score {
			g.best = row
		}
		if row.MatchType == types.MatchTypeParentChunk &&
			(g.parent == nil || row.Score > g.parent.Score) {
			g.parent = row
		}
		g.ids = append(g.ids, row.ID)
		g.ids = append(g.ids, row.SubChunkID...)
	}
	out := make([]*types.SearchResult, 0, len(order))
	for _, g := range order {
		chosen := g.best
		if g.parent != nil {
			chosen = g.parent
		}
		cloned := *chosen
		cloned.Score = g.best.Score
		cloned.SubChunkID = nil
		seen := map[string]bool{cloned.ID: true, "": true}
		for _, id := range g.ids {
			if !seen[id] {
				cloned.SubChunkID = append(cloned.SubChunkID, id)
				seen[id] = true
			}
		}
		out = append(out, &cloned)
	}
	return out
}
