package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type manualChunkCreator struct {
	interfaces.ChunkService
	calls                int
	knowledgeID, content string
	enabled              *bool
	err                  error
}

func (s *manualChunkCreator) CreateDocumentChunk(
	_ context.Context, id, content string, enabled *bool,
) (*types.Chunk, error) {
	s.calls++
	s.knowledgeID, s.content, s.enabled = id, content, enabled
	return &types.Chunk{ID: "new-chunk", IndexStatus: "failed"}, s.err
}

func TestCreateDocumentChunkHTTPContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, body    string
		serviceError  error
		status, calls int
	}{
		{name: "created, index failed", body: `{"content":"note","is_enabled":false}`, status: 201, calls: 1},
		{name: "missing content", body: `{}`, status: 400},
		{name: "malformed", body: `{`, status: 400},
		{name: "wrong enabled type", body: `{"content":"note","is_enabled":"false"}`, status: 400},
		{name: "request body limit", body: `{"content":"` + strings.Repeat("x", (2<<20)+1) + `"}`, status: 413},
		{
			name: "document changed", body: `{"content":"note"}`,
			serviceError: apperrors.NewConflictError("document changed"), status: 409, calls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &manualChunkCreator{err: tc.serviceError}
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Next()
				if len(c.Errors) > 0 {
					var appError *apperrors.AppError
					require.ErrorAs(t, c.Errors.Last().Err, &appError)
					c.JSON(appError.HTTPCode, appError)
				}
			})
			r.POST("/chunks/:knowledge_id", NewChunkHandler(service, nil).CreateDocumentChunk)
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/chunks/document-1", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(recorder, req)
			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			require.Equal(t, tc.calls, service.calls)
			if tc.status == 201 {
				require.Equal(t, "document-1", service.knowledgeID)
				require.Equal(t, "note", service.content)
				require.NotNil(t, service.enabled)
				require.False(t, *service.enabled)
				var response CreateDocumentChunkResponse
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success)
				require.Equal(t, "failed", response.Data.IndexStatus)
			}
		})
	}
}
