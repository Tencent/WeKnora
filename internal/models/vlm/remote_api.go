package vlm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/imageprep"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// defaultTimeout is the fallback HTTP timeout for a single VLM request.
	// Dense scanned-PDF OCR (full-page text + layout extraction) can take well
	// over a minute on slow endpoints, so this is intentionally generous and
	// can be raised further via VLM_HTTP_TIMEOUT_SECONDS.
	defaultTimeout = 180 * time.Second
	// defaultMaxToks is the fallback completion budget for a single VLM
	// request. Reasoning vision models spend part of it on hidden thinking
	// tokens, so a dense scanned page can stop at finish_reason=length; raise
	// it via VLM_MAX_TOKENS.
	defaultMaxToks = 5000
	defaultTemp    = 0.1
)

// vlmHTTPTimeout returns the HTTP client timeout for VLM requests, read from
// the VLM_HTTP_TIMEOUT_SECONDS env var when set (and positive), falling back to
// defaultTimeout otherwise. Shared by all OpenAI-compatible VLM backends.
func vlmHTTPTimeout() time.Duration {
	if v := strings.TrimSpace(os.Getenv("VLM_HTTP_TIMEOUT_SECONDS")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return defaultTimeout
}

// MaxTokens returns the completion budget for a single VLM request, read
// from the VLM_MAX_TOKENS env var when set (and positive), falling back to
// defaultMaxToks otherwise. The budget covers thinking tokens as well, so a
// reasoning vision model can exhaust the default on a dense page and fail OCR
// with finish_reason=length; this makes the cap adjustable without a rebuild.
func MaxTokens() int {
	if v := strings.TrimSpace(os.Getenv("VLM_MAX_TOKENS")); v != "" {
		if tokens, err := strconv.Atoi(v); err == nil && tokens > 0 {
			return tokens
		}
	}
	return defaultMaxToks
}

// RemoteAPIVLM implements VLM on top of the catalog-driven chat client: a
// vision call is a chat call whose user turn carries images, so the vendor
// dialect (max_tokens field, sampling restrictions, protocol) is resolved
// exactly like it is for chat models.
type RemoteAPIVLM struct {
	modelName   string
	modelID     string
	chat        chat.Chat
	temperature float64
}

// NewRemoteAPIVLM creates a remote-API backed VLM instance.
func NewRemoteAPIVLM(config *Config) (*RemoteAPIVLM, error) {
	if err := validateVLMBaseURL(config.BaseURL); err != nil {
		return nil, err
	}

	temp := float64(defaultTemp)
	extra := make(map[string]string, len(config.Extra))
	for k, v := range config.Extra {
		if s, ok := v.(string); ok {
			extra[k] = s
		}
	}
	if raw, ok := extra["temperature"]; ok {
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			temp = f
		}
	}

	client, err := chat.NewRemoteChat(&chat.ChatConfig{
		Source:        types.ModelSourceRemote,
		ModelType:     types.ModelTypeVLLM,
		BaseURL:       config.BaseURL,
		ModelName:     config.ModelName,
		APIKey:        config.APIKey,
		ModelID:       config.ModelID,
		Provider:      config.Provider,
		ExtraConfig:   extra,
		CustomHeaders: config.CustomHeaders,
		AppID:         config.AppID,
		AppSecret:     config.AppSecret,
		Spec:          config.Spec,
	})
	if err != nil {
		return nil, err
	}
	return &RemoteAPIVLM{
		modelName:   config.ModelName,
		modelID:     config.ModelID,
		chat:        client,
		temperature: temp,
	}, nil
}

// OutputLimit resolves the generation cap of a vision request, including
// protocol-specific adjustments for thinking.
func OutputLimit(v VLM, opts *PredictOptions) int {
	for {
		switch client := v.(type) {
		case *concurrencyVLM:
			v = client.inner
		case *langfuseVLM:
			v = client.inner
		case *debugVLM:
			v = client.inner
		case *RemoteAPIVLM:
			if output := chat.OutputLimit(client.chat, client.options(opts)); output > 0 {
				return output
			}
			return MaxTokens()
		default:
			return MaxTokens()
		}
	}
}

func (v *RemoteAPIVLM) options(opts *PredictOptions) *chat.ChatOptions {
	o := &chat.ChatOptions{Temperature: v.temperature, MaxTokens: MaxTokens()}
	if opts != nil {
		o.Thinking = opts.Thinking
	}
	return o
}

