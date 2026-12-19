package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type uploadCustomMetadataService struct {
	interfaces.KnowledgeService
	calls int
	cm    types.JSON
	md    map[string]string
}

func (s *uploadCustomMetadataService) CreateKnowledgeFromFile(
	_ context.Context, _ string, file *multipart.FileHeader, md map[string]string,
	_ *bool, _ string, _ []string, _ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	s.calls++
	s.md = md
	return &types.Knowledge{ID: "doc", Title: file.Filename}, nil
}

func (s *uploadCustomMetadataService) CreateKnowledgeFromFileWithCustomMetadata(
	_ context.Context, _ string, file *multipart.FileHeader, md map[string]string, cm types.JSON,
	_ *bool, _ string, _ []string, _ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	s.calls++
	s.md = md
	s.cm = cm
	return &types.Knowledge{ID: "doc", Title: file.Filename}, nil
}

func uploadRequestWithFields(t *testing.T, fields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "notes.md")
	require.NoError(t, err)
	_, err = part.Write([]byte("# title\n\nbody"))
	require.NoError(t, err)
	for k, v := range fields {
		require.NoError(t, writer.WriteField(k, v))
	}
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, "/kb/knowledge/file", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func newCustomMetadataHandler(svc *uploadCustomMetadataService) *KnowledgeHandler {
	return &KnowledgeHandler{
		kgService: svc,
		kbService: &stubKBService{get: func(context.Context, string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb", TenantID: 7}, nil
		}},
	}
}

func TestCreateKnowledgeFromFileForwardsBothMetadataFields(t *testing.T) {
	svc := &uploadCustomMetadataService{}
	r := documentHandlerRouter()
	r.POST("/:id/knowledge/file", newCustomMetadataHandler(svc).CreateKnowledgeFromFile)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, uploadRequestWithFields(t, map[string]string{
		"metadata":        `{"source_topic_id":"42"}`,
		"custom_metadata": `{"category":"design","reviewed":true,"version":2,"note":null}`,
	}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, svc.calls)
	require.Equal(t, map[string]string{"source_topic_id": "42"}, svc.md)
	require.JSONEq(t, `{"category":"design","reviewed":true,"version":2,"note":null}`, string(svc.cm))
}

func TestCreateKnowledgeFromFileWithoutCustomMetadataKeepsCompat(t *testing.T) {
	svc := &uploadCustomMetadataService{}
	r := documentHandlerRouter()
	r.POST("/:id/knowledge/file", newCustomMetadataHandler(svc).CreateKnowledgeFromFile)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, uploadRequestWithFields(t, map[string]string{"metadata": `{"source_topic_id":"42"}`}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, svc.calls)
	require.Equal(t, map[string]string{"source_topic_id": "42"}, svc.md)
	require.Nil(t, svc.cm)
}

func TestCreateKnowledgeFromFileRejectsBadCustomMetadata(t *testing.T) {
	tooMany := make(map[string]string, 21)
	for i := range 21 {
		tooMany[fmt.Sprintf("field_%d", i)] = "value"
	}
	tooManyJSON, err := json.Marshal(tooMany)
	require.NoError(t, err)

	for name, raw := range map[string]string{
		"bad json":        `{"a":`,
		"array":           `[1,2]`,
		"null":            `null`,
		"empty":           "",
		"nested":          `{"x":{"y":2}}`,
		"long key":        "{\"" + strings.Repeat("k", 65) + "\":1}",
		"long value":      `{"a":"` + strings.Repeat("x", 1001) + `"}`,
		"too many fields": string(tooManyJSON),
	} {
		t.Run(name, func(t *testing.T) {
			svc := &uploadCustomMetadataService{}
			r := documentHandlerRouter()
			r.POST("/:id/knowledge/file", newCustomMetadataHandler(svc).CreateKnowledgeFromFile)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, uploadRequestWithFields(t, map[string]string{"custom_metadata": raw}))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			require.Equal(t, 0, svc.calls, "invalid custom_metadata must not create knowledge")
		})
	}
}
