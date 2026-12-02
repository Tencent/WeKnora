package docparser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestUnlimitedOCREngineIsRegistered(t *testing.T) {
	engine, ok := lookupEngine("unlimited_ocr")
	require.True(t, ok, "Unlimited-OCR 2 image parsing must have a selectable engine")
	require.Equal(t, []string{"png", "jpg", "jpeg"}, engine.FileTypes(false))
	available, reason := engine.CheckAvailable(false, nil)
	require.False(t, available)
	require.NotEmpty(t, reason)
}

func unlimitedOCRInput(t *testing.T, format string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			value := color.RGBA{R: 255, A: 255}
			if x >= 100 {
				value = color.RGBA{B: 255, A: 255}
			}
			img.Set(x, y, value)
		}
	}
	var data bytes.Buffer
	if format == "jpeg" {
		require.NoError(t, jpeg.Encode(&data, img, nil))
	} else {
		require.NoError(t, png.Encode(&data, img))
	}
	return data.Bytes()
}

const unlimitedOCRSample = `<PAGE><BLOCK>title<LEVEL2>[0,0,500,100]<FORK>Heading` +
	`<BLOCK>text[0,100,500,200]<FORK>Body text.` +
	`<BLOCK>table[0,200,500,300]<FORK><table><tr><th>A</th></tr><tr><td>B</td></tr></table>` +
	`<BLOCK>image[500,0,1000,1000]<FORK>[image]`

