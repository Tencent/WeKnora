package core

import "encoding/json"

// UnmarshalJSON reads the provider's canonical shortcut token while retaining
// legacy snapshots. A canonical value, including an empty string, takes priority;
// the legacy spelling cannot redirect an explicitly resolved provider identity.
func (n *WikiNode) UnmarshalJSON(data []byte) error {
	type nodeFields WikiNode
	var wire *struct {
		nodeFields
		OriginToken *string `json:"origin_node_token"`
		LegacyID    string  `json:"origin_node_id"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire == nil {
		return nil // Match encoding/json's existing null behavior for structs.
	}
	node := WikiNode(wire.nodeFields)
	if wire.OriginToken != nil {
		node.OriginNodeID = *wire.OriginToken
	} else {
		node.OriginNodeID = wire.LegacyID
	}
	*n = node
	return nil
}
