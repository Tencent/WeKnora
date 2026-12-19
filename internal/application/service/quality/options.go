package quality

import (
	"math"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/types"
)

// Overrides distinguishes omitted settings from explicit zero values.
type Overrides struct {
	EmbeddingTopK    *int     `json:"embedding_top_k,omitempty"`
	RerankTopK       *int     `json:"rerank_top_k,omitempty"`
	VectorThreshold  *float64 `json:"vector_threshold,omitempty"`
	KeywordThreshold *float64 `json:"keyword_threshold,omitempty"`
	RerankThreshold  *float64 `json:"rerank_threshold,omitempty"`
	RerankModelID    *string  `json:"rerank_model_id,omitempty"`
	RerankEnabled    *bool    `json:"rerank_enabled,omitempty"`
	RRFK             *int     `json:"rrf_k,omitempty"`
	VectorWeight     *float64 `json:"rrf_vector_weight,omitempty"`
	KeywordWeight    *float64 `json:"rrf_keyword_weight,omitempty"`
}

// Policy holds the effective retrieval settings for one profile.
type Policy struct {
	types.RetrievalConfig
	Mode          string `json:"mode"`
	Limit         int    `json:"limit,omitempty"`
	ResolvedMode  string `json:"resolved_mode,omitempty"`
	OrderOnly     bool   `json:"order_only,omitempty"`
	RerankEnabled bool   `json:"rerank_enabled"`
}

func assign[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}

func finiteBetween(x float64, lower, upper float64) bool {
	return x >= lower && x <= upper && !math.IsNaN(x)
}

// Apply validates overrides and identifies adjustments made by the profile.
func (p *Policy) Apply(o Overrides, profile string, explicit bool) ([]string, error) {
	assign(&p.EmbeddingTopK, o.EmbeddingTopK)
	assign(&p.RerankTopK, o.RerankTopK)
	assign(&p.VectorThreshold, o.VectorThreshold)
	assign(&p.KeywordThreshold, o.KeywordThreshold)
	assign(&p.RerankThreshold, o.RerankThreshold)
	assign(&p.RerankModelID, o.RerankModelID)
	assign(&p.RRFK, o.RRFK)
	assign(&p.RRFVectorWeight, o.VectorWeight)
	assign(&p.RRFKeywordWeight, o.KeywordWeight)
	if o.RerankModelID != nil {
		p.RerankEnabled = *o.RerankModelID != ""
	}
	assign(&p.RerankEnabled, o.RerankEnabled)
	if p.EmbeddingTopK < 1 || p.EmbeddingTopK > types.MaxRequestedResults ||
		p.RerankTopK < 1 || p.RerankTopK > types.MaxRequestedResults ||
		!finiteBetween(p.VectorThreshold, 0, 1) || !finiteBetween(p.KeywordThreshold, 0, 1) ||
		!finiteBetween(p.RerankThreshold, -10, 10) || p.RRFK < 1 || p.RRFK > 10000 ||
		!finiteBetween(p.RRFVectorWeight, 1e-6, 1e6) || !finiteBetween(p.RRFKeywordWeight, 1e-6, 1e6) ||
		len(p.RerankModelID) > 64 || p.RerankEnabled && p.RerankModelID == "" {
		return nil, ErrInvalid
	}
	var ignored []string
	if !p.RerankEnabled {
		p.RerankModelID = ""
		p.RerankThreshold = 0
		if o.RerankThreshold != nil || o.RerankModelID != nil {
			ignored = append(ignored, "rerank_disabled")
		}
	}
	if explicit {
		p.VectorThreshold = 0
		p.KeywordThreshold = 0
		ignored = append(ignored, "explicit_scope_thresholds")
	}
	if profile == retrieval.AgentTool {
		if o.RerankTopK != nil || p.Limit < 1 || p.Limit > 30 {
			return nil, ErrInvalid
		}
		p.RerankTopK = p.Limit
		if p.Mode == retrieval.Keyword {
			p.OrderOnly = p.RerankEnabled
			p.RerankThreshold = 0
			ignored = append(ignored, "order_only")
		}
	} else if p.Mode != retrieval.Hybrid || p.Limit != 0 {
		return nil, ErrInvalid
	}
	if p.Mode != retrieval.Hybrid && p.Mode != retrieval.Keyword && p.Mode != retrieval.Semantic {
		return nil, ErrInvalid
	}
	if p.EmbeddingTopK < p.RerankTopK {
		p.EmbeddingTopK = p.RerankTopK
		ignored = append(ignored, "raised_recall_k")
	}
	return ignored, nil
}

// Matching policies may have different requests. Preserve both for execution:
// the agent orders keyword results without applying a rerank threshold, even
// when the KB falls back to semantic recall.
func (p Policy) comparable() Policy {
	if p.ResolvedMode != "" {
		p.Mode = p.ResolvedMode
	}
	p.ResolvedMode = ""
	switch p.Mode {
	case retrieval.Semantic:
		p.KeywordThreshold = 0
	case retrieval.Keyword:
		// A reranker still uses the vector threshold to score image hits.
		if !p.RerankEnabled {
			p.VectorThreshold = 0
		}
	default:
		return p
	}
	p.RRFK, p.RRFVectorWeight, p.RRFKeywordWeight = 0, 0, 0
	return p
}
