package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/textproto"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type multimodalTestReader struct {
	interfaces.DocumentReader
	markdown string
}

func (r *multimodalTestReader) Read(context.Context, *types.ReadRequest) (*types.ReadResult, error) {
	return &types.ReadResult{MarkdownContent: r.markdown}, nil
}

func multimodalTestPNG(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	require.NoError(t, png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return buffer.Bytes()
}

func runMultimodalTest(t *testing.T, reader interfaces.DocumentReader) map[string]any {
	t.Helper()
	allowRemoteVisionCheckLoopback(t)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="image"; filename="test.png"`)
	header.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(header)
	require.NoError(t, err)
	_, err = part.Write(multimodalTestPNG(t))
	require.NoError(t, err)
	require.NoError(t, writer.WriteField("vlm_model", "qwen-vl"))
	require.NoError(t, writer.WriteField("vlm_base_url", "http://127.0.0.1:1/v1"))
	require.NoError(t, writer.WriteField("storage_type", "minio"))
	require.NoError(t, writer.WriteField("minio_bucket_name", "bucket"))
	require.NoError(t, writer.WriteField("chunk_size", "512"))
	require.NoError(t, writer.WriteField("chunk_overlap", "50"))
	require.NoError(t, writer.Close())

	handler := &InitializationHandler{documentReader: reader}
	router := gin.New()
	router.Use(middleware.ErrorHandler())
	router.POST("/initialization/multimodal/test", handler.TestMultimodalFunction)
	request := httptest.NewRequest(http.MethodPost, "/initialization/multimodal/test", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	var result struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
	return result.Data
}

// The endpoint exercises the DocReader parse only. The VLM and storage
// settings are validated but never connected, so the response must not
// report a caption or OCR result, or present them as verified.
func TestTestMultimodalFunctionReportsParseOnlyResult(t *testing.T) {
	data := runMultimodalTest(t, &multimodalTestReader{markdown: "diagram text"})

	require.Equal(t, true, data["success"])
	require.Equal(t, "diagram text", data["markdown"])
	require.NotContains(t, data, "caption")
	require.NotContains(t, data, "ocr")
}

func TestTestMultimodalFunctionFailsWhenDocReaderUnavailable(t *testing.T) {
	data := runMultimodalTest(t, nil)

	require.Contains(t, data["message"], "DocReader service not configured")
}
