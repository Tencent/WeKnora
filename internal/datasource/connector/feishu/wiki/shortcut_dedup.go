package wiki

import (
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
		if (prior[n.NodeToken] && !prior[previous.NodeToken]) ||
			(prior[n.NodeToken] == prior[previous.NodeToken] && previous.NodeType == "shortcut" && n.NodeType != "shortcut") {
			out[old].ListingOnly = true
			winners[key] = i
		} else {
			out[i].ListingOnly = true
		}
	}
	return out
}

func newWikiOps(region core.Region, cursor *types.SyncCursor) wikiOps {
	o := wikiOps{region: region, prior: map[string]bool{}, objects: map[string]string{}}
	if cursor != nil {
		for _, times := range o.DecodeCursorTimes(cursor.ConnectorCursor) {
			for token := range times {
				o.prior[token] = true
			}
		}
	}
	return o
}

func (o wikiOps) ListingOnly(n core.WikiNode) bool { return n.ListingOnly }
