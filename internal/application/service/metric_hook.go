package service

import (
	"context"
	"sync"

	"github.com/Tencent/WeKnora/internal/application/service/metric"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// MetricList stores and aggregates metric results
type MetricList struct {
	results []*types.MetricResult
}

// metricCalculators defines all metrics to be calculated
var metricCalculators = []struct {
	calc     interfaces.Metrics                 // Metric calculator implementation
	getField func(*types.MetricResult) *float64 // Field accessor for result
}{
	// Retrieval Metrics
	{metric.NewPrecisionMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.Precision }},
	{metric.NewRecallMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.Recall }},
	{metric.NewNDCGMetric(3), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.NDCG3 }},
	{metric.NewNDCGMetric(10), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.NDCG10 }},
	{metric.NewMRRMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.MRR }},
	{metric.NewMAPMetric(), func(r *types.MetricResult) *float64 { return &r.RetrievalMetrics.MAP }},

	// Generation Metrics
	{metric.NewBLEUMetric(true, metric.BLEU1Gram), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.BLEU1
	}},
	{metric.NewBLEUMetric(true, metric.BLEU2Gram), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.BLEU2
	}},
	{metric.NewBLEUMetric(true, metric.BLEU4Gram), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.BLEU4
	}},
	{metric.NewRougeMetric(true, "rouge-1", "f"), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.ROUGE1
	}},
	{metric.NewRougeMetric(true, "rouge-2", "f"), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.ROUGE2
	}},
	{metric.NewRougeMetric(true, "rouge-l", "f"), func(r *types.MetricResult) *float64 {
		return &r.GenerationMetrics.ROUGEL
	}},
}

// Append calculates and stores metrics for given input
func (m *MetricList) Append(metricInput *types.MetricInput) {
	result := &types.MetricResult{}
	// Calculate all configured metrics
	for _, c := range metricCalculators {
		score := c.calc.Compute(metricInput)
		*c.getField(result) = score
	}
	logger.Infof(context.Background(), "metric: %v", result)
	m.results = append(m.results, result)
}

// Avg calculates average of all stored metric results
func (m *MetricList) Avg() *types.MetricResult {
	if len(m.results) == 0 {
		return &types.MetricResult{}
	}

	avgResult := &types.MetricResult{}
	count := float64(len(m.results))

	// Calculate average for each metric
	for _, config := range metricCalculators {
		sum := 0.0
		for _, r := range m.results {
			sum += *config.getField(r)
		}
		*config.getField(avgResult) = sum / count
	}
	return avgResult
}

// HookMetric tracks evaluation metrics for QA pairs
type HookMetric struct {
	qaPairMetricList   []*qaPairMetric // Per-QA pair metrics
	metricResults      *MetricList     // Aggregated results
	mu                 *sync.RWMutex   // Thread safety
	negativeCount      int
	falsePositiveCount int
}

// qaPairMetric stores metrics for a single QA pair
type qaPairMetric struct {
	qaPair               *types.QAPair
	searchResult         []*types.SearchResult
	rerankResult         []*types.SearchResult
	chatResponse         *types.ChatResponse
	retrievalExpectation *types.RetrievalExpectationResult
}

// NewHookMetric creates a new HookMetric with given capacity
func NewHookMetric(capacity int) *HookMetric {
	return &HookMetric{
		metricResults:    &MetricList{},
		qaPairMetricList: make([]*qaPairMetric, capacity),
		mu:               &sync.RWMutex{},
	}
}

// recordInit initializes metric tracking for a QA pair
func (h *HookMetric) recordInit(index int) {
	h.qaPairMetricList[index] = &qaPairMetric{}
}

// recordQaPair records the QA pair data
func (h *HookMetric) recordQaPair(index int, qaPair *types.QAPair) {
	h.qaPairMetricList[index].qaPair = qaPair
}

// recordSearchResult records search results
func (h *HookMetric) recordSearchResult(index int, searchResult []*types.SearchResult) {
	h.qaPairMetricList[index].searchResult = searchResult
}

