package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

type timeoutNetErr struct{}

func (timeoutNetErr) Error() string   { return "dial tcp 10.0.0.1:443: i/o timeout" }
func (timeoutNetErr) Timeout() bool   { return true }
func (timeoutNetErr) Temporary() bool { return true }

var _ net.Error = timeoutNetErr{}

func TestProcessImageRetriesCaptionEmptyChoicesEndToEnd(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")

	var captionCalls, ocrCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(body), "OCR assistant") {
			ocrCalls.Add(1)
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"架构图文字"},"finish_reason":"stop"}]}`)
			return
		}
		if captionCalls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"id":"cap-empty-1","choices":[]}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"系统总体架构图"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(server.Close)

	model, err := vlm.NewRemoteAPIVLM(&vlm.Config{
		ModelName: "vision-fixture",
		ModelID:   "vision-fixture",
		BaseURL:   server.URL,
		APIKey:    "test-key",
	})
	require.NoError(t, err)

	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	tracker := &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}
	out := types.JSONMap{}

	err = svc.processImage(context.Background(), &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		Attempt:         1,
		ImagePipelineParams: map[string]any{
			manualCaptionKey: true,
			manualOCRKey:     true,
		},
	}, model, types.VLMConfig{}, tracker, out)
	require.NoError(t, err)
	require.EqualValues(t, 2, captionCalls.Load())
	require.EqualValues(t, 1, ocrCalls.Load())
	require.Equal(t, "done", out[keyCaptionResult])
	require.Equal(t, outcomeDone, out[keyOutcome])
	require.NotContains(t, tracker.failed, "multimodal.image[0].caption")
	require.Len(t, repo.created, 2)
}

func TestProcessImageCaptionPersistentFailureMarksPartialFailure(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")

	var captionCalls, ocrCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(body), "OCR assistant") {
			ocrCalls.Add(1)
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"可检索 OCR 文本"},"finish_reason":"stop"}]}`)
			return
		}
		captionCalls.Add(1)
		_, _ = io.WriteString(w, `{"id":"cap-empty","choices":[]}`)
	}))
	t.Cleanup(server.Close)

	model, err := vlm.NewRemoteAPIVLM(&vlm.Config{
		ModelName: "vision-fixture",
		ModelID:   "vision-fixture",
		BaseURL:   server.URL,
		APIKey:    "test-key",
	})
	require.NoError(t, err)

	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	tracker := &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}
	out := types.JSONMap{}

	err = svc.processImage(context.Background(), &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		Attempt:         1,
		ImagePipelineParams: map[string]any{
			manualCaptionKey: true,
			manualOCRKey:     true,
		},
	}, model, types.VLMConfig{}, tracker, out)
	require.NoError(t, err, "OCR chunk succeeded and must not be duplicated by task retry")
	require.EqualValues(t, 2, captionCalls.Load())
	require.EqualValues(t, 1, ocrCalls.Load())
	require.Equal(t, "failed", out[keyCaptionResult])
	require.Contains(t, out[keyCaptionError], `"id":"cap-empty"`)
	require.Equal(t, "CAPTION_FAILED", tracker.failed["multimodal.image[0].caption"])
	require.Equal(t, outcomePartialFailure, out[keyOutcome])
	require.Len(t, repo.created, 1)
	require.Equal(t, types.ChunkTypeImageOCR, repo.created[0].ChunkType)
}

func TestProcessImageObservationRetriesTransientFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var obsCalls int
		repo := &attrsChunkRepo{}
		svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
		fake := &attrsFakeVLM{reply: func(prompt string, _ int) (string, error) {
			if strings.Contains(prompt, "OCR assistant") {
				return "OCR-RESULT", nil
			}
			obsCalls++
			if obsCalls == 1 {
				return "", &api.HTTPError{StatusCode: http.StatusServiceUnavailable, Body: "busy"}
			}
			return "contain.text: block\ncontain.data_visual: false\nDESCRIPTION: A schematic diagram.", nil
		}}

		out := runProcessImage(t, svc, &types.ImageMultimodalPayload{
			TenantID:            1,
			KnowledgeID:         "k-1",
			KnowledgeBaseID:     "kb-1",
			ImageURL:            "local://img/0.png",
			ChunkID:             "chunk-a",
			ImageAttrsEnabled:   true,
			ImageActions:        types.DefaultImageActions(),
			ImagePipelineParams: map[string]any{observeCaptionKey: true},
		}, fake)
		require.Equal(t, 2, obsCalls)
		require.Equal(t, outcomeDone, out[keyOutcome])
		require.Len(t, repo.created, 2)
		var infos []types.ImageInfo
		require.NoError(t, json.Unmarshal([]byte(repo.created[0].ImageInfo), &infos))
		require.Equal(t, "A schematic diagram.", infos[0].Caption)
	})
}

