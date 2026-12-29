package modelgov

import (
	"context"
	"math"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/asr"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/imageprep"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
)

type meter struct {
	svc    *Service
	target target
}

// Each observation belongs to one synchronous invocation. The embedding
// pool creates one per sub-batch. API retries are sequential in that batch.
type observation struct {
	meter
	ctx      context.Context
	hold     usage
	current  *ticket
	measured types.TokenUsage
}

func (o *observation) Observe(u types.TokenUsage) { o.measured.Accumulate(u) }

func (o *observation) Retry(previous error) error {
	a := o.current
	if a == nil {
		return previous
	}
	a.finish(o.ctx, reported(o.measured), previous)
	o.measured = types.TokenUsage{}
	next, err := o.svc.begin(o.ctx, o.target, o.hold, sequence{
		primary: o.target.id, callID: a.event.CallID, attempt: a.event.Attempt, reason: classify(previous),
	})
	o.current = next
	if err != nil {
		o.current = nil
	}
	return err
}

func measure[T any](ctx context.Context, m meter, hold usage, call func(context.Context) (T, error),
	fallback func(T) usage,
) (T, error) {
	a, err := m.svc.begin(ctx, m.target, hold, sequence{})
	if err != nil {
		var zero T
		return zero, err
	}
	o := &observation{meter: m, ctx: ctx, hold: hold, current: a}
	ctx = api.WithUsageObserver(ctx, o)
	out, err := call(ctx)
	if o.current != nil {
		u := reported(o.measured)
		if err == nil && u.quality == "" {
			u = fallback(out)
		}
		o.current.finish(ctx, u, err)
	}
	return out, err
}

func (m meter) batch(ctx context.Context, query string, texts []string, images int,
	send func(context.Context) error,
) error {
	u := estimate(textTokens(query)+textTokens(texts...)+images*1024, 0)
	_, err := measure(ctx, m, u, func(sub context.Context) (struct{}, error) {
		return struct{}{}, send(sub)
	}, func(struct{}) usage { return u })
	return err
}

type embedder struct {
	embedding.Embedder
	meter
	images embedding.ImageEmbedder
}

// Embedding accounts for each batch the embedding pool submits.
func (s *Service) Embedding(tenant uint64, m *types.Model, c embedding.Embedder) embedding.Embedder {
	if s == nil {
		return c
	}
	images, _ := embedding.AsImageEmbedder(c)
	return &embedder{c, meter{s, describe(tenant, m, "embedding")}, images}
}

func (e *embedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return e.Embedder.Embed(api.WithBatchMeter(ctx, e.batch), text)
}

func (e *embedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	return e.Embedder.BatchEmbed(api.WithBatchMeter(ctx, e.batch), texts)
}

func (e *embedder) BatchEmbedWithPool(
	ctx context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	return e.Embedder.BatchEmbedWithPool(api.WithBatchMeter(ctx, e.batch), e.Embedder, texts)
}

func (e *embedder) AcceptsImages() bool { return e.images != nil }
func (e *embedder) ImageLimits() imageprep.Limits {
	if e.images == nil {
		return imageprep.Limits{}
	}
	return e.images.ImageLimits()
}

func (e *embedder) BatchEmbedImages(ctx context.Context, imgs []embedding.Image) ([][]float32, error) {
	if e.images == nil {
		return nil, embedding.ErrImagesUnsupported
	}
	return e.images.BatchEmbedImages(api.WithBatchMeter(ctx, e.batch), imgs)
}

type ranker struct {
	rerank.Reranker
	meter
	images rerank.ImageReranker
}

// Rerank preserves text and image ranking support.
func (s *Service) Rerank(tenant uint64, m *types.Model, c rerank.Reranker) rerank.Reranker {
	if s == nil {
		return c
	}
	images, _ := rerank.AsImageReranker(c)
	return &ranker{c, meter{s, describe(tenant, m, "rerank")}, images}
}
func (r *ranker) MaxPassageRunes(q string) int { return rerank.MaxPassageRunes(r.Reranker, q) }
func (r *ranker) Rerank(ctx context.Context, q string, docs []string) ([]rerank.RankResult, error) {
	return r.Reranker.Rerank(api.WithBatchMeter(ctx, r.batch), q, docs)
}

func (r *ranker) AcceptsImages() bool { return r.images != nil }
func (r *ranker) ImageLimits() imageprep.Limits {
	if r.images == nil {
		return imageprep.Limits{}
	}
	return r.images.ImageLimits()
}

func (r *ranker) RerankImages(ctx context.Context, q string, imgs []rerank.Image) ([]rerank.RankResult, error) {
	if r.images == nil {
		return nil, rerank.ErrImagesUnsupported
	}
	return r.images.RerankImages(api.WithBatchMeter(ctx, r.batch), q, imgs)
}

type vision struct {
	vlm.VLM
	meter
}

// Vision accounts for image descriptions and OCR.
func (s *Service) Vision(tenant uint64, m *types.Model, c vlm.VLM) vlm.VLM {
	if s == nil {
		return c
	}
	return &vision{c, meter{s, describe(tenant, m, "vlm")}}
}

func (v *vision) Predict(ctx context.Context, imgs [][]byte, prompt string) (string, error) {
	return v.PredictWithOptions(ctx, imgs, prompt, nil)
}

func (v *vision) PredictWithOptions(
	ctx context.Context, imgs [][]byte, prompt string, opts *vlm.PredictOptions,
) (string, error) {
	n := textTokens(prompt) + 1024*len(imgs)
	return measure(ctx, v.meter, estimate(n, vlm.OutputLimit(v.VLM, opts)), func(c context.Context) (string, error) {
		return v.VLM.PredictWithOptions(c, imgs, prompt, opts)
	}, func(out string) usage { return estimate(n, textTokens(out)) })
}

type speech struct {
	asr.ASR
	meter
}

// Speech tracks audio duration and flat fees separately from tokens.
func (s *Service) Speech(tenant uint64, m *types.Model, c asr.ASR) asr.ASR {
	if s == nil {
		return c
	}
	return &speech{c, meter{s, describe(tenant, m, "asr")}}
}

func (s *speech) Transcribe(ctx context.Context, data []byte, name string) (*asr.TranscriptionResult, error) {
	return measure(ctx, s.meter, usage{}, func(c context.Context) (*asr.TranscriptionResult, error) {
		return s.ASR.Transcribe(c, data, name)
	}, func(out *asr.TranscriptionResult) usage {
		if out == nil {
			return usage{}
		}
		seconds := out.Duration
		if seconds <= 0 && len(out.Segments) > 0 {
			seconds = out.Segments[len(out.Segments)-1].End
		}
		if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
			return usage{}
		}
		return usage{audioMS: int64(math.Round(seconds * 1000)), quality: "reported"}
	})
}
