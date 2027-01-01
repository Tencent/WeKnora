package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	ollamaapi "github.com/ollama/ollama/api"
	"github.com/stretchr/testify/require"
)

func TestImageOCRRetriesOnlyTheTranscription(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		smart, caption, exhausted bool
	}{
		{name: "caption", caption: true},
		{name: "observation", smart: true, caption: true},
		{name: "OCR only"},
		{name: "observation without caption", smart: true},
		{name: "caption survives exhausted retry", caption: true, exhausted: true},
		{name: "no content still fails the task", exhausted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := &attrsFileService{body: testPNG(t)}
			repo := &vectorChunkRepo{chunks: map[string]*types.Chunk{}}
			recorder := &parentChildRetrieveEngine{}
			tenant := &types.Tenant{ID: 1, RetrieverEngines: types.RetrieverEngines{
				Engines: []types.RetrieverEngineParams{{
					RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.VectorRetrieverType,
				}},
			}}
			svc := &ImageMultimodalService{
				fileSvc:      files,
				chunkService: &vectorChunkService{repo: repo},
				tenantRepo:   &inlineImageTenantRepo{tenant: tenant},
				kbService: &orphanKBService{kb: &types.KnowledgeBase{
					ID: "kb", IndexingStrategy: types.IndexingStrategy{VectorEnabled: true},
				}},
				modelService:   parentChildModelService{embedder: parentChildEmbedder{}},
				retrieveEngine: parentChildRetrieveRegistry{engine: recorder},
			}
			ocrCalls := 0
			model := &attrsFakeVLM{reply: func(prompt string, _ int) (string, error) {
				if prompt != vlmOCRPrompt {
					return "contain.text: block\nDESCRIPTION: A receipt", nil
				}
				ocrCalls++
				if ocrCalls == 1 || tc.exhausted {
					return "", fmt.Errorf("VLM request: %w", &api.HTTPError{StatusCode: 504})
				}
				return "Total: 42", nil
			}}
			tracker := &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}
			out := types.JSONMap{}
			err := svc.processImage(context.Background(), &types.ImageMultimodalPayload{
				ImageURL: "local://test.png", Attempt: 1, TenantID: 1, KnowledgeBaseID: "kb",
				ImagePipelineID:     types.ImagePipelineIDFor(tc.smart),
				ImagePipelineParams: map[string]any{manualCaptionKey: tc.caption, observeCaptionKey: tc.caption},
			}, model, types.VLMConfig{}, tracker, out)

			require.Len(t, files.gets, 1)
			require.Equal(t, 2, ocrCalls)
			wantCalls := 2
			if tc.smart || tc.caption {
				wantCalls++
			}
			require.Len(t, model.calls, wantCalls)
			var chunks []string
			require.Len(t, recorder.indexed, len(repo.chunks))
			for _, row := range recorder.indexed {
				c := repo.chunks[row.ChunkID]
				require.NotNil(t, c)
				require.Equal(t, c.Content, row.Content)
				require.Equal(t, int(types.ChunkStatusIndexed), c.Status)
				chunks = append(chunks, c.ChunkType)
				if c.ChunkType == types.ChunkTypeImageOCR {
					require.Equal(t, "Total: 42", c.Content)
				}
			}
			if tc.exhausted {
				require.Equal(t, "OCR_REQUEST_FAILED", tracker.failed["multimodal.image[0].ocr"])
				if tc.caption {
					require.NoError(t, err)
					require.Equal(t, "partial_failure", out[keyOutcome])
					require.Equal(t, []string{types.ChunkTypeImageCaption}, chunks)
				} else {
					require.ErrorAs(t, err, new(*api.HTTPError))
					require.Equal(t, "failed", out[keyOutcome])
					require.Empty(t, chunks)
				}
				return
			}
			require.NoError(t, err)
			require.Empty(t, tracker.failed)
			require.Equal(t, true, out[keyIndexed])
			require.NotContains(t, out, keyOCRErrorCode)
			require.Equal(t, "done", out[keyOutcome])
			want := []string{types.ChunkTypeImageOCR}
			if tc.caption {
				want = append(want, types.ChunkTypeImageCaption)
			}
			require.ElementsMatch(t, want, chunks)
		})
	}
}

func TestOCRRetryBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		wait time.Duration
	}{
		{"gateway timeout", &api.HTTPError{StatusCode: 504}, 250 * time.Millisecond},
		{"provider timeout", context.DeadlineExceeded, 250 * time.Millisecond},
		{"reset", &api.TransportError{Op: "send request", Err: syscall.ECONNRESET}, 250 * time.Millisecond},
		{"disconnect", fmt.Errorf("read response: %w", io.ErrUnexpectedEOF), 250 * time.Millisecond},
		{"permanent", &api.HTTPError{StatusCode: 400, Body: "timeout 504"}, 0},
		{"auth", &api.HTTPError{StatusCode: 401}, 0},
		{"throttled", &api.HTTPError{StatusCode: 429}, 0},
		{"request timeout", &api.HTTPError{StatusCode: 408}, 250 * time.Millisecond},
		{"local unavailable", fmt.Errorf("ollama: %w", ollamaapi.StatusError{StatusCode: 503}), 250 * time.Millisecond},
		{"local bad model", ollamaapi.StatusError{StatusCode: 400}, 0},
		{"vendor wait", &api.HTTPError{StatusCode: 503, Header: http.Header{"Retry-After": {"1"}}}, time.Second},
		{"long wait", &api.HTTPError{StatusCode: 503, Header: http.Header{"Retry-After": {"60"}}}, 0},
		{"canceled", context.Canceled, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := &attrsFakeVLM{reply: func(string, int) (string, error) { return "", tc.err }}
				r := ocrRunContext(model)
				r.imageInfo.Caption = "A receipt"
				start := time.Now()
				_, err := r.predictOCR(t.Context(), vlmOCRPrompt)
				require.ErrorIs(t, err, tc.err)
				require.Equal(t, tc.wait, time.Since(start))
				if tc.wait > 0 {
					require.Len(t, model.calls, 2)
				} else {
					require.Len(t, model.calls, 1)
				}
			})
		})
	}
}

func TestOCRRetryStopsOnCancellationAndRedelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := &attrsFakeVLM{reply: func(string, int) (string, error) { return "", &api.HTTPError{StatusCode: 504} }}
		r := ocrRunContext(model)
		r.imageInfo.Caption = "A receipt"
		r.payload.PendingOpID, r.payload.ClaimEpoch = 1, 1
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(20*time.Millisecond, cancel)
		_, err := r.predictOCR(ctx, vlmOCRPrompt)
		require.ErrorIs(t, err, context.Canceled)
		require.Len(t, model.calls, 1)
		_, _ = r.predictOCR(types.WithTaskRetryMetadata(t.Context(), 1, 3), vlmOCRPrompt)
		require.Len(t, model.calls, 2)
		r.payload.PriorFailures = 1
		_, _ = r.predictOCR(t.Context(), vlmOCRPrompt)
		require.Len(t, model.calls, 3)
		r.payload.PriorFailures, r.payload.ClaimEpoch = 0, 3
		_, _ = r.predictOCR(t.Context(), vlmOCRPrompt)
		require.Len(t, model.calls, 4, "a reclaimed delivery can have zero recorded failures")
		r.payload.ClaimEpoch = 1
		r.imageInfo.Caption = ""
		r.out[keyCaptionResult] = "failed"
		_, _ = r.predictOCR(t.Context(), vlmOCRPrompt)
		require.Len(t, model.calls, 5, "a failed caption is left to the existing task retry")
	})
}

type slowOCRRetry struct {
	attrsFakeVLM
	attempts int
}

func (m *slowOCRRetry) PredictWithOptions(
	ctx context.Context, _ [][]byte, _ string, _ *vlm.PredictOptions,
) (string, error) {
	m.attempts++
	if m.attempts == 1 {
		return "", &api.HTTPError{StatusCode: 504}
	}
	<-ctx.Done()
	return "", ctx.Err()
}

func TestOCRRetryLeavesTimeForIndexing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, timeout := range []time.Duration{100 * time.Millisecond, 2 * time.Second} {
			model := &slowOCRRetry{}
			r := ocrRunContext(model)
			r.imageInfo.Caption = "A receipt"
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			_, err := r.predictOCR(ctx, vlmOCRPrompt)
			require.NoError(t, ctx.Err())
			if timeout < time.Second {
				require.ErrorAs(t, err, new(*api.HTTPError))
				require.Equal(t, 1, model.attempts)
				require.Zero(t, time.Since(start))
			} else {
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.Equal(t, 2, model.attempts)
				require.Equal(t, time.Second, time.Since(start))
			}
		}
	})
}
