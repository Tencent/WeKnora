package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestProcessDocumentFileURLPersistsStoredPathAndSize(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")
	body := []byte("<html><body><h1>Sample</h1><p>file-url-body</p></body></html>")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(body)
	}))
	defer server.Close()

	for _, tc := range []struct {
		name     string
		parseErr error
	}{
		{name: "published"},
		{name: "parse failure after download", parseErr: errors.New("parser unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newReparseE2EHarness(t)
			ctx := h.writeCtx()
			id := uuid.NewString()
			fileURL := server.URL + "/docs/sample.html"
			doc := &types.Knowledge{
				ID: id, TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
				Type: "file_url", Source: fileURL, Title: "sample.html",
				FileName: "sample.html", FileType: "html",
				ParseStatus: types.ParseStatusPending, EnableStatus: "disabled",
				EmbeddingModelID: h.kb.EmbeddingModelID,
			}
			require.NoError(t, h.db.Create(doc).Error)
			_, attempt, err := h.svc.spanTracker.OpenAttempt(ctx, id, "")
			require.NoError(t, err)
			h.docReader.markdown = "# Sample\n\nfile-url-body"
			h.docReader.readErr = tc.parseErr
			task := asynq.NewTask(types.TypeDocumentProcess, mustMarshalDocumentPayload(t, types.DocumentProcessPayload{
				TenantID: h.tenant.ID, KnowledgeID: id, KnowledgeBaseID: h.kb.ID,
				FileURL: fileURL, FileName: "sample.html", FileType: "html", Attempt: attempt,
			}))

			err = h.svc.ProcessDocument(context.Background(), task)
			if tc.parseErr != nil {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			var stored types.Knowledge
			require.NoError(t, h.db.First(&stored, "id = ?", id).Error)
			require.NotEmpty(t, stored.FilePath)
			require.EqualValues(t, len(body), stored.FileSize)

			previewCtx := context.WithValue(h.writeCtx(), types.TenantIDContextKey, h.tenant.ID)
			reader, name, err := h.svc.GetKnowledgeFile(previewCtx, id)
			require.NoError(t, err)
			content, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.NoError(t, reader.Close())
			require.Equal(t, body, content)
			require.Equal(t, "sample.html", name)
		})
	}
}
