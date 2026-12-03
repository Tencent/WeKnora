package core

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWikiNodeOriginTokenCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, fields, want string
	}{
		{"canonical", `"origin_node_token":"origin"`, "origin"},
		{"legacy", `"origin_node_id":"legacy"`, "legacy"},
		{"canonical priority", `"origin_node_token":"origin","origin_node_id":"other"`, "origin"},
		{"explicit empty", `"origin_node_token":"","origin_node_id":"other"`, ""},
		{"absent", `"title":"No origin"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var node WikiNode
			require.NoError(t, json.Unmarshal([]byte(`{"node_token":"alias","space_id":"100",`+tc.fields+`}`), &node))
			require.Equal(t, tc.want, node.OriginNodeID)
			require.Equal(t, "alias", node.NodeToken)
			require.Equal(t, "100", node.SpaceID)
			wire, err := json.Marshal(node)
			require.NoError(t, err)
			require.Contains(t, string(wire), `"origin_node_token":`)
			require.NotContains(t, string(wire), `"origin_node_id":`)
		})
	}
}

func TestWikiNodeMalformedOriginDoesNotPartiallyReplaceIdentity(t *testing.T) {
	node := WikiNode{NodeToken: "retained", OriginNodeID: "retained-origin"}
	require.Error(t, json.Unmarshal([]byte(`{"node_token":"changed","origin_node_token":123}`), &node))
	require.Equal(t, "retained", node.NodeToken)
	require.Equal(t, "retained-origin", node.OriginNodeID)
	require.NoError(t, json.Unmarshal([]byte(`null`), &node))
	require.Equal(t, "retained", node.NodeToken)
	require.Equal(t, "retained-origin", node.OriginNodeID)
}
