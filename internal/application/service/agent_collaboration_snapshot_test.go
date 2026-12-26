package service

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func wholeKBTargets(tenantID uint64, n int) (types.SearchTargets, []string) {
	var targets types.SearchTargets
	var ids []string
	for i := range n {
		id := fmt.Sprintf("%08d-0000-4000-8000-%012d", i, i)
		ids = append(ids, id)
		targets = append(targets, &types.SearchTarget{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: id, TenantID: tenantID,
		})
	}
	return targets, ids
}

func roundTrip(t *testing.T, in *inheritedAgentConfig) (*inheritedAgentConfig, []byte) {
	t.Helper()
	data, err := json.Marshal(delegatedConfig{Inherited: in})
	require.NoError(t, err)
	var out delegatedConfig
	require.NoError(t, json.Unmarshal(data, &out))
	require.NotNil(t, out.Inherited)
	return out.Inherited, data
}

// An agent over every knowledge base of a large workspace must be able to
// start children: the whole snapshot has to stay under the 64 KiB limit.
func TestInheritedSnapshotOverManyKnowledgeBasesFitsLimit(t *testing.T) {
	targets, ids := wholeKBTargets(10000, 1000)
	in := &inheritedAgentConfig{
		ModelID: "model", ToolNames: []string{"search_knowledge"}, SearchTargets: targets,
		Config: types.AgentConfig{KnowledgeBases: ids, SystemPrompt: "prompt"}, WritableKBIDs: ids,
	}
	out, data := roundTrip(t, in)
	require.Less(t, len(data), 64<<10)
	require.Equal(t, in, out)
	require.Equal(t, ids, in.Config.KnowledgeBases, "marshalling must not change the parent's configuration")
	require.Equal(t, ids, in.WritableKBIDs)
}

func TestInheritedSnapshotKeepsRestrictionsAndOrder(t *testing.T) {
	own, _ := wholeKBTargets(1, 3)
	shared, _ := wholeKBTargets(2, 2)
	targets := append(types.SearchTargets{}, own[:2]...)
	targets = append(targets,
		&types.SearchTarget{
			Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "docs", TenantID: 1,
			KnowledgeIDs: []string{"d1"},
		},
		&types.SearchTarget{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "tags", TenantID: 1,
			TagIDs: []string{"t1"},
		},
		&types.SearchTarget{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "scope", TenantID: 1,
			ScopeTagIDs: []string{"s1"},
		},
		&types.SearchTarget{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "broad", TenantID: 1,
			DisableRecallThresholds: true,
		},
	)
	targets = append(append(targets, shared...), own[2])
	in := &inheritedAgentConfig{
		ModelID: "model", SearchTargets: targets,
		Config:        types.AgentConfig{KnowledgeBases: []string{own[0].KnowledgeBaseID, "docs"}},
		WritableKBIDs: []string{own[1].KnowledgeBaseID},
	}
	out, _ := roundTrip(t, in)
	require.Equal(t, in, out)
}

func TestInheritedSnapshotWithoutScope(t *testing.T) {
	out, _ := roundTrip(t, &inheritedAgentConfig{ModelID: "model"})
	require.Empty(t, out.SearchTargets)
	require.Empty(t, out.Config.KnowledgeBases)
	require.Empty(t, out.WritableKBIDs)
}

// Children queued before an upgrade keep their complete scope.
func TestInheritedSnapshotReadsPreviousFormat(t *testing.T) {
	var out delegatedConfig
	require.NoError(t, json.Unmarshal([]byte(`{"inherited":{"model_id":"model","config":{"knowledge_bases":["a","b"]},
		"search_targets":[{"type":"knowledge_base","knowledge_base_id":"a","tenant_id":1},
		{"type":"knowledge","knowledge_base_id":"b","tenant_id":2,"knowledge_ids":["d"]}],
		"writable_kb_ids":["a"]}}`), &out))
	require.Equal(t, []string{"a", "b"}, out.Inherited.Config.KnowledgeBases)
	require.Equal(t, []string{"a"}, out.Inherited.WritableKBIDs)
	require.Len(t, out.Inherited.SearchTargets, 2)
	require.Equal(t, []string{"d"}, out.Inherited.SearchTargets[1].KnowledgeIDs)
}

func TestInheritedSnapshotRejectsEmptyScopeEntry(t *testing.T) {
	var out delegatedConfig
	data := []byte(`{"inherited":{"model_id":"model","search_scopes":[{"tenant_id":1}]}}`)
	require.Error(t, json.Unmarshal(data, &out))
}
