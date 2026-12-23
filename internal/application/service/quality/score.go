package quality

import (
	"slices"

	"github.com/Tencent/WeKnora/internal/application/service/metric"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Score reports one ranking cutoff with one-based evidence group numbers.
type Score struct {
	Verdict string  `json:"verdict"`
	K       int     `json:"k"`
	Depth   int     `json:"depth"`
	Hit     bool    `json:"hit"`
	Recall  float64 `json:"recall"`
	RR      float64 `json:"rr"`
	NDCG    float64 `json:"ndcg"`
	Groups  int     `json:"groups"`
	Covered []int   `json:"covered"`
	Reason  string  `json:"reason,omitempty"`
}
type (
	// Ranking preserves all result positions, including unrelated and duplicate hits.
	Ranking [][]trace.Evidence

	// Result records observations for one arm without changing the test specification.
	Result struct {
		Stages   []StageResult  `json:"stages,omitempty"`
		Tool     *ToolExecution `json:"tool,omitempty"`
		Config   string         `json:"config_hash"`
		Scope    string         `json:"scope_hash"`
		Elapsed  int64          `json:"elapsed_ms"`
		Calls    int            `json:"retrieval_calls"`
		Score    Score          `json:"score"`
		AtK      []Score        `json:"at_k,omitempty"`
		Rows     Ranking        `json:"rows,omitempty"`
		Answer   *Answer        `json:"answer,omitempty"`
		Degraded bool           `json:"degraded,omitempty"`
	}
)

func matches(e Anchor, row []trace.Evidence) bool {
	return slices.ContainsFunc(row, func(n trace.Evidence) bool {
		return n.Document == e.Document &&
			(e.Chunk == "" || n.Chunk == e.Chunk &&
				(e.Revision == nil || n.Revision != nil && *n.Revision == *e.Revision))
	})
}

// A row may cover multiple evidence groups but contributes at most one
// ranking gain. Unrelated and duplicate rows still consume rank positions.
func scoreAt(spec Spec, rows Ranking, k int) Score {
	groups := spec.Expect.Evidence.All
	s := Score{K: k, Depth: len(rows), Groups: len(groups), Verdict: "inconclusive"}
	if spec.Assert.Match == "none" {
		s.Reason = "no_assertion"
		return s
	}
	gt := make([]int, len(groups))
	for i := range gt {
		gt[i] = i + 1
	}
	input := types.MetricInput{RetrievalGT: [][]int{gt}}
	for i, row := range rows[:min(k, len(rows))] {
		label := -i - 1
		for j, g := range groups {
			if !slices.ContainsFunc(g.Any, func(e Anchor) bool { return matches(e, row) }) {
				continue
			}
			if !slices.Contains(s.Covered, j+1) {
				s.Covered = append(s.Covered, j+1)
				if label < 0 {
					label = j + 1
				}
			}
		}
		input.RetrievalIDs = append(input.RetrievalIDs, label)
	}
	s.Verdict = "fail"
	s.Hit = len(s.Covered) > 0
	if len(groups) > 0 {
		s.Recall = float64(len(s.Covered)) / float64(len(groups))
		s.RR = metric.NewMRRMetric().Compute(&input)
		s.NDCG = metric.NewNDCGMetric(k).Compute(&input)
	}
	if spec.Assert.Match == "empty" && len(rows) == 0 || spec.Assert.Match == "exclude" && !s.Hit ||
		spec.Assert.Match == "any_group" && s.Hit || spec.Assert.Match == "all_groups" && s.Recall == 1 {
		s.Verdict = "pass"
	}
	return s
}

// A parallel branch isn't a global ranking. Select a single completed
// ordered stage and retain lineage across consolidation of adjacent chunks.
func orderedRows(snapshot trace.Snapshot, kind string) (Ranking, string) {
	if snapshot.Coverage != "detail" || snapshot.Partial || snapshot.Truncated {
		return nil, "partial_trace"
	}
	var found bool
	var rows Ranking
	parents := map[int][]trace.Evidence{}
	for _, call := range snapshot.Calls {
		for _, stage := range call.Stages {
			if stage.Truncated || stage.Status == "degraded" || stage.Status == "failed" {
				return nil, "degraded"
			}
			// The agent's final list is the one left after its output budget.
			output := kind == "final" && call.Profile == retrieval.AgentTool && stage.Kind == "tool_output"
			selected := (stage.Kind == kind || output) && stage.Status != "skipped"
			if selected {
				if found || stage.Output > 500 || stage.Output < 0 {
					return nil, "ambiguous_stage"
				}
				found = true
				rows = make(Ranking, stage.Output)
			}
			for _, node := range stage.Nodes {
				if node.Out <= 0 {
					continue
				}
				var evidence []trace.Evidence
				if node.Document != "" {
					evidence = append(evidence, node.Evidence)
				}
				for _, id := range node.Parents {
					for _, e := range parents[id] {
						if !slices.ContainsFunc(
							evidence,
							func(other trace.Evidence) bool {
								return other.Document == e.Document &&
									other.Chunk == e.Chunk
							},
						) {
							evidence = append(evidence, e)
						}
					}
				}
				parents[node.ID] = evidence
				if selected {
					if node.Out > len(rows) || len(rows[node.Out-1]) > 0 {
						return nil, "partial_trace"
					}
					rows[node.Out-1] = evidence
				}
			}
		}
	}
	if !found {
		return nil, "not_executed"
	}
	if slices.ContainsFunc(rows, func(row []trace.Evidence) bool { return len(row) == 0 }) {
		return nil, "partial_trace"
	}
	return rows, ""
}

// StageResult compares ranked evidence without persisting private trace nodes.
type StageResult struct {
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Output  int    `json:"output_count"`
	Ranking string `json:"ranking_hash"`
}

func stageResults(s trace.Snapshot) []StageResult {
	var stages []StageResult
	for _, call := range s.Calls {
		for _, stage := range call.Stages {
			// Branch IDs and timings vary between executions. Compare only the
			// observed ranks and evidence, without treating scheduling as a change.
			var ranked []string
			for _, node := range stage.Nodes {
				if node.Out > 0 {
					ranked = append(ranked, Fingerprint([]any{node.Out, node.Evidence}))
				}
			}
			slices.Sort(ranked)
			stages = append(stages, StageResult{stage.Kind, stage.Status, stage.Output, Fingerprint(ranked)})
		}
	}
	return stages
}

func evaluate(spec Spec, p ProbeResult, ks []int) Result {
	rows, why := orderedRows(p.Trace, spec.Assert.Stage)
	result := Result{
		Config: p.Hash, Tool: p.Tool, Calls: len(p.Trace.Calls), Rows: rows, Stages: stageResults(p.Trace),
	}
	if why != "" {
		result.Score = Score{K: spec.Assert.K, Verdict: "inconclusive", Reason: why}
		result.Degraded = why == "partial_trace" || why == "degraded"
		return result
	}
	result.Score = scoreAt(spec, rows, spec.Assert.K)
	for _, k := range ks {
		result.AtK = append(result.AtK, scoreAt(spec, rows, k))
	}
	return result
}
