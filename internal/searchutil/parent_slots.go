package searchutil

import "github.com/Tencent/WeKnora/internal/types"

type parentSlotKey struct{ kb, knowledge, chunk string }

func slotKey(row *types.SearchResult) parentSlotKey {
	id := row.ParentChunkID
	if id == "" {
		id = row.ID
	}
	return parentSlotKey{row.KnowledgeBaseID, row.KnowledgeID, id}
}

// CollapseParentSlots gives a retrieved parent and its children one result slot.
// Only already-authorized hits are considered; this never fetches parent content.
// The best child's coordinates and source proof remain intact when no resolved
// parent is present. Returned rows are copies, so scoring and citation updates
// cannot mutate another request's results.
func CollapseParentSlots(results []*types.SearchResult) []*types.SearchResult {
	type group struct {
		best, parent *types.SearchResult
		ids          []string
	}
	groups := make(map[parentSlotKey]*group, len(results))
	order := make([]*group, 0, len(results))
	for _, row := range results {
		if row == nil {
			continue
		}
		k := slotKey(row)
		g := groups[k]
		// Missing IDs do not prove a shared parent; keep those rows separate.
		if g == nil || k.chunk == "" {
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

// DiversifyParentCandidates visits the first candidate of each parent before
// taking a second sibling. Input must be in relevance order. It retains every
// passage and score, allowing rerank to choose a lower-recall-ranked sibling
// without allowing one large parent to exhaust its candidate budget.
func DiversifyParentCandidates(results []*types.SearchResult) []*types.SearchResult {
	groups := make(map[parentSlotKey]int, len(results))
	var families [][]*types.SearchResult
	for _, row := range results {
		if row == nil {
			continue
		}
		k := slotKey(row)
		index, found := groups[k]
		if !found || k.chunk == "" {
			index = len(families)
			groups[k] = index
			families = append(families, nil)
		}
		families[index] = append(families[index], row)
	}
	out := make([]*types.SearchResult, 0, len(results))
	for round := 0; ; round++ {
		before := len(out)
		for _, family := range families {
			if round < len(family) {
				out = append(out, family[round])
			}
		}
		if len(out) == before {
			return out
		}
	}
}
