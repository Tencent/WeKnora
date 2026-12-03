package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestEvaluationCenterRerankContractIsServerOwned(t *testing.T) {
	config := interfaces.EvaluationRunConfig{
		Mode: "rerank", DatasetID: "jsonl:fixture:version", EngineRevision: "fixture-revision",
	}
	require.NoError(t, normalizeEvaluationRunConfig(&config))
	require.True(t, config.RerankDiagnosticsRequired, "client false cannot disable execution validation")
	require.True(t, config.SearchErrorsRequired, "client false cannot permit hidden retrieval degradation")
	config.Mode = "hybrid"
	require.NoError(t, normalizeEvaluationRunConfig(&config))
	require.False(t, config.RerankDiagnosticsRequired, "the server must not claim rerank ran for another mode")
}
