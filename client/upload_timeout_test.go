package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUploadUsesTransferTimeoutPolicy(t *testing.T) {
	for _, policy := range []string{"default", "option", "context"} {
		t.Run(policy, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-time.After(150 * time.Millisecond):
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						return
					}
					_, _ = io.WriteString(w, `{"success":true,"data":{"id":"uploaded"}}`)
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "upload.pdf")
			if err := os.WriteFile(path, []byte("document bytes"), 0o600); err != nil {
				t.Fatal(err)
			}
			c := NewClient(server.URL)
			c.httpClient.Timeout = 30 * time.Millisecond
			ctx := t.Context()
			if policy == "option" {
				WithTimeout(30 * time.Millisecond)(c)
			}
			if policy == "context" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 30*time.Millisecond)
				defer cancel()
			}
			got, err := c.CreateKnowledgeFromFile(ctx, "kb", path, nil, nil, "", "", nil)
			if policy != "default" {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("error = %v, want deadline exceeded", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("file transfer hit ordinary JSON timeout: %v", err)
			}
			if got.ID != "uploaded" {
				t.Fatalf("document = %+v", got)
			}
		})
	}
}
