package langfuse

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/stretchr/testify/require"
)

func TestPrivatePayloadNeverExportsModelOrPipelineObservations(t *testing.T) {
	m, exp := newTestManager(t)
	public, parent := m.StartTrace(context.Background(), TraceOptions{Name: "public parent"})
	private := logger.WithPrivatePayload(public)
	contexts := []context.Context{private, logger.CloneContext(private), logger.CloneContextWithoutTrace(private)}
	for _, ctx := range contexts {
		ctx, root := m.StartTrace(ctx, TraceOptions{Name: "private root", Input: "PRIVATE_QUESTION"})
		ctx, span := m.StartSpan(ctx, SpanOptions{Name: "rerank", Input: "PRIVATE_DOCUMENT"})
		_, child := m.StartChildSpan(ctx, SpanOptions{Name: "private child", Input: "PRIVATE_QUERY"})
		_, generation := m.StartGeneration(ctx, GenerationOptions{Name: "chat", Input: "PRIVATE_PROMPT"})
		generation.Finish("PRIVATE_ANSWER", nil, nil)
		child.Finish("PRIVATE_RESULT", nil, nil)
		span.Finish("PRIVATE_RESULT", nil, nil)
		root.Finish("PRIVATE_ANSWER", nil)
	}
	require.Empty(t, exp.GetSpans(), "private work must not export even under an existing public trace")
	parent.Finish("public result", nil)
	require.Len(t, exp.GetSpans(), 1, "public tracing must remain enabled")
	_, generation := m.StartGeneration(context.Background(), GenerationOptions{Name: "public model"})
	generation.Finish("public answer", nil, nil)
	require.Len(t, exp.GetSpans(), 3, "ordinary model generation and its implicit trace remain observable")
}
