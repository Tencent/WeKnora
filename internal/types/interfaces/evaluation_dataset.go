package interfaces

import (
	"context"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/types"
)

// EvaluationDatasetLibrary is optional: legacy dataset providers and test
// doubles keep their existing DatasetService contract.
type EvaluationDatasetLibrary interface {
	ImportDatasetVersion(context.Context, string, *evaldata.Bundle) (*types.EvaluationDatasetVersion, error)
	ListDatasetVersions(context.Context, string) ([]types.EvaluationDatasetVersion, error)
	GetDatasetVersion(context.Context, string, string) (*evaldata.Bundle, error)
}

// EvaluationDatasetCorpusProvider supplies complete versioned corpora, including
// distractors. Nil means the legacy dataset's existing corpus path applies.
type EvaluationDatasetCorpusProvider interface {
	DatasetPassages(context.Context, string) ([]string, error)
}

// EvaluationDatasetOriginProvider preserves the immutable corpus identities and
// declared sources. Nil retains the existing legacy corpus behavior.
type EvaluationDatasetOriginProvider interface {
	DatasetCorpus(context.Context, string) ([]evaldata.Passage, error)
}

// EvaluationKnowledgeCorpusCreator adds source receipts without changing the
// legacy passage API or treating dataset IDs as database chunk primary keys.
type EvaluationKnowledgeCorpusCreator interface {
	CreateEvaluationCorpus(context.Context, string, string, []evaldata.Passage) (
		*types.Knowledge, *types.EvaluationCorpusManifest, error,
	)
}

// EvaluationDatasetAdmission rejects unsupported immutable dataset kinds before
// creating temporary knowledge bases or resolving/invoking any model.
type EvaluationDatasetAdmission interface {
	ValidateDatasetForEvaluation(context.Context, string) error
}

// EvaluationDatasetModeProvider adds explicit center-mode projection without
// changing the strict legacy DatasetService or its implementers.
type EvaluationDatasetModeProvider interface {
	GetDatasetForEvaluation(context.Context, string, string) ([]*types.QAPair, error)
}
