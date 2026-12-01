package core

import (
	"context"
	"errors"
)

// A connector may prove a current node's membership directly. Other connector
// kinds retain the complete-list proof; a failed direct proof never falls back
// to a captured node, stale inventory or broader source selection.
type currentNodeOps[N any] interface {
	CurrentNode(context.Context, *Client, string, string) (N, error)
}

func currentSnapshotNode[N any](
	ctx context.Context, client *Client, root, token string, ops NodeOps[N],
) (N, error) {
	var empty N
	if direct, ok := ops.(currentNodeOps[N]); ok {
		node, err := direct.CurrentNode(ctx, client, root, token)
		if err != nil {
			return empty, err
		}
		if ops.Token(node) != token {
			return empty, errors.New("current source binding identity unconfirmed")
		}
		return node, nil
	}
	nodes, partial, err := ops.List(ctx, client, root)
	if err != nil {
		return empty, err
	}
	if partial != nil {
		return empty, partial
	}
	var selected N
	matches := 0
	for _, node := range nodes {
		if ops.Token(node) == token {
			selected = node
			matches++
		}
	}
	if matches != 1 {
		return empty, errors.New("current source binding unavailable or ambiguous")
	}
	return selected, nil
}
