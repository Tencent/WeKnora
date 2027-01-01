// Package openaiembeddings implements the embedding shape OpenAI defined and
// every compatible gateway copied: POST {base}/embeddings with {model, input}
// answering {data: [{embedding, index}]}.
//
// The vendors that speak it disagree about everything optional, so nothing
// optional is sent unless api.EmbeddingsSettings says the vendor
// documents it:
//
//   - `dimensions` does not exist on NVIDIA NIM or Volcengine's text endpoint;
//   - `encoding_format` is absent from Zhipu's reference;
//   - the parameter that separates a search query from an indexed document is
//     `input_type` on NIM, `task` on Jina and `taskType` on Gemini, and most
//     vendors have none;
//   - images have no standard place: Jina and SGLang take an object in
//     `input`, vLLM takes a chat conversation in `messages`.
//
// This package contains no vendor names.
package openaiembeddings

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/api"
)

// Config is everything the client needs, already resolved by the api.
type Config struct {
	Endpoint api.Endpoint
	Settings api.EmbeddingsSettings
	// Dimensions is the width the row asked for; it is sent only when the
	// vendor names a field for it.
	Dimensions int
	Retry      api.RetryPolicy
}

// Client talks the OpenAI embedding shape to one endpoint.
type Client struct {
	cfg Config
}

// New builds a client.
func New(cfg Config) *Client { return &Client{cfg: cfg} }

const defaultPath = "/embeddings"

func (c *Client) url() string {
	if c.cfg.Endpoint.URL != "" {
		return c.cfg.Endpoint.Resolve("")
	}
	path := c.cfg.Settings.Path
	if path == "" {
		path = defaultPath
	}
	if strings.HasSuffix(strings.TrimRight(c.cfg.Endpoint.BaseURL, "/"), path) {
		path = ""
	}
	return c.cfg.Endpoint.Resolve(path)
}

