package dingtalk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDingTalkSinkOwnership(t *testing.T) {
	t.Run("candidate_disappears_before_batch_checkpoint", func(t *testing.T) {
		api := &fakeAPI{
			workspaces: []workspace{{
				ID:         "space",
				RootNodeID: "root",
				Name:       "Space",
			}},
			nodes: map[string][]node{"root": {}},
		}
		connector := testConnector(api)
		baseline := &types.SyncCursor{}
		bridged,
			err := connector.WithSinkOwnershipCursor(baseline,
			[]types.SourceSinkOwner{{
				ExternalID: "admitted",
				ResourceID: "space",
			}})
		require.NoError(t, err)
		require.Nil(t, baseline.ConnectorCursor)
		items, _, err := connector.FetchIncremental(context.Background(), testConfig("space"), bridged)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, "admitted", items[0].ExternalID)
		require.True(t, items[0].IsDeleted)
	})
	t.Run("still_present_body_is_not_assumed_accepted", func(t *testing.T) {
		api := &fakeAPI{
			workspaces: []workspace{{ID: "space", RootNodeID: "root", Name: "Space"}},
			nodes: map[string][]node{"root": {{
				ID:        "admitted",
				Type:      "FILE",
				Category:  "ALIDOC",
				Extension: "adoc",
				Name:      "Document",
			}}},

			blocks: map[string][]json.RawMessage{"admitted": {rawJSON(`{
 "blockType":"paragraph",
 "children":[{"elementType":"text","text":"body"}]
}`)}},
		}
		connector := testConnector(api)
		bridged,
			err := connector.WithSinkOwnershipCursor(nil,
			[]types.SourceSinkOwner{{
				ExternalID: "admitted",
				ResourceID: "space",
			}})
		require.NoError(t, err)
		_, _, _ = connector.FetchIncremental(context.Background(), testConfig("space"), bridged)
		require.Positive(t, api.blockCalls["admitted"], "ownership bridge must force a source fetch")
	})
}
