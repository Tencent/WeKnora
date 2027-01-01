package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileUploadDoesNotBufferFile(t *testing.T) {
	const size = 32 << 20
	path := filepath.Join(t.TempDir(), "large.pdf")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	var before runtime.MemStats
	c := NewClient("https://example.com", WithTransport(tagTransport(func(r *http.Request) (*http.Response, error) {
		defer func() { _ = r.Body.Close() }()
		var after runtime.MemStats
		runtime.ReadMemStats(&after)
		allocated := after.TotalAlloc - before.TotalAlloc
		t.Logf("allocated %d bytes before transport for a %d-byte file", allocated, size)
		if allocated > size/4 {
			t.Errorf("upload buffered file: allocated %d bytes before transport", allocated)
		}
		if r.ContentLength <= size {
			t.Errorf("multipart ContentLength = %d", r.ContentLength)
		}
		hash := sha256.New()
		n, err := io.Copy(hash, r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if n != r.ContentLength {
			t.Fatalf("read %d bytes, declared %d", n, r.ContentLength)
		}
		if err := r.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if r.GetBody == nil {
			t.Fatal("upload must be replayable")
		}
		replay, err := r.GetBody()
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := replay.Close(); err != nil {
				t.Error(err)
			}
		}()
		replayHash := sha256.New()
		if _, err := io.Copy(replayHash, replay); err != nil {
			t.Fatal(err)
		}
		if string(hash.Sum(nil)) != string(replayHash.Sum(nil)) {
			t.Fatal("replayed body differs")
		}
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"success":true,"data":{"id":"large-file"}}`)),
		}, nil
	})))
	runtime.ReadMemStats(&before)
	got, err := c.CreateKnowledgeFromFile(context.Background(), "kb", path, nil, nil, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "large-file" {
		t.Fatalf("got ID %q", got.ID)
	}
}

func TestFileUploadRedirectPreservesMultipart(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			contents := bytes.Repeat([]byte("document content\x00\xff"), 4096)
			path := filepath.Join(t.TempDir(), "scan.pdf")
			if err := os.WriteFile(path, contents, 0o600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					http.Redirect(w, r, "/accepted", status)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/accepted" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				defer func() {
					if err := r.MultipartForm.RemoveAll(); err != nil {
						t.Error(err)
					}
				}()
				for key, want := range map[string]string{
					"fileName": "reports/scan.pdf", "channel": "api", "enable_multimodel": "false",
					"metadata": `{"source":"scanner"}`, "process_config": `{"summary_enabled":false}`,
				} {
					if got := r.FormValue(key); got != want {
						t.Errorf("%s = %q, want %q", key, got, want)
					}
				}
				if got := r.Header.Get("X-API-Key"); got != "test-key" {
					t.Errorf("API key = %q", got)
				}
				uploaded, header, err := r.FormFile("file")
				if err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				defer func() {
					if err := uploaded.Close(); err != nil {
						t.Error(err)
					}
				}()
				got, err := io.ReadAll(uploaded)
				if err != nil {
					t.Error(err)
				}
				if header.Filename != "scan.pdf" || !bytes.Equal(got, contents) {
					t.Error("uploaded file changed")
				}
				response := map[string]any{"success": true, "data": map[string]string{"id": "document"}}
				if err := json.NewEncoder(w).Encode(response); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			enabled := false
			c := NewClient(server.URL, WithAPIKey("test-key"))
			got, err := c.CreateKnowledgeFromFile(context.Background(), "kb", path,
				map[string]string{"source": "scanner"}, &enabled, "reports/scan.pdf", "api",
				&KnowledgeProcessOverrides{SummaryEnabled: &enabled})
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != "document" || calls != 2 {
				t.Fatalf("got %+v after %d requests", got, calls)
			}
		})
	}
}