type response struct {
	Usage api.EmbeddingUsage `json:"usage"`
	Data  []struct {
		Embedding []float32 `json:"embedding"`
		// Index is a pointer so that an absent field reads as absent rather
		// than as 0. OpenAI, vLLM and TEI send it; some minimal compatible
		// servers answer in order and leave it out, and the pre-catalog
		// client read those positionally. Decoded as a plain int, every
		// element of such a reply would claim slot 0.
		Index *int `json:"index"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// BuildRequestBody is the golden-test entry point: it returns the exact JSON
// object that would be sent.
func (c *Client) BuildRequestBody(texts []string, kind api.EmbedInputType) map[string]any {
	return c.body("input", texts, kind)
}

// BuildImageRequestBody is the golden-test entry point for images. The shape
// has no standard image input; a vendor that extends it names the key of the
// object that carries one, and Jina's reference gives
// {"image": URL or data URI}.
func (c *Client) BuildImageRequestBody(images []api.EmbedImage, kind api.EmbedInputType) map[string]any {
	input := make([]any, 0, len(images))
	for _, img := range images {
		input = append(input, map[string]any{c.cfg.Settings.ImageField: img.DataURI()})
	}
	return c.body("input", input, kind)
}

// BuildImageContentRequestBody is the golden-test entry point for the
// content_objects format: each image is one {"content": [image_url part]}
// object in `input`, so one request carries a batch and answers one vector
// per image.
func (c *Client) BuildImageContentRequestBody(images []api.EmbedImage, kind api.EmbedInputType) map[string]any {
	input := make([]any, 0, len(images))
	for _, img := range images {
		input = append(input, map[string]any{
			"content": []any{map[string]any{
				"type": "image_url", "image_url": map[string]any{"url": img.DataURI()},
			}},
		})
	}
	return c.body("input", input, kind)
}

// BuildImageMessageBody is the golden-test entry point for the messages
// format: one user turn carrying the image, then the configured prompt, as
// in vLLM's multimodal embedding example.
func (c *Client) BuildImageMessageBody(img api.EmbedImage, kind api.EmbedInputType) map[string]any {
	content := []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": img.DataURI()}}}
	if prompt := c.cfg.Settings.ImagePrompt; prompt != "" {
		content = append(content, map[string]any{"type": "text", "text": prompt})
	}
	return c.messageBody(content, kind)
}

// BuildTextMessageBody is the golden-test entry point for a text sent in the
// messages format.
func (c *Client) BuildTextMessageBody(text string, kind api.EmbedInputType) map[string]any {
	return c.messageBody([]any{map[string]any{"type": "text", "text": text}}, kind)
}

func (c *Client) messageBody(content []any, kind api.EmbedInputType) map[string]any {
	return c.body("messages", []any{map[string]any{"role": "user", "content": content}}, kind)
}

func (c *Client) body(key string, input any, kind api.EmbedInputType) map[string]any {
	s := c.cfg.Settings
	body := map[string]any{
		"model": c.cfg.Endpoint.Model,
		key:     input,
	}
	if s.SendEncodingFormat {
		body["encoding_format"] = "float"
	}
	if s.DimensionsField != "" && c.cfg.Dimensions > 0 {
		body[s.DimensionsField] = c.cfg.Dimensions
	}
	if field := s.InputTypeField; field != "" {
		body[field] = s.InputTypeValue(kind)
	}
	if s.TruncateField != "" {
		if s.TruncateValue == "true" || s.TruncateValue == "false" {
			body[s.TruncateField] = s.TruncateValue == "true"
		} else {
			body[s.TruncateField] = s.TruncateValue
		}
	}
	if s.TruncatePromptTokens > 0 && s.AcceptsTruncatePromptTokens {
		body["truncate_prompt_tokens"] = s.TruncatePromptTokens
	}
	for k, v := range s.ExtraBody {
		if _, exists := body[k]; !exists {
			body[k] = v
		}
	}
	return body
}

// Embed vectorizes one batch, in the order it was given.
func (c *Client) Embed(
	ctx context.Context, texts []string, kind api.EmbedInputType,
) ([][]float32, error) {
	if c.cfg.Settings.TextAsMessages {
		return c.postMessages(ctx, len(texts), kind, func(i int) map[string]any {
			return c.BuildTextMessageBody(texts[i], kind)
		})
	}
	return c.post(ctx, c.BuildRequestBody(texts, kind), len(texts))
}

// AcceptsImages reports whether the vendor declares an image format. Without
// one a plain OpenAI-compatible server would read image objects as
// malformed text input.
func (c *Client) AcceptsImages() bool { return c.cfg.Settings.OpenAIImageFormat() != "" }

// EmbedImages vectorizes one batch of images, in the order it was given.
func (c *Client) EmbedImages(
	ctx context.Context, images []api.EmbedImage, kind api.EmbedInputType,
) ([][]float32, error) {
	switch c.cfg.Settings.OpenAIImageFormat() {
	case api.EmbeddingImageObject:
		return c.post(ctx, c.BuildImageRequestBody(images, kind), len(images))
	case api.EmbeddingImageMessages:
		return c.postMessages(ctx, len(images), kind, func(i int) map[string]any {
			return c.BuildImageMessageBody(images[i], kind)
		})
	case api.EmbeddingImageContentObjects:
		return c.post(ctx, c.BuildImageContentRequestBody(images, kind), len(images))
	}
	return nil, fmt.Errorf("this embedding endpoint declares no image input")
}

// postMessages preserves each input's chat template while batching independent
// conversations on servers that support EmbeddingBatchChatRequest:
// https://github.com/vllm-project/vllm/blob/v0.29.0/vllm/entrypoints/pooling/embed/protocol.py
func (c *Client) postMessages(
	ctx context.Context, n int, kind api.EmbedInputType, body func(int) map[string]any,
) ([][]float32, error) {
	if n == 0 {
		return nil, nil
	}
	if c.cfg.Settings.BatchMessages && n > 1 {
		conversations := make([]any, n)
		for i := range n {
			conversations[i] = body(i)["messages"]
		}
		return c.post(ctx, c.body("messages", conversations, kind), n)
	}
	// A single input and older endpoints keep the original flat messages.
	out := make([][]float32, n)
	for i := range n {
		vectors, err := c.post(ctx, body(i), 1)
		if err != nil {
			return nil, err
		}
		out[i] = vectors[0]
	}
	return out, nil
}

func (c *Client) post(ctx context.Context, body map[string]any, want int) ([][]float32, error) {
	var decoded response
	err := c.cfg.Endpoint.PostJSONWithRetry(ctx, c.url(), body, &decoded, c.cfg.Retry, "embedding")
	if err != nil {
		return nil, err
	}
	decoded.Usage.Record(ctx)
	if decoded.Error != nil && decoded.Error.Message != "" {
		return nil, fmt.Errorf("embedding API error: %s", decoded.Error.Message)
	}
	return api.PlaceEmbeddings(want, len(decoded.Data), func(i int) (int, []float32) {
		if decoded.Data[i].Index == nil {
			return i, decoded.Data[i].Embedding
		}
		return *decoded.Data[i].Index, decoded.Data[i].Embedding
	})
}