func TestUnlimitedOCRRequestLayoutAndOriginalImage(t *testing.T) {
	allowLoopbackSSRF(t)
	t.Setenv("WEKNORA_UNLIMITED_OCR_MAX_TOKENS", "12000")
	for _, format := range []string{"png", "jpeg"} {
		t.Run(format, func(t *testing.T) {
			input := unlimitedOCRInput(t, format)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/v1/chat/completions", r.URL.Path)
				require.Equal(t, http.MethodPost, r.Method)
				var body struct {
					Model             string `json:"model"`
					MaxTokens         int    `json:"max_tokens"`
					SkipSpecialTokens *bool  `json:"skip_special_tokens"`
					ImagesConfig      struct {
						CropMode *bool `json:"crop_mode"`
					} `json:"images_config"`
					Messages []struct {
						Content []json.RawMessage `json:"content"`
					} `json:"messages"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				require.Equal(t, "custom-uocr", body.Model)
				require.Equal(t, 12000, body.MaxTokens)
				require.NotNil(t, body.SkipSpecialTokens)
				require.False(t, *body.SkipSpecialTokens)
				require.NotNil(t, body.ImagesConfig.CropMode)
				require.True(t, *body.ImagesConfig.CropMode)
				require.Len(t, body.Messages, 1)
				require.Len(t, body.Messages[0].Content, 2)
				var media struct {
					ImageURL struct {
						URL string `json:"url"`
					} `json:"image_url"`
				}
				require.NoError(t, json.Unmarshal(body.Messages[0].Content[0], &media))
				require.Equal(t, "data:image/"+format+";base64,"+base64.StdEncoding.EncodeToString(input),
					media.ImageURL.URL)
				var prompt struct {
					Text string `json:"text"`
				}
				require.NoError(t, json.Unmarshal(body.Messages[0].Content[1], &prompt))
				require.Equal(t, "<PAGE><image>Multi page parsing.", prompt.Text)
				require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
					"finish_reason": "stop", "message": map[string]string{"content": unlimitedOCRSample},
				}}}))
			}))
			defer server.Close()
			deps := ReaderDeps{Overrides: map[string]string{
				"unlimited_ocr_endpoint": server.URL + "/v1/", "unlimited_ocr_model": "custom-uocr",
			}}
			reader, err := NewReader(t.Context(), "unlimited_ocr", format, false, deps)
			require.NoError(t, err)
			result, err := reader.Read(t.Context(), &types.ReadRequest{
				FileName: "scan." + format, FileType: format, FileContent: input,
			})
			require.NoError(t, err)
			require.Contains(t, result.MarkdownContent, "## Heading")
			require.Contains(t, result.MarkdownContent, "Body text.")
			require.NotContains(t, result.MarkdownContent, "<BLOCK>")
			require.Len(t, result.ImageRefs, 2)
			crop, _, err := image.Decode(bytes.NewReader(result.ImageRefs[0].ImageData))
			require.NoError(t, err)
			require.Equal(t, image.Rect(0, 0, 100, 100), crop.Bounds())
			r, _, b, _ := crop.At(50, 50).RGBA()
			require.Less(t, r, b, "right-side crop must contain the blue half of the source")
			require.True(t, result.ImageRefs[1].IsOriginal)
			require.Equal(t, input, result.ImageRefs[1].ImageData)
			require.Empty(t, result.SourceBlocks, "no PDF coordinates are claimed")
		})
	}
}

func TestUnlimitedOCRRejectsUnsupportedOrIncompleteLayouts(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for _, value := range []string{
		"ordinary Markdown", "<PAGE>", "<PAGE><PAGE><BLOCK>text[0,0,1,1]<FORK>two pages",
		"<PAGE><BLOCK>text[0,0,1000,1000]missing fork",
		"<PAGE><BLOCK>cross_text[0,0,1000,1000]<FORK>unsupported merge",
		"<PAGE><BLOCK>text[0,0,1001,1000]<FORK>bad coordinates",
		"<PAGE><BLOCK>image[900,0,100,1000]<FORK>[image]",
		"<PAGE><BLOCK>image[0,0,0,1000]<FORK>[image]",
		"<PAGE><BLOCK>text[0,0,1000,1000]<FORK>text<MERGE>",
		"<PAGE><BLOCK>table[0,0,1000,1000]<FORK><table><tr><td>incomplete",
	} {
		_, _, err := unlimitedOCRLayout(value, source)
		require.Error(t, err)
		require.NotContains(t, err.Error(), value, "do not echo raw document output in errors")
	}
}

func TestUnlimitedOCRBoundsAggregateCropWork(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	raw := "<PAGE>" + strings.Repeat("<BLOCK>image[0,0,1000,1000]<FORK>[image]", 17)
	_, refs, err := unlimitedOCRLayout(raw, source)
	require.ErrorContains(t, err, "total pixel budget")
	require.Empty(t, refs, "never return a partial set of figure crops")
	budget := &unlimitedOCRCropBudget{bytes: maxRemoteImageSize - 1}
	_, err = unlimitedOCRCrop(source, [4]int{0, 0, 10, 10}, 1, budget)
	require.ErrorContains(t, err, "total encoded-image budget")
}

func TestUnlimitedOCRRemovesKnownResidualTokensAndKeepsHTML(t *testing.T) {
	input := "<PAGE><BLOCK>text[0,0,1000,1000]<FORK>Text<|im_end|><image></BLOCK>" +
		"<BLOCK>table[0,0,1000,1000]<FORK><table><tr><td>A</td></tr></table>"
	markdown, _, err := unlimitedOCRLayout(input, image.NewRGBA(image.Rect(0, 0, 200, 100)))
	require.NoError(t, err)
	require.Contains(t, markdown, "Text")
	require.Contains(t, markdown, "<table><tr><td>A</td></tr></table>")
	for _, token := range []string{"<|im_end|>", "<image>", "</BLOCK>"} {
		require.NotContains(t, markdown, token)
	}
	_, _, err = unlimitedOCRLayout("<PAGE><BLOCK>text[0,0,1000,1000]<FORK>Text</PAGE>",
		image.NewRGBA(image.Rect(0, 0, 200, 100)))
	require.Error(t, err, "ambiguous page-closing tokens are rejected rather than stored")
}

func TestUnlimitedOCRResponseFailures(t *testing.T) {
	allowLoopbackSSRF(t)
	for _, tc := range []struct {
		status int
		body   string
	}{
		{401, `{"secret":"do-not-echo"}`},
		{200, `{`},
		{200, `{"choices":[]}`},
		{200, `{"choices":[{"finish_reason":"length","message":{"content":"do-not-echo"}}]}`},
		{200, `{"choices":[{"finish_reason":"stop","message":{"content":"do-not-echo"}}]}`},
		{307, "redirect"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/replayed" {
				t.Error("request followed a redirect")
			}
			w.Header().Set("Location", "/replayed")
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		reader := NewUnlimitedOCRReader(map[string]string{"unlimited_ocr_endpoint": server.URL})
		_, err := reader.Read(t.Context(), &types.ReadRequest{
			FileName: "scan.png", FileType: "png", FileContent: unlimitedOCRInput(t, "png"),
		})
		server.Close()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "do-not-echo")
	}
}

func TestUnlimitedOCRHealthInputAndContext(t *testing.T) {
	allowLoopbackSSRF(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/models", r.URL.Path)
		_, _ = io.WriteString(w, `{"data":[{"id":"Unlimited-OCR-2"}]}`)
	}))
	defer server.Close()
	reader := NewUnlimitedOCRReader(map[string]string{"unlimited_ocr_endpoint": server.URL})
	ok, reason := reader.checkAvailable()
	require.True(t, ok, reason)
	reader.model = "missing"
	ok, _ = reader.checkAvailable()
	require.False(t, ok)
	for _, req := range []*types.ReadRequest{
		nil,
		{FileContent: []byte("not an image")},
		{FileType: "pdf", FileContent: unlimitedOCRInput(t, "png")},
		{URL: "https://example.com/scan.png", FileContent: unlimitedOCRInput(t, "png")},
	} {
		_, err := reader.Read(t.Context(), req)
		require.Error(t, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := reader.Read(ctx, &types.ReadRequest{FileContent: unlimitedOCRInput(t, "png")})
	require.ErrorIs(t, err, context.Canceled)
	t.Setenv("WEKNORA_UNLIMITED_OCR_TIMEOUT", "45m")
	t.Setenv("WEKNORA_UNLIMITED_OCR_MAX_TOKENS", "0")
	configured := NewUnlimitedOCRReader(nil)
	require.Equal(t, 45*time.Minute, configured.timeout)
	require.Equal(t, 8000, configured.maxTokens)
	require.Error(t, (&UnlimitedOCRReader{endpoint: "file:///tmp/local"}).validateEndpoint())
}