func TestPredictCaptionRetryPoliciesAndGuards(t *testing.T) {
	t.Run("retries transient errors once", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"empty response", fmt.Errorf("VLM request: %w: {}", api.ErrEmptyResponse)},
			{"http 408", &api.HTTPError{StatusCode: http.StatusRequestTimeout}},
			{"http 503 with short retry-after", &api.HTTPError{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Retry-After": []string{"1"}},
			}},
			{"ollama 502", ollamaapi.StatusError{StatusCode: http.StatusBadGateway}},
			{"unexpected EOF", &api.TransportError{Op: "read response", Err: io.ErrUnexpectedEOF}},
			{"connection reset", &api.TransportError{Op: "send request", Err: syscall.ECONNRESET}},
			{"network timeout", &api.TransportError{Op: "send request", Err: timeoutNetErr{}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var calls int
					r := ocrRunContext(&attrsFakeVLM{reply: func(string, int) (string, error) {
						calls++
						if calls == 1 {
							return "", tc.err
						}
						return "recovered caption", nil
					}})
					got, err := r.predictCaption(context.Background(), "describe", "image_caption")
					require.NoError(t, err)
					require.Equal(t, "recovered caption", got)
					require.Equal(t, 2, calls)
				})
			})
		}
	})

	t.Run("does not retry permanent, throttled, or long Retry-After errors", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"http 401", &api.HTTPError{StatusCode: http.StatusUnauthorized}},
			{"http 400", &api.HTTPError{StatusCode: http.StatusBadRequest}},
			{"http 429", &api.HTTPError{StatusCode: http.StatusTooManyRequests}},
			{"long retry-after", &api.HTTPError{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Retry-After": []string{"10"}},
			}},
			{"truncated completion", fmt.Errorf("VLM request: %w", vlm.ErrTruncatedCompletion)},
			{"generic error", errors.New("unexpected format")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var calls int
				r := ocrRunContext(&attrsFakeVLM{reply: func(string, int) (string, error) {
					calls++
					return "", tc.err
				}})
				_, err := r.predictCaption(context.Background(), "describe", "image_caption")
				require.Error(t, err)
				require.Equal(t, 1, calls)
			})
		}
	})

	t.Run("skips inline retry on redeliveries", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			ctx     context.Context
			payload types.ImageMultimodalPayload
		}{
			{
				"prior failure",
				context.Background(),
				types.ImageMultimodalPayload{PriorFailures: 1},
			},
			{
				"reclaimed epoch",
				context.Background(),
				types.ImageMultimodalPayload{PendingOpID: 9, ClaimEpoch: 2},
			},
			{
				"task retry metadata",
				types.WithTaskRetryMetadata(context.Background(), 1, 3),
				types.ImageMultimodalPayload{},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls int
				r := ocrRunContext(&attrsFakeVLM{reply: func(string, int) (string, error) {
					calls++
					return "", api.ErrEmptyResponse
				}})
				r.payload = &tc.payload
				_, err := r.predictCaption(tc.ctx, "describe", "image_caption")
				require.ErrorIs(t, err, api.ErrEmptyResponse)
				require.Equal(t, 1, calls)
			})
		}
	})

	t.Run("skips retry when deadline leaves no headroom and honors cancellation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls int
			r := ocrRunContext(&attrsFakeVLM{reply: func(string, int) (string, error) {
				calls++
				return "", api.ErrEmptyResponse
			}})
			tightCtx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
			defer cancel()
			_, err := r.predictCaption(tightCtx, "describe", "image_caption")
			require.ErrorIs(t, err, api.ErrEmptyResponse)
			require.Equal(t, 1, calls)
		})

		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			var calls int
			r := ocrRunContext(&attrsFakeVLM{reply: func(string, int) (string, error) {
				calls++
				go func() {
					time.Sleep(50 * time.Millisecond)
					cancel()
				}()
				return "", api.ErrEmptyResponse
			}})
			_, err := r.predictCaption(ctx, "describe", "image_caption")
			require.ErrorIs(t, err, context.Canceled)
			require.Equal(t, 1, calls)
		})
	})
}

