package docparser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg" // decode the documented JPEG input
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
)

const unlimitedOCREngineName = "unlimited_ocr"

func init() { RegisterEngine(&unlimitedOCREngine{}) }

type unlimitedOCREngine struct{}

func (*unlimitedOCREngine) Name() string { return unlimitedOCREngineName }
func (*unlimitedOCREngine) Description() string {
	return "Unlimited-OCR 2 single-page PNG/JPEG parsing through self-hosted SGLang"
}
func (*unlimitedOCREngine) FileTypes(bool) []string { return []string{"png", "jpg", "jpeg"} }
func (*unlimitedOCREngine) SupportsStandaloneImageParsing(fileType string) bool {
	fileType = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(fileType)), ".")
	return fileType == "png" || fileType == "jpg" || fileType == "jpeg"
}

func (*unlimitedOCREngine) CheckAvailable(_ bool, overrides map[string]string) (bool, string) {
	return NewUnlimitedOCRReader(overrides).checkAvailable()
}

func (*unlimitedOCREngine) NewReader(_ context.Context, deps ReaderDeps) (interfaces.DocReader, error) {
	return NewUnlimitedOCRReader(deps.Overrides), nil
}

// UnlimitedOCRReader implements the image request documented by baidu/Unlimited-OCR/infer.py.
// PDF rendering, multi-page merging and model installation are deliberately outside this reader.
type UnlimitedOCRReader struct {
	endpoint  string
	model     string
	timeout   time.Duration
	maxTokens int
}

// NewUnlimitedOCRReader creates a reader without a local model/Python dependency.
func NewUnlimitedOCRReader(overrides map[string]string) *UnlimitedOCRReader {
	maxTokens, err := strconv.Atoi(strings.TrimSpace(os.Getenv("WEKNORA_UNLIMITED_OCR_MAX_TOKENS")))
	if err != nil || maxTokens <= 0 {
		maxTokens = 8000
	}
	endpoint := strings.TrimRight(strings.TrimSpace(overrides["unlimited_ocr_endpoint"]), "/")
	return &UnlimitedOCRReader{
		endpoint:  strings.TrimSuffix(endpoint, "/v1"),
		model:     stringOr(overrides["unlimited_ocr_model"], "Unlimited-OCR-2"),
		timeout:   requestTimeoutFromEnv("WEKNORA_UNLIMITED_OCR_TIMEOUT", 1000*time.Second),
		maxTokens: maxTokens,
	}
}

func (c *UnlimitedOCRReader) validateEndpoint() error {
	u, err := url.Parse(c.endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("unlimited OCR requires an HTTP(S) base URL without credentials, query or fragment")
	}
	return utils.ValidateURLForSSRF(c.endpoint)
}

func unlimitedOCRHTTPClient(timeout time.Duration) *http.Client {
	client := utils.NewSSRFSafeHTTPClient(utils.SSRFSafeHTTPClientConfig{Timeout: timeout})
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func (c *UnlimitedOCRReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req == nil || len(req.FileContent) == 0 || req.URL != "" {
		return nil, fmt.Errorf("unlimited OCR requires one uploaded PNG/JPEG image")
	}
	fileType := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.FileType), "."))
	if fileType != "" && fileType != "png" && fileType != "jpg" && fileType != "jpeg" {
		return nil, fmt.Errorf("unlimited OCR does not support this file type")
	}
	if len(req.FileContent) > maxRemoteImageSize {
		return nil, fmt.Errorf("unlimited OCR image exceeds %d bytes", maxRemoteImageSize)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(req.FileContent))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("unlimited OCR supports valid PNG/JPEG images only")
	}
	if uint64(cfg.Width) > maxInlineImagePixels/uint64(cfg.Height) {
		return nil, fmt.Errorf("unlimited OCR image exceeds the decoded-pixel budget")
	}
	source, _, err := image.Decode(bytes.NewReader(req.FileContent))
	if err != nil {
		return nil, fmt.Errorf("unlimited OCR input image cannot be decoded")
	}
	if err := c.validateEndpoint(); err != nil {
		return nil, fmt.Errorf("unlimited OCR endpoint: %w", err)
	}
	mimeType := "image/" + format
	payload := map[string]any{
		"model": c.model, "temperature": 0, "max_tokens": c.maxTokens,
		"skip_special_tokens": false, "images_config": map[string]bool{"crop_mode": true},
		"messages": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "image_url", "image_url": map[string]string{
				"url": "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(req.FileContent),
			}},
			map[string]string{"type": "text", "text": "<PAGE><image>Multi page parsing."},
		}}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, c.endpoint+"/v1/chat/completions", bytes.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := unlimitedOCRHTTPClient(c.timeout).Do(request)
	if err != nil {
		return nil, fmt.Errorf("unlimited OCR request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unlimited OCR returned HTTP %d", response.StatusCode)
	}
	resultBody, err := readCapped(response.Body, maxJSONResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("read unlimited OCR result: %w", err)
	}
	var result struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(resultBody, &result); err != nil {
		return nil, fmt.Errorf("invalid unlimited OCR response JSON")
	}
	if len(result.Choices) != 1 || result.Choices[0].FinishReason != "stop" {
		return nil, fmt.Errorf("unlimited OCR did not return one complete result")
	}
	markdown, images, err := unlimitedOCRLayout(result.Choices[0].Message.Content, source)
	if err != nil {
		return nil, err
	}
	// Detection controls routing support; keep an original reference even if a
	// direct caller omitted FileType (the normal upload path already sets it).
	copyReq := *req
	copyReq.FileType = format
	markdown, images = ensureOriginalImageRef(&copyReq, markdown, images)
	return &types.ReadResult{MarkdownContent: NormalizeHTMLTables(markdown), ImageRefs: images}, nil
}

func (c *UnlimitedOCRReader) checkAvailable() (bool, string) {
	if err := c.validateEndpoint(); err != nil {
		return false, err.Error()
	}
	response, err := unlimitedOCRHTTPClient(5 * time.Second).Get(c.endpoint + "/v1/models")
	if err != nil {
		return false, "Unlimited-OCR model server is unavailable"
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("Unlimited-OCR model list returned HTTP %d", response.StatusCode)
	}
	body, err := readCapped(response.Body, maxJSONResponseBytes)
	if err != nil {
		return false, "Cannot read Unlimited-OCR model list"
	}
	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &result) == nil {
		for _, model := range result.Data {
			if model.ID == c.model {
				return true, ""
			}
		}
	}
	return false, "Configured Unlimited-OCR model is not listed by the server"
}
