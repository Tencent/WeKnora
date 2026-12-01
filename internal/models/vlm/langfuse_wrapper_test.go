package vlm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type tracingTestVLM struct {
	spanID trace.SpanID
	opts   *PredictOptions
	err    error
}

func (m *tracingTestVLM) GetModelName() string { return "test-model" }
func (m *tracingTestVLM) GetModelID() string   { return "test-id" }
func (m *tracingTestVLM) Predict(ctx context.Context, images [][]byte, prompt string) (string, error) {
	return m.PredictWithOptions(ctx, images, prompt, nil)
}

func (m *tracingTestVLM) PredictWithOptions(
	ctx context.Context, _ [][]byte, _ string, opts *PredictOptions,
) (string, error) {
	m.spanID = trace.SpanContextFromContext(ctx).SpanID()
	m.opts = opts
	return "caption text", m.err
}

func recordVLMSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	manager, err := langfuse.Init(langfuse.Config{
		Enabled: true, Host: server.URL, PublicKey: "test", SecretKey: "test",
		SampleRate: 1, FlushAt: 10, QueueSize: 100, FlushInterval: time.Hour, RequestTimeout: time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, manager.Shutdown(context.Background()))
		_, err := langfuse.Init(langfuse.Config{})
		require.NoError(t, err)
	})
	_, parent := manager.Tracer().Start(context.Background(), "fixture")
	provider := parent.TracerProvider().(*sdktrace.TracerProvider)
	recorder := tracetest.NewSpanRecorder()
	provider.RegisterSpanProcessor(recorder)
	parent.End()
	return recorder
}

func TestVLMLangfuseRecordsBothPredictionMethods(t *testing.T) {
	recorder := recordVLMSpans(t)

	on := true
	for _, opts := range []*PredictOptions{nil, {Thinking: &on}} {
		for _, failure := range []error{nil, errors.New("model unavailable")} {
			inner := &tracingTestVLM{err: failure}
			wrapped, err := wrapVLMLangfuse(inner, nil)
			require.NoError(t, err)
			wrapped, err = wrapVLMConcurrency(wrapped, 0, nil)
			require.NoError(t, err)
			var result string
			if opts == nil {
				result, err = wrapped.Predict(context.Background(), nil, "describe this image")
			} else {
				result, err = wrapped.PredictWithOptions(context.Background(), nil, "describe this image", opts)
			}
			require.Equal(t, failure, err)
			require.Equal(t, "caption text", result)
			require.Same(t, opts, inner.opts)
			require.True(t, inner.spanID.IsValid(), "the model call must receive the generation context")
			var generation sdktrace.ReadOnlySpan
			for _, span := range recorder.Ended() {
				if span.SpanContext().SpanID() == inner.spanID {
					generation = span
				}
			}
			require.NotNil(t, generation, "the generation must end on both success and error")
			require.Equal(t, "vlm.predict", generation.Name())
			attrs := map[string]string{}
			for _, attr := range generation.Attributes() {
				attrs[string(attr.Key)] = attr.Value.AsString()
			}
			require.Equal(t, "generation", attrs["langfuse.observation.type"])
			require.Contains(t, attrs["langfuse.observation.usage_details"], "input")
			if failure != nil {
				require.Equal(t, codes.Error, generation.Status().Code)
			}
		}
	}
}

func TestRemoteVLMLangfuseUsage(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	recorder := recordVLMSpans(t)
	const reported = `"usage":{"prompt_tokens":1000,"completion_tokens":50,"total_tokens":1050,
 "prompt_tokens_details":{"cached_tokens":800,"cache_write_tokens":100}},`
	const wantReported = `{"input":1000,"output":50,"total":1050,
 "cache_read_input_tokens":800,"cache_creation_input_tokens":100,
 "cache_miss_input_tokens":200,"unit":"TOKENS"}`
	for _, tc := range []struct {
		name, usage, finish, wantUsage string
		debug                          bool
	}{
		{"reported", reported, "stop", wantReported, false},
		{"truncated with debug", reported, "length", wantReported, true},
		{"omitted", "", "stop", `{"input":3,"output":3,"total":6,"unit":"TOKENS"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{%s"choices":[{"message":{"role":"assistant","content":"caption text"},
 "finish_reason":%q}]}`, tc.usage, tc.finish)
			}))
			defer server.Close()
			remote, err := NewRemoteAPIVLM(&Config{
				Provider: "openai", BaseURL: server.URL, ModelName: "gpt-5-nano", APIKey: "test",
			})
			require.NoError(t, err)
			var model VLM = remote
			if tc.debug {
				model = &debugVLM{inner: model}
			}
			wrapped, err := wrapVLMLangfuse(model, nil)
			require.NoError(t, err)
			before := len(recorder.Ended())
			result, err := wrapped.Predict(t.Context(), [][]byte{testPNG}, "describe")
			if tc.finish == "length" {
				require.ErrorIs(t, err, ErrTruncatedCompletion)
				require.Empty(t, result)
			} else {
				require.NoError(t, err)
				require.Equal(t, "caption text", result)
			}
			var usages []string
			for _, span := range recorder.Ended()[before:] {
				if span.Name() == "vlm.predict" {
					for _, a := range span.Attributes() {
						if a.Key == "langfuse.observation.usage_details" {
							usages = append(usages, a.Value.AsString())
						}
					}
				}
			}
			require.Len(t, usages, 1)
			require.JSONEq(t, tc.wantUsage, usages[0])
		})
	}
}