// recordRerankResult records reranked results
func (h *HookMetric) recordRerankResult(index int, rerankResult []*types.SearchResult) {
	h.qaPairMetricList[index].rerankResult = rerankResult
}

// recordChatResponse records the generated chat response
func (h *HookMetric) recordChatResponse(index int, chatResponse *types.ChatResponse) {
	h.qaPairMetricList[index].chatResponse = chatResponse
}

func (h *HookMetric) recordRetrievalExpectation(index int, result *types.RetrievalExpectationResult) {
	h.qaPairMetricList[index].retrievalExpectation = result
}

// recordFinish finalizes metrics for a QA pair
func (h *HookMetric) recordFinish(index int) {
	if negative := h.qaPairMetricList[index].retrievalExpectation; negative != nil && negative.Evaluated {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.negativeCount++
		if negative.FalsePositive {
			h.falsePositiveCount++
		}
		return
	}
	// Prepare retrieval source: prefer rerank results, fall back to search results
	retrievalSource := h.qaPairMetricList[index].rerankResult
	if len(retrievalSource) == 0 {
		retrievalSource = h.qaPairMetricList[index].searchResult
	}

	// Map retrieved chunks back to original passage IDs via content matching.
	// ChunkIndex is the chunk's ordinal position in the knowledge base, which
	// does NOT correspond to the dataset's passage IDs. Instead, we match each
	// retrieved chunk's content against the ground truth passages to determine
	// which passage it came from.
	qaPair := h.qaPairMetricList[index].qaPair
	retrievalIDs := make([]int, 0, len(retrievalSource))
	groundTruth := make(map[int]struct{}, len(qaPair.PIDs))
	for _, pid := range qaPair.PIDs {
		groundTruth[pid] = struct{}{}
	}
	missID := -1
	for _, r := range retrievalSource {
		pid, matched := 0, false
		if r != nil && r.Content != "" {
			for i, passage := range qaPair.Passages {
				if passage == "" || i >= len(qaPair.PIDs) {
					continue
				}
				if evaluationPassageMatchesContent(passage, r.Content) {
					pid, matched = qaPair.PIDs[i], true
					break
				}
			}
		}
		if !matched {
			// Keep every returned rank slot. Dropping misses or duplicate hits
			// inflates precision and moves later hits toward the first rank.
			// Synthetic misses must not collide with even negative dataset IDs.
			for {
				if _, exists := groundTruth[missID]; !exists {
					break
				}
				missID--
			}
			pid = missID
			missID--
		}
		retrievalIDs = append(retrievalIDs, pid)
	}

	// Get generated text if available
	generatedTexts := ""
	if h.qaPairMetricList[index].chatResponse != nil {
		generatedTexts = h.qaPairMetricList[index].chatResponse.Content
	}

	// Prepare metric input data
	metricInput := &types.MetricInput{
		RetrievalGT:    [][]int{qaPair.PIDs},
		RetrievalIDs:   retrievalIDs,
		GeneratedTexts: generatedTexts,
		GeneratedGT:    qaPair.Answer,
	}

	// Thread-safe append of metrics
	h.mu.Lock()
	defer h.mu.Unlock()
	h.metricResults.Append(metricInput)
}

// MetricResult returns the averaged metric results
func (h *HookMetric) MetricResult() *types.MetricResult {
	h.mu.RLock()
	defer h.mu.RUnlock()
	result := h.metricResults.Avg()
	if h.negativeCount > 0 {
		rate := float64(h.falsePositiveCount) / float64(h.negativeCount)
		result.RetrievalNegativeMetrics = &types.RetrievalNegativeMetrics{
			ContractVersion:          evaluationRetrievalExpectationContract,
			EvaluatedNoAnswerCount:   h.negativeCount,
			FalsePositiveCount:       h.falsePositiveCount,
			TrueNegativeCount:        h.negativeCount - h.falsePositiveCount,
			FalsePositiveRate:        &rate,
			AnswerableEvaluatedCount: len(h.metricResults.results),
		}
		applicable := len(h.metricResults.results) > 0
		result.PositiveMetricsApplicable = &applicable
	}
	return result
}
