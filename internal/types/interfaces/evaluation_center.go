package interfaces

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/types"
)

// EvaluationRunConfig pins the dataset, engine and bounded runtime configuration.
type EvaluationRunConfig struct {
	DatasetID        string `json:"dataset_id"`
	KnowledgeBaseID  string `json:"knowledge_base_id"`
	ChatModelID      string `json:"chat_model_id"`
	RerankModelID    string `json:"rerank_model_id"`
	Mode             string `json:"mode"`
	MaxQuestions     int    `json:"max_questions"`
	MaxOutputTokens  int    `json:"max_output_tokens"`
	TopK             int    `json:"top_k"`
	EngineRevision   string `json:"engine_revision"`
	EmbeddingModelID string `json:"embedding_model_id"`
	ModelConfigHash  string `json:"model_config_hash"`
	// RerankDiagnosticsRequired is set by the server for verifiable explicit rerank runs.
	RerankDiagnosticsRequired bool `json:"rerank_diagnostics_required,omitempty"`
	// SearchErrorsRequired identifies runs that reject hidden retrieval degradation.
	SearchErrorsRequired bool `json:"search_errors_required,omitempty"`
	// RetrievalExpectationContract is pinned by the server for retrieval negatives.
	RetrievalExpectationContract string `json:"retrieval_expectation_contract,omitempty"`
}

// EvaluationRunRequest adds a client retry identity to the immutable configuration.
type EvaluationRunRequest struct {
	EvaluationRunConfig
	IdempotencyKey string `json:"idempotency_key"`
}

// EvaluationRunView exposes retained state without provider credentials or lease-owner secrets.
type EvaluationRunView struct {
	runs.Run
	Config EvaluationRunConfig     `json:"config"`
	Detail *types.EvaluationDetail `json:"detail,omitempty"`
}

// EvaluationItemView exposes one original input and its actual retained observation.
type EvaluationItemView struct {
	runs.Item
	Input   json.RawMessage `json:"input"`
	Outcome json.RawMessage `json:"outcome"`
}

// EvaluationCenter extends the existing evaluation service without breaking legacy implementers.
type EvaluationCenter interface {
	StartEvaluationRun(context.Context, EvaluationRunRequest) (*EvaluationRunView, error)
	ListEvaluationRuns(context.Context) ([]EvaluationRunView, error)
	GetEvaluationRun(context.Context, string, int) (*EvaluationRunView, []EvaluationItemView, error)
	ControlEvaluationRun(context.Context, string, string, string) (*EvaluationRunView, error)
}

// EvaluationRunHistory adds cursor navigation without breaking legacy centers.
type EvaluationRunHistory interface {
	ListEvaluationRunsPage(context.Context, string) ([]EvaluationRunView, string, error)
}
