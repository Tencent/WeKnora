package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type manualImageKnowledge struct {
	documentWriteHandlerKnowledge
	uploaded []byte
}

func (s *manualImageKnowledge) UploadManualImage(ctx context.Context, _ string, data []byte) (string, error) {
	if err := access.RequireKBWrite(ctx, &types.KnowledgeBase{ID: "kb", TenantID: 7}); err != nil {
		return "", err
	}
	s.uploaded = append([]byte(nil), data...)
	return "resource://image", nil
}

func TestUploadManualImageHandler(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(map[bool]string{true: "multipart", false: "missing-file"}[valid], func(t *testing.T) {
			svc := &manualImageKnowledge{}
			h := &KnowledgeHandler{kgService: svc}
			r := documentHandlerRouter()
			r.POST("/:id/images", h.UploadManualImage)
			request := uploadFileRequest(t, "image.png")
			request.URL.Path = "/doc/images"
			if !valid {
				request = httptest.NewRequest(http.MethodPost, "/doc/images", strings.NewReader("no file"))
			}
			response := httptest.NewRecorder()
			r.ServeHTTP(response, request)
			if valid {
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.JSONEq(t, `{"success":true,"data":{"url":"resource://image"}}`, response.Body.String())
				require.Equal(t, []byte("payload"), svc.uploaded)
			} else {
				require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				require.Empty(t, svc.uploaded)
			}
		})
	}
}