func TestProcessImageOCRAndObservationSymmetricRetryAndPartialFailure(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")

	t.Run("retries OCR empty choices when caption succeeded", func(t *testing.T) {
		var captionCalls, ocrCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(body), "OCR assistant") {
				if ocrCalls.Add(1) == 1 {
					_, _ = io.WriteString(w, `{"id":"ocr-empty","choices":[]}`)
					return
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"恢复的 OCR 文本"},"finish_reason":"stop"}]}`)
				return
			}
			captionCalls.Add(1)
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"界面截图"},"finish_reason":"stop"}]}`)
		}))
		t.Cleanup(server.Close)

		model, err := vlm.NewRemoteAPIVLM(&vlm.Config{
			ModelName: "vision-fixture", ModelID: "vision-fixture", BaseURL: server.URL, APIKey: "k",
		})
		require.NoError(t, err)

		repo := &attrsChunkRepo{}
		svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
		out := types.JSONMap{}
		err = svc.processImage(context.Background(), &types.ImageMultimodalPayload{
			TenantID: 1, KnowledgeID: "k-1", KnowledgeBaseID: "kb-1",
			ImageURL: "local://img/0.png", ChunkID: "chunk-a", Attempt: 1,
			ImagePipelineParams: map[string]any{manualCaptionKey: true, manualOCRKey: true},
		}, model, types.VLMConfig{}, noopSpanTracker{}, out)
		require.NoError(t, err)
		require.EqualValues(t, 1, captionCalls.Load())
		require.EqualValues(t, 2, ocrCalls.Load())
		require.Equal(t, outcomeDone, out[keyOutcome])
		require.Len(t, repo.created, 2)
	})

	t.Run("SmartOCR persistent observation failure with OCR success marks partial_failure", func(t *testing.T) {
		var obsCalls, ocrCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(body), "OCR assistant") {
				ocrCalls.Add(1)
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"表格正文"},"finish_reason":"stop"}]}`)
				return
			}
			obsCalls.Add(1)
			_, _ = io.WriteString(w, `{"code":503,"msg":"服务繁忙"}`)
		}))
		t.Cleanup(server.Close)

		model, err := vlm.NewRemoteAPIVLM(&vlm.Config{
			ModelName: "vision-fixture", ModelID: "vision-fixture", BaseURL: server.URL, APIKey: "k",
		})
		require.NoError(t, err)

		repo := &attrsChunkRepo{}
		svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
		tracker := &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}
		out := types.JSONMap{}
		err = svc.processImage(context.Background(), &types.ImageMultimodalPayload{
			TenantID: 1, KnowledgeID: "k-1", KnowledgeBaseID: "kb-1",
			ImageURL: "local://img/0.png", ChunkID: "chunk-a", Attempt: 1,
			ImageAttrsEnabled:   true,
			ImageActions:        types.DefaultImageActions(),
			ImagePipelineParams: map[string]any{observeCaptionKey: true},
		}, model, types.VLMConfig{}, tracker, out)
		require.NoError(t, err)
		require.EqualValues(t, 2, obsCalls.Load())
		require.EqualValues(t, 1, ocrCalls.Load())
		require.Equal(t, "OBSERVATION_FAILED", tracker.failed["multimodal.image[0].observe_caption"])
		require.Equal(t, outcomePartialFailure, out[keyOutcome])
		require.Len(t, repo.created, 1)
	})

	t.Run("gateway 401/403 auth are permanent while gateway 403 throttling and 503 stay retryable", func(t *testing.T) {
		require.True(t, isPermanentVLMFailure(&api.GatewayError{HTTPStatus: 401, Message: "invalid key"}))
		require.True(t, isPermanentVLMFailure(&api.GatewayError{HTTPStatus: 403, Message: "permission denied"}))
		require.False(t, isPermanentVLMFailure(&api.GatewayError{HTTPStatus: 403, Message: "调用频率（qpm）超限"}))
		require.False(t, isPermanentVLMFailure(&api.GatewayError{HTTPStatus: 503, Message: "busy"}))
		require.False(t, isPermanentVLMFailure(api.ErrEmptyResponse))
	})
}