// Predict sends images with a text prompt through the chat client.
func (v *RemoteAPIVLM) Predict(ctx context.Context, imgBytesList [][]byte, prompt string) (string, error) {
	return v.PredictWithOptions(ctx, imgBytesList, prompt, nil)
}

// PredictWithOptions sends the same request, carrying a per-call thinking
// switch into the chat client. The switch rides on Options.Thinking, which the
// protocol layer turns into whatever key this vendor uses, so a model that only
// understands chat_template_kwargs still gets that spelling rather than a
// bare enable_thinking the server would ignore.
func (v *RemoteAPIVLM) PredictWithOptions(
	ctx context.Context, imgBytesList [][]byte, prompt string, opts *PredictOptions,
) (string, error) {
	parts := []chat.MessageContentPart{{Type: "text", Text: prompt}}
	totalImageSize := 0
	for _, imgBytes := range imgBytesList {
		if len(imgBytes) == 0 {
			continue
		}
		// A grayscale, palette or CMYK image goes as RGB first: a vision
		// processor that takes three channels fails on anything else (#5528).
		if img, err := imageprep.Prepare(imgBytes, imageprep.Limits{}); err == nil {
			imgBytes = img.Data
		}
		// An image with an extreme aspect ratio (a thin table border or page
		// rule extracted as its own resource) is rejected by the vision
		// preprocessor with "absolute aspect ratio must be smaller than 200"
		// on every retry. Clamp it before sending, and drop one so degenerate
		// that it carries no content (#5530).
		if clamped, err := imageprep.ClampAspectRatio(imgBytes); err != nil {
			if errors.Is(err, imageprep.ErrDegenerateImage) {
				logger.Warnf(ctx, "[VLM] Skipping degenerate image (%d bytes): %v", len(imgBytes), err)
				continue
			}
			logger.Warnf(ctx, "[VLM] Could not clamp image aspect ratio: %v", err)
		} else {
			imgBytes = clamped
		}
		totalImageSize += len(imgBytes)
		dataURI := fmt.Sprintf("data:%s;base64,%s",
			detectImageMIME(imgBytes), base64.StdEncoding.EncodeToString(imgBytes))
		parts = append(parts, chat.MessageContentPart{
			Type: "image_url", ImageURL: &chat.ImageURL{URL: dataURI},
		})
	}
	// A connection probe can supply just a text prompt.
	if len(imgBytesList) > 0 && totalImageSize == 0 {
		return "", &api.RejectedError{Reason: "VLM request requires a non-empty image"}
	}
	logger.Infof(ctx, "[VLM] Calling chat protocol, model=%s, numImages=%d, totalImageSize=%d",
		v.modelName, len(imgBytesList), totalImageSize)

	chatOpts := v.options(opts)
	chatOpts.RequireImageInput = totalImageSize > 0
	ctx, cancel := context.WithTimeout(ctx, vlmHTTPTimeout())
	defer cancel()
	resp, err := v.chat.Chat(ctx, []chat.Message{{Role: "user", MultiContent: parts}}, chatOpts)
	if err != nil {
		return "", fmt.Errorf("VLM request: %w", err)
	}
	content := resp.Content
	if resp.FinishReason == "length" {
		// Non-empty partial output is still incomplete and must not be indexed
		// as successful OCR. Returning an error also marks the model trace failed.
		return "", fmt.Errorf("%w at %d tokens (finish_reason=length)", ErrTruncatedCompletion, chatOpts.MaxTokens)
	}
	if opts != nil && opts.RejectTruncated && resp.FinishReason == types.FinishReasonIncomplete {
		return "", fmt.Errorf("%w (finish_reason=%s)", ErrTruncatedCompletion, resp.FinishReason)
	}
	logger.Infof(ctx, "[VLM] response received, len=%d", len(content))
	return content, nil
}

func (v *RemoteAPIVLM) GetModelName() string { return v.modelName }
func (v *RemoteAPIVLM) GetModelID() string   { return v.modelID }

// detectImageMIME returns the MIME type for the given image bytes.
func detectImageMIME(data []byte) string {
	ct := http.DetectContentType(data)
	if strings.HasPrefix(ct, "image/") {
		return ct
	}
	return "image/png"
}
