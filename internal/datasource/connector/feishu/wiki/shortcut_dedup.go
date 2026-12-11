package wiki

import (
	"context"
	"errors"
	"sort"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

// Unlike pruning an entire shortcut subtree, object identity deduplication
// works with partial enumeration: an accessible missing descendant survives.
// Prefer an already checkpointed node so recovery does not rekey knowledge.
func dedupeWikiObjects(nodes []core.WikiNode, prior map[string]bool) []core.WikiNode {
	out := append([]core.WikiNode(nil), nodes...)
	winners := map[string]int{}
	for i, n := range out {
		if n.ObjToken == "" || n.ObjType == "" {
			continue
		}
		key := n.ObjType + ":" + n.ObjToken
		old, exists := winners[key]
		if !exists {
			winners[key] = i
			continue
		}
		previous := out[old]
		if (prior[wikiSyncToken(n)] && !prior[wikiSyncToken(previous)]) ||
			(prior[wikiSyncToken(n)] == prior[wikiSyncToken(previous)] && previous.NodeType == "shortcut" && n.NodeType != "shortcut") {
			out[old].ListingOnly = true
			winners[key] = i
		} else {
			out[i].ListingOnly = true
		}
	}
	return out
}

func newWikiOps(region core.Region, cursor *types.SyncCursor, roots ...string) wikiOps {
	o := wikiOps{region: region, prior: map[string]bool{}, listing: &wikiListingPlan{roots: roots, results: map[string]wikiListing{}, served: map[string]bool{}}}
	if cursor != nil {
		o.listing.previous = o.DecodeCursorTimes(cursor.ConnectorCursor)
		for _, times := range o.DecodeCursorTimes(cursor.ConnectorCursor) {
			for token := range times {
				o.prior[token] = true
			}
		}
	}
	return o
}

const wikiIdentityOnlyRevision = "__published_identity__"

func newWikiOpsWithHistory(ctx context.Context, region core.Region, cursor *types.SyncCursor, roots ...string) wikiOps {
	o := newWikiOps(region, cursor, roots...)
	p := o.listing
	p.history = core.WikiIdentityHistory(ctx)
	for _, identity := range p.history {
		o.prior[identity.ExternalID] = true
	}
	for root, identities := range o.IdentityHistoryTimes() {
		if p.previous == nil {
			p.previous = map[string]map[string]string{}
		}
		if p.previous[root] == nil {
			p.previous[root] = map[string]string{}
		}
		for token, unknownRevision := range identities {
			if _, confirmed := p.previous[root][token]; !confirmed {
				p.previous[root][token] = unknownRevision
			}
		}
	}
	return o
}

// Preserve the affiliation of existing identities across repeated partial
// listings. The sentinel cannot equal an object edit timestamp, so it never
// skips an unacknowledged fetch (including objects with no edit timestamp).
func (o wikiOps) IdentityHistoryTimes() map[string]map[string]string {
	if o.listing == nil {
		return nil
	}
	selected := map[string]bool{}
	for _, root := range o.listing.roots {
		selected[root] = true
	}
	out := map[string]map[string]string{}
	for _, old := range o.listing.history {
		if !selected[old.ResourceID] {
			continue // A scope edit must not turn history outside the selection into deletions.
		}
		if out[old.ResourceID] == nil {
			out[old.ResourceID] = map[string]string{}
		}
		out[old.ResourceID][old.ExternalID] = wikiIdentityOnlyRevision
	}
	return out
}

type wikiListing struct {
	nodes []core.WikiNode
	err   error
}

// Select identities across the complete selected scope before publishing the
// first root. Root ordering must never override a durable published identity.
// Listings remain serial and retain their original partial/fatal errors.
type wikiListingPlan struct {
	roots    []string
	previous map[string]map[string]string
	history  []types.WikiPublishedIdentity
	results  map[string]wikiListing
	served   map[string]bool
	prepared bool
}

func (o wikiOps) prepareListings(ctx context.Context, client *core.Client) {
	p := o.listing
	if p.prepared {
		return
	}
	p.prepared = true
	roots := append([]string(nil), p.roots...)
	sort.Strings(roots)
	var nodes []core.WikiNode
	var owners []string
	for _, root := range roots {
		if _, ok := p.results[root]; ok {
			continue
		}
		space, token := parseWikiResourceID(root)
		n, err := client.ListWikiNodesRecursiveFrom(ctx, space, token)
		p.results[root] = wikiListing{nodes: n, err: err}
		for _, node := range n {
			nodes = append(nodes, node)
			owners = append(owners, root)
		}
	}
	present := map[string]bool{}
	for _, n := range nodes {
		present[n.NodeToken] = true
	}
	fallback := map[string]bool{}
	for i, n := range nodes {
		if n.NodeType == "shortcut" && n.OriginNodeID != "" && o.prior[n.OriginNodeID] && !present[n.OriginNodeID] && !o.prior[n.NodeToken] {
			nodes[i].SyncIdentity = n.OriginNodeID
			fallback[n.OriginNodeID] = true
		}
	}
	nodes, owners = preserveMissingWikiIdentities(nodes, owners, p.history, fallback)
	// An explicitly proven accessible shortcut allows this selected root to
	// remain partial, retaining every old checkpoint/deletion guard. Other
	// fatal roots keep their original stop behavior.
	for root, r := range p.results {
		var partial *core.PartialWikiNodeListError
		if r.err == nil || errors.As(r.err, &partial) {
			continue
		}
		for token := range p.previous[root] {
			if fallback[token] {
				r.err = &core.PartialWikiNodeListError{Failures: []core.WikiNodeListFailure{{Node: core.WikiNode{NodeToken: token}, Err: r.err}}}
				p.results[root] = r
				break
			}
		}
	}
	nodes = dedupeWikiObjects(nodes, o.prior)
	// Existing duplicates cannot be removed automatically or left serving an
	// old revision forever. Refresh their existing identities, while admitting
	// just one identity for objects that have never been published.
	chosen := map[string]int{}
	for i, n := range nodes {
		token := wikiSyncToken(n)
		if o.prior[token] {
			nodes[i].ListingOnly = false
		}
		if nodes[i].ListingOnly {
			continue
		}
		if old, ok := chosen[token]; ok {
			_, oldBound := p.previous[owners[old]][token]
			_, newBound := p.previous[owners[i]][token]
			if newBound && !oldBound {
				nodes[old].ListingOnly = true
				chosen[token] = i
			} else {
				nodes[i].ListingOnly = true
			}
		} else {
			chosen[token] = i
		}
	}
	for root, result := range p.results {
		result.nodes = nil
		p.results[root] = result
	}
	for i, n := range nodes {
		root := owners[i]
		r := p.results[root]
		r.nodes = append(r.nodes, n)
		p.results[root] = r
	}
}

// An accessible object may represent an older published identity whose node
// disappeared from the cursor/listing. Object-token evidence comes from the
// source's published metadata and the current live listing; it never permits a
// fetch without current access. Multiple historical aliases are refreshed in
// place, rather than deleted or left permanently stale.
func preserveMissingWikiIdentities(nodes []core.WikiNode, owners []string, history []types.WikiPublishedIdentity, fallback map[string]bool) ([]core.WikiNode, []string) {
	if len(history) == 0 {
		return nodes, owners
	}
	type candidate struct {
		first int
		roots map[string]int
	}
	objects := map[string]*candidate{}
	present := map[string]bool{}
	prefer := func(next, old int) bool {
		return nodes[old].NodeType == "shortcut" && nodes[next].NodeType != "shortcut"
	}
	for i, n := range nodes {
		present[wikiSyncToken(n)] = true
		if n.ObjType == "" || n.ObjToken == "" {
			continue
		}
		key := n.ObjType + ":" + n.ObjToken
		c := objects[key]
		if c == nil {
			c = &candidate{first: i, roots: map[string]int{}}
			objects[key] = c
		} else if prefer(i, c.first) {
			c.first = i
		}
		if old, ok := c.roots[owners[i]]; !ok || prefer(i, old) {
			c.roots[owners[i]] = i
		}
	}
	for _, old := range history {
		if present[old.ExternalID] {
			continue
		}
		c := objects[old.ObjType+":"+old.ObjToken]
		if c == nil {
			continue
		}
		i := c.first
		if bound, ok := c.roots[old.ResourceID]; ok {
			i = bound
		}
		n := nodes[i]
		n.SyncIdentity, n.ListingOnly = old.ExternalID, false
		nodes, owners = append(nodes, n), append(owners, owners[i])
		present[old.ExternalID], fallback[old.ExternalID] = true, true
	}
	return nodes, owners
}

func (o wikiOps) ListingOnly(n core.WikiNode) bool { return n.ListingOnly }

func wikiSyncToken(n core.WikiNode) string {
	if n.SyncIdentity != "" {
		return n.SyncIdentity
	}
	return n.NodeToken
}

// A root can recover or be reordered without invalidating the same document's
// confirmed revision previously checkpointed through another selected root.
func (o wikiOps) PriorRevisionMatches(n core.WikiNode) bool {
	if o.listing == nil || o.EditTime(n) == "" {
		return false
	}
	for _, times := range o.listing.previous {
		if times[wikiSyncToken(n)] == o.EditTime(n) {
			return true
		}
	}
	return false
}
