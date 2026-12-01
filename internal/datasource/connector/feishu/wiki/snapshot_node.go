package wiki

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
)

// CurrentNode proves membership using live node/ancestor reads, as the existing
// picker does, but fails closed on any missing or ambiguous evidence. Re-listing
// an entire Wiki for each document can exhaust the unchanged source-proof TTL.
// No ancestry or permission fact is reused across snapshot checks.
func (o wikiOps) CurrentNode(
	ctx context.Context, client *core.Client, resourceID, token string,
) (core.WikiNode, error) {
	space, root := parseWikiResourceID(resourceID)
	selected, err := client.GetWikiNodeInSpace(ctx, space, token)
	if err != nil {
		return core.WikiNode{}, err
	}
	if root == "" {
		return selected, nil
	}
	current := selected
	seen := map[string]bool{token: true}
	for depth := 0; depth < 64; depth++ {
		if current.NodeToken == root {
			return selected, nil
		}
		parent := current.ParentNodeID
		if parent == "" || seen[parent] {
			return core.WikiNode{}, errors.New("current wiki source binding outside configured root or cyclic")
		}
		seen[parent] = true
		current, err = client.GetWikiNodeInSpace(ctx, space, parent)
		if err != nil {
			return core.WikiNode{}, err
		}
	}
	return core.WikiNode{}, errors.New("current wiki source ancestry proof exceeds depth limit")
}
