package docparser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// MarkerReader calls the upstream self-hosted marker_server upload API.
// Contract: datalab-to/marker marker/scripts/server.py, /marker/upload.
type MarkerReader struct {
	endpoint string
	timeout  time.Duration
}

// NewMarkerReader creates a self-hosted reader; no local Python/model installation is needed.
func NewMarkerReader(overrides map[string]string) *MarkerReader {
	return &MarkerReader{
		endpoint: strings.TrimRight(strings.TrimSpace(overrides["marker_endpoint"]), "/"),
		timeout:  requestTimeoutFromEnv("WEKNORA_MARKER_TIMEOUT", 1000*time.Second),
	}
}

func (c *MarkerReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.endpoint == "" {
		return nil, fmt.Errorf("marker endpoint is not configured")
	}
	if err := utils.ValidateURLForSSRF(c.endpoint); err != nil {
		return nil, fmt.Errorf("marker endpoint blocked by SSRF policy: %w", err)
	}
	if req == nil || len(req.FileContent) == 0 {
		return nil, fmt.Errorf("marker requires uploaded file content")
	}
	request, err := markerUploadRequest(ctx, c.endpoint, req)
	if err != nil {
		return nil, err
	}
	client := markerHTTPClient(c.timeout)
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("marker upload: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("marker upload returned HTTP %d: %s",
			response.StatusCode, readErrorPreview(response.Body))
	}
	body, err := readCapped(response.Body, maxResultResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("read marker result: %w", err)
	}
	var result struct {
		Success bool              `json:"success"`
		Format  string            `json:"format"`
		Output  string            `json:"output"`
		Error   string            `json:"error"`
		Images  map[string]string `json:"images"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode marker result: %w", err)
	}
	if !result.Success {
		return nil, fmt.Errorf("marker conversion failed: %s", result.Error)
	}
	if result.Format != "markdown" || strings.TrimSpace(result.Output) == "" {
		return nil, fmt.Errorf("marker returned no markdown document")
	}
	markdown := NormalizeHTMLTables(result.Output)
	images, err := markerImages(markdown, result.Images)
	if err != nil {
		return nil, err
	}
	markdown, images = ensureOriginalImageRef(req, markdown, images)
	return &types.ReadResult{MarkdownContent: markdown, ImageRefs: images}, nil
}

func markerHTTPClient(timeout time.Duration) *http.Client {
	client := utils.NewSSRFSafeHTTPClient(utils.SSRFSafeHTTPClientConfig{Timeout: timeout})
	// Uploads must never be redirected to another endpoint or replayed.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func markerUploadRequest(ctx context.Context, endpoint string, req *types.ReadRequest) (*http.Request, error) {
	var framing bytes.Buffer
	writer := multipart.NewWriter(&framing)
	if err := writer.WriteField("output_format", "markdown"); err != nil {
		return nil, err
	}
	if err := writer.WriteField("use_llm", "false"); err != nil {
		return nil, err
	}
	name := filepath.Base(req.FileName)
	if name == "" || name == "." {
		name = "document." + stringOr(strings.TrimPrefix(req.FileType, "."), "pdf")
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", mime.FormatMediaType("form-data",
		map[string]string{"name": "file", "filename": name}))
	header.Set("Content-Type", "application/octet-stream")
	if _, err := writer.CreatePart(header); err != nil {
		return nil, err
	}
	prefixSize := framing.Len()
	if err := writer.Close(); err != nil {
		return nil, err
	}
	// Stream the existing file bytes between the multipart prefix/suffix,
	// without allocating another copy of a potentially large document.
	frame := framing.Bytes()
	body := io.MultiReader(bytes.NewReader(frame[:prefixSize]), bytes.NewReader(req.FileContent),
		bytes.NewReader(frame[prefixSize:]))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/marker/upload", body)
	if err != nil {
		return nil, err
	}
	request.ContentLength = int64(len(frame)) + int64(len(req.FileContent))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request, nil
}

func markerImages(markdown string, encoded map[string]string) ([]types.ImageRef, error) {
	names := make([]string, 0, len(encoded))
	for name := range encoded {
		names = append(names, name)
	}
	sort.Strings(names)
	var refs []types.ImageRef
	var total int
	for _, name := range names {
		matched := mineruImageOriginalRefs(markdown, name)
		if len(matched) == 0 {
			continue
		}
		if base64.StdEncoding.DecodedLen(len(encoded[name])) > maxZipEntryBytes {
			return nil, fmt.Errorf("marker image %q exceeds %d bytes", name, maxZipEntryBytes)
		}
		data, err := base64.StdEncoding.DecodeString(encoded[name])
		if err != nil {
			return nil, fmt.Errorf("decode marker image %q: %w", name, err)
		}
		total += len(data)
		if total > maxZipImagesTotalBytes {
			return nil, fmt.Errorf("marker images exceed %d bytes", maxZipImagesTotalBytes)
		}
		mimeType := mime.TypeByExtension(filepath.Ext(name))
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		for _, original := range matched {
			refs = append(refs, types.ImageRef{
				Filename: name, OriginalRef: original, MimeType: mimeType, ImageData: data,
			})
		}
	}
	return refs, nil
}

// PingMarker checks the upload route without running inference or loading models.
func PingMarker(endpoint string) (bool, string) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint == "" {
		return false, "Marker endpoint is not configured"
	}
	if err := utils.ValidateURLForSSRF(endpoint); err != nil {
		return false, fmt.Sprintf("Marker endpoint blocked by SSRF policy: %v", err)
	}
	response, err := markerHTTPClient(5 * time.Second).Get(endpoint + "/openapi.json")
	if err != nil {
		return false, fmt.Sprintf("Marker service unavailable: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("Marker OpenAPI returned HTTP %d", response.StatusCode)
	}
	body, err := readCapped(response.Body, maxJSONResponseBytes)
	if err != nil {
		return false, fmt.Sprintf("Read Marker OpenAPI: %v", err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(body, &spec); err != nil || len(spec.Paths["/marker/upload"]["post"]) == 0 {
		return false, "Marker server does not expose POST /marker/upload"
	}
	return true, ""
}
