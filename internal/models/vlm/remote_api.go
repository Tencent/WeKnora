package vlm

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// defaultTimeout is the fallback HTTP timeout for a single VLM request.
	// Dense scanned-PDF OCR (full-page text + layout extraction) can take well
	// over a minute on slow endpoints, so this is intentionally generous and
	// can be raised further via VLM_HTTP_TIMEOUT_SECONDS.
	defaultTimeout = 180 * time.Second
	defaultMaxToks = 5000
	// One bounded full retry for dense background extraction; partial text is
	// discarded. Ordinary interactive VLM requests keep their existing budget.
	extractionMaxToks = 20000
	defaultTemp       = 0.1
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

// RequestTimeout returns the configured VLM request budget. Callers can share
// this finite budget without silently shortening the provider's own timeout.
func RequestTimeout() time.Duration { return vlmHTTPTimeout() }

// RemoteAPIVLM implements VLM on top of the catalog-driven chat client: a
// vision call is a chat call whose user turn carries images, so the vendor
// dialect (max_tokens field, sampling restrictions, protocol) is resolved
// exactly like it is for chat models.
type RemoteAPIVLM struct {
	modelName     string
	modelID       string
	chat          chat.Chat
	temperature   float64
	structuredOCR bool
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

	chatConfig := &chat.ChatConfig{
		Source:        types.ModelSourceRemote,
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
	}
	resolved, err := chat.Resolve(chatConfig)
	if err != nil {
		return nil, err
	}
	client, err := chat.NewRemoteChat(chatConfig)
	if err != nil {
		return nil, err
	}
	return &RemoteAPIVLM{
		modelName:     config.ModelName,
		modelID:       config.ModelID,
		chat:          client,
		temperature:   temp,
		structuredOCR: resolved.API == api.APIOpenAICompletions && resolved.OpenAICompletions.SupportsResponseFormat,
	}, nil
}

// Predict sends images with a text prompt through the chat client.
func (v *RemoteAPIVLM) Predict(ctx context.Context, imgBytesList [][]byte, prompt string) (string, error) {
	structured := false
	parts := []chat.MessageContentPart{{Type: "text", Text: prompt}}
	totalImageSize := 0
	for _, imgBytes := range imgBytesList {
		if len(imgBytes) == 0 {
			continue
		}
		totalImageSize += len(imgBytes)
		dataURI := fmt.Sprintf("data:%s;base64,%s",
			detectImageMIME(imgBytes), base64.StdEncoding.EncodeToString(imgBytes))
		parts = append(parts, chat.MessageContentPart{
			Type: "image_url", ImageURL: &chat.ImageURL{URL: dataURI, Detail: "auto"},
		})
	}
	logger.Infof(ctx, "[VLM] Calling chat protocol, model=%s, numImages=%d, totalImageSize=%d",
		v.modelName, len(imgBytesList), totalImageSize)

	ctx, cancel := context.WithTimeout(ctx, vlmHTTPTimeout())
	defer cancel()
	opts := &chat.ChatOptions{
		Temperature: v.temperature,
		MaxTokens:   defaultMaxToks,
	}
	extraction := feishusafety.Scoped(ctx)
	if extraction {
		// Background extraction needs visible OCR/caption output. The initial
		// request keeps the ordinary budget; the catalog maps this switch to each vendor's
		// supported dialect; no shared model or online chat setting changes.
		thinking := false
		opts.Thinking = &thinking
	}
	resp, err := v.chat.Chat(ctx, []chat.Message{{Role: "user", MultiContent: parts}}, opts)
	if err != nil {
		return "", fmt.Errorf("VLM request: %w", err)
	}
	if extraction && resp.FinishReason == "length" {
		logger.Warnf(ctx, "[VLM] Extraction reached %d tokens; retrying once with budget=%d",
			defaultMaxToks, extractionMaxToks)
		retry := *opts
		retry.MaxTokens = extractionMaxToks
		if v.structuredOCR && isOCRExtraction(ctx) {
			// A complete structured transcription can stop terminal-history
			// continuation loops. Keep successful ordinary OCR unchanged, and
			// discard the entire truncated first attempt before this retry.
			structured = true
			retry.Format = structuredOCRSchema
			// Very low sampling can repeat terminal prompts indefinitely. A
			// complete retry must escape that loop instead of extending it.
			retry.Temperature = max(retry.Temperature, 1.0)
			parts[0].Text = structuredOCRPrompt
		}
		resp, err = v.chat.Chat(ctx, []chat.Message{{Role: "user", MultiContent: parts}}, &retry)
		if err != nil {
			return "", fmt.Errorf("VLM extraction retry: %w", err)
		}
		opts = &retry
	}
	content := resp.Content
	if resp.FinishReason == "length" && (extraction || isOCRExtraction(ctx) || strings.TrimSpace(content) == "") {
		// Reasoning may exhaust the budget before visible output. Partial OCR
		// must also fail scoped extraction instead of becoming a published
		// image child. Explicit OCR outside Feishu also rejects incomplete text,
		// without entering the scoped retry above. Other caption behavior stays.
		return "", fmt.Errorf(
			"%w at %d tokens "+
				"(finish_reason=length, visible_bytes=%d, reasoning_bytes=%d, completion_tokens=%d)",
			ErrTruncatedCompletion, opts.MaxTokens, len(content),
			len(resp.ReasoningContent), resp.Usage.CompletionTokens,
		)
	}
	logger.Infof(ctx, "[VLM] response received, len=%d", len(content))
	if structured {
		if resp.FinishReason != "stop" {
			return "", fmt.Errorf("structured OCR did not complete (finish_reason=%s)", resp.FinishReason)
		}
		return decodeStructuredOCR(content)
	}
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
