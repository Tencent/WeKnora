package interfaces

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/types"
)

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
}
type EvaluationRunRequest struct {
	EvaluationRunConfig
	IdempotencyKey string `json:"idempotency_key"`
}
type EvaluationRunView struct {
	runs.Run
	Config EvaluationRunConfig     `json:"config"`
	Detail *types.EvaluationDetail `json:"detail,omitempty"`
}
type EvaluationItemView struct {
	runs.Item
	Input   json.RawMessage `json:"input"`
	Outcome json.RawMessage `json:"outcome"`
}
type EvaluationCenter interface {
	StartEvaluationRun(context.Context, EvaluationRunRequest) (*EvaluationRunView, error)
	ListEvaluationRuns(context.Context) ([]EvaluationRunView, error)
	GetEvaluationRun(context.Context, string, int) (*EvaluationRunView, []EvaluationItemView, error)
	ControlEvaluationRun(context.Context, string, string, string) (*EvaluationRunView, error)
}
