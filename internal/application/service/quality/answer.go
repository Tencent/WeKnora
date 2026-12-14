package quality

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
)

// Answer contains the generated text and references matched to the model input.
type Answer struct {
	Sent      bool             `json:"sent"`
	Text      string           `json:"text"`
	Fallback  bool             `json:"fallback"`
	Truncated bool             `json:"truncated"`
	Sources   []trace.Evidence `json:"sent_evidence"`
	Citations []trace.Evidence `json:"citations"`
	Invalid   int              `json:"invalid_citations"`
}

// Generator runs an isolated answer through the production generation pipeline.
// Generation is coupled to the production pipeline implementation, never a
// second prompt builder or an agent with tools.
type Generator interface {
	GenerationHash() string
	DefaultAnswerModel(context.Context, string) (string, error)
	Answer(context.Context, Plan, string, bool) (Answer, error)
}

func (s *Service) defaultAnswerModel(ctx context.Context, kb string) (string, error) {
	g, ok := s.deps.Runner.(Generator)
	if !ok {
		return "", ErrUnavailable
	}
	id, err := g.DefaultAnswerModel(ctx, kb)
	if err != nil || id == "" {
		return "", ErrUnavailable
	}
	return id, nil
}

func answerFingerprint(r Runner) string {
	if g, ok := r.(Generator); ok {
		return g.GenerationHash()
	}
	return ""
}

func (s *Service) runAnswer(ctx context.Context, a Actor, spec Spec, p Plan, f Frozen, ks []int) (Result, error) {
	g, ok := s.deps.Runner.(Generator)
	if !ok || g.GenerationHash() != f.Generation {
		return Result{}, ErrConflict
	}
	ctx, r := trace.Start(isolated(ctx), TraceKey(a.Tenant), true, true)
	ctx = trace.Begin(ctx, p.Profile, p.Query)
	ctx = retrieval.WithFusion(retrieval.WithProfile(ctx, p.Profile), p.Effective.RetrievalConfig)
	answer, err := g.Answer(ctx, p, f.Model, spec.QueryInput == "effective")
	snapshot, _ := r.Seal()
	if err != nil {
		return Result{}, err
	}
	if snapshot.SingleKB != "" && snapshot.SingleKB != p.Targets[0].KnowledgeBaseID {
		return Result{}, ErrMissing
	}
	if !answer.Fallback {
		rows, reason := orderedRows(snapshot, "context_prepared")
		sent := false
		for _, call := range snapshot.Calls {
			for _, stage := range call.Stages {
				if stage.Kind == "model_context_sent" {
					sent = true
				}
			}
		}
		if reason == "" && sent {
			answer.Sent = true
			for _, row := range rows {
				if len(row) == 0 || row[0].KB != snapshot.SingleKB {
					return Result{}, ErrMissing
				}
				answer.Sources = append(answer.Sources, row[0])
			}
		}
	}
	for _, citation := range modelcontext.PublicChunkReferences(answer.Text) {
		i := slices.IndexFunc(answer.Sources, func(e trace.Evidence) bool {
			return e.Chunk != "" && e.Chunk == citation.ChunkID &&
				(citation.KnowledgeBaseID == "" || citation.KnowledgeBaseID == e.KB)
		})
		if i < 0 {
			answer.Invalid++
		} else {
			answer.Citations = append(answer.Citations, answer.Sources[i])
		}
	}
	out := evaluate(spec, ProbeResult{Trace: snapshot}, ks)
	out.Answer = &answer
	return out, nil
}
