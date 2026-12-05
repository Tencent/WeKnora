package docparser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestMarkerEngineIsRegistered(t *testing.T) {
	engine, ok := lookupEngine("marker")
	require.True(t, ok, "self-hosted Marker must be selectable without a Python DocReader")
	available, reason := engine.CheckAvailable(false, nil)
	require.False(t, available)
	require.NotEmpty(t, reason)
	require.Contains(t, engine.FileTypes(false), "pdf")
}

func TestMarkerMultipartUploadAndImages(t *testing.T) {
	allowLoopbackSSRF(t)
	image := []byte("synthetic image bytes")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/base/marker/upload", r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, r.ParseMultipartForm(1<<20))
		require.Equal(t, "markdown", r.FormValue("output_format"))
		require.Equal(t, "false", r.FormValue("use_llm"))
		file, header, err := r.FormFile("file")
		require.NoError(t, err)
		defer func() { _ = file.Close() }()
		require.Equal(t, "测试.pdf", header.Filename)
		content, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, []byte("synthetic PDF bytes"), content)
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"success": true, "format": "markdown", "output": "# Parsed\n\n![figure](figure.png)",
			"images": map[string]string{
				"figure.png": base64.StdEncoding.EncodeToString(image), "unused.png": "invalid",
			},
		}))
	}))
	defer server.Close()
	reader, err := NewReader(t.Context(), "marker", "pdf", false, ReaderDeps{
		Overrides: map[string]string{"marker_endpoint": server.URL + "/base/"},
	})
	require.NoError(t, err)
	result, err := reader.Read(t.Context(), &types.ReadRequest{
		FileName: "/client/path/测试.pdf", FileType: "pdf", FileContent: []byte("synthetic PDF bytes"),
	})
	require.NoError(t, err)
	require.Contains(t, result.MarkdownContent, "# Parsed")
	require.Len(t, result.ImageRefs, 1)
	require.Equal(t, "figure.png", result.ImageRefs[0].OriginalRef)
	require.Equal(t, "image/png", result.ImageRefs[0].MimeType)
	require.Equal(t, image, result.ImageRefs[0].ImageData)
	require.Empty(t, result.SourceBlocks, "Markdown output does not provide document coordinates")
}

func TestMarkerPreservesAnOriginalImageUpload(t *testing.T) {
	allowLoopbackSSRF(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"format":"markdown","output":"OCR text","images":{}}`)
	}))
	defer server.Close()
	reader := NewMarkerReader(map[string]string{"marker_endpoint": server.URL})
	result, err := reader.Read(t.Context(), &types.ReadRequest{
		FileName: "scan.png", FileType: "png", FileContent: []byte("original bytes"),
	})
	require.NoError(t, err)
	require.Contains(t, result.MarkdownContent, "OCR text")
	require.Len(t, result.ImageRefs, 1)
	require.True(t, result.ImageRefs[0].IsOriginal)
	require.Equal(t, []byte("original bytes"), result.ImageRefs[0].ImageData)
}

func TestMarkerUsesConfiguredRequestTimeout(t *testing.T) {
	t.Setenv("WEKNORA_MARKER_TIMEOUT", "45m")
	require.Equal(t, 45*time.Minute, NewMarkerReader(nil).timeout)
}

func TestMarkerFailureResponses(t *testing.T) {
	allowLoopbackSSRF(t)
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"http", `{"detail":"failure"}`, "HTTP 500", 500},
		{"conversion", `{"success":false,"error":"Document conversion failed."}`, "conversion failed", 200},
		{"format", `{"success":true,"format":"json","output":"{}"}`, "no markdown", 200},
		{"empty", `{"success":true,"format":"markdown","output":" "}`, "no markdown", 200},
		{"json", `{`, "decode marker result", 200},
		{
			"image", `{"success":true,"format":"markdown","output":"![x](x.png)","images":{"x.png":"invalid"}}`,
			"decode marker image", 200,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			reader := NewMarkerReader(map[string]string{"marker_endpoint": server.URL})
			_, err := reader.Read(t.Context(), &types.ReadRequest{FileName: "test.pdf", FileContent: []byte("pdf")})
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestMarkerHealthChecksTheActualUploadRoute(t *testing.T) {
	allowLoopbackSSRF(t)
	for _, tc := range []struct {
		body      string
		available bool
	}{
		{`{"paths":{"/marker/upload":{"post":{"responses":{}}}}}`, true},
		{`{"paths":{"/another/upload":{"post":{}}}}`, false},
		{`{"paths":{"/marker/upload":{"get":{}}}}`, false},
		{`not JSON`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/openapi.json", r.URL.Path)
			require.Equal(t, http.MethodGet, r.Method)
			_, _ = io.WriteString(w, tc.body)
		}))
		available, reason := PingMarker(server.URL)
		server.Close()
		require.Equal(t, tc.available, available)
		if !available {
			require.NotEmpty(t, reason)
		}
	}
}

func TestMarkerTimeoutAndCancellation(t *testing.T) {
	allowLoopbackSSRF(t)
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancellation", true: "timeout"}[timeout], func(t *testing.T) {
			arrived := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				close(arrived)
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer server.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			reader := NewMarkerReader(map[string]string{"marker_endpoint": server.URL})
			if timeout {
				reader.timeout = 30 * time.Millisecond
			} else {
				go func() {
					select {
					case <-arrived:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			_, err := reader.Read(ctx, &types.ReadRequest{FileName: "test.pdf", FileContent: []byte("pdf")})
			if timeout {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}
		})
	}
}

func TestMarkerBlocksPrivateEndpointsAndRedirects(t *testing.T) {
	_, err := NewMarkerReader(map[string]string{"marker_endpoint": "http://192.168.254.254:8000"}).Read(
		t.Context(), &types.ReadRequest{FileContent: []byte("pdf")},
	)
	require.ErrorContains(t, err, "SSRF")
	_, err = NewMarkerReader(nil).Read(t.Context(), nil)
	require.ErrorContains(t, err, "not configured")
	allowLoopbackSSRF(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/replayed") {
			t.Error("upload must not follow redirect")
		}
		w.Header().Set("Location", "/replayed")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err = NewMarkerReader(map[string]string{"marker_endpoint": server.URL}).Read(
		t.Context(), &types.ReadRequest{FileName: "test.pdf", FileContent: []byte("pdf")},
	)
	require.ErrorContains(t, err, "HTTP 307")
}
