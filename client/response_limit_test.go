package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListKnowledgeBasesRejectsMalformedResponseSuffix(t *testing.T) {
	for _, tc := range []struct {
		name, suffix string
		wantError    bool
	}{
		{"whitespace", " \n\r\t", false},
		{"garbage", " broken", true},
		{"second value", ` {"success":false}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"kb-1"}]}`+tc.suffix)
			}))
			defer server.Close()
			bases, err := NewClient(server.URL).ListKnowledgeBases(context.Background())
			if (err != nil) != tc.wantError {
				t.Fatalf("ListKnowledgeBases() error = %v, want error = %t", err, tc.wantError)
			}
			if !tc.wantError && (len(bases) != 1 || bases[0].ID != "kb-1") {
				t.Fatalf("ListKnowledgeBases() = %v, want kb-1", bases)
			}
		})
	}
}

// fillerReader streams n bytes without allocating them, so a test can hand the
// SDK a response body far larger than the cap without spending memory itself.
type fillerReader struct {
	remaining int64
}

func (f *fillerReader) Read(p []byte) (int, error) {
	if f.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > f.remaining {
		p = p[:f.remaining]
	}
	for i := range p {
		p[i] = 'x'
	}
	f.remaining -= int64(len(p))
	return len(p), nil
}

func newTestResponse(status int, body io.Reader) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(body)}
}

// A non-2xx body is copied into APIError.Body and interpolated into
// APIError.Error(), so it must not be able to grow without bound.
func TestParseResponseCapsErrorBody(t *testing.T) {
	t.Run("oversized body is truncated to the cap", func(t *testing.T) {
		const oversized = maxErrorBodyBytes * 4

		err := parseResponse(newTestResponse(http.StatusBadGateway, &fillerReader{remaining: oversized}), nil)

		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("parseResponse() = %v, want *APIError", err)
		}
		if got := len(apiErr.Body); got != maxErrorBodyBytes {
			t.Errorf("len(APIError.Body) = %d, want the %d byte cap", got, maxErrorBodyBytes)
		}
	})

	t.Run("body exactly at the cap is kept whole", func(t *testing.T) {
		body := strings.Repeat("a", maxErrorBodyBytes)

		err := parseResponse(newTestResponse(http.StatusInternalServerError, strings.NewReader(body)), nil)

		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("parseResponse() = %v, want *APIError", err)
		}
		if len(apiErr.Body) != maxErrorBodyBytes {
			t.Errorf("len(APIError.Body) = %d, want %d", len(apiErr.Body), maxErrorBodyBytes)
		}
	})
}

// The cap must not disturb the normal error path: a structured body still
// reaches the caller verbatim and its {"code":N} is still extracted.
func TestParseResponseKeepsSmallErrorBody(t *testing.T) {
	const body = `{"code":1003,"msg":"knowledge not found"}`

	err := parseResponse(newTestResponse(http.StatusNotFound, strings.NewReader(body)), nil)

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("parseResponse() = %v, want *APIError", err)
	}
	if apiErr.Body != body {
		t.Errorf("APIError.Body = %q, want %q", apiErr.Body, body)
	}
	if apiErr.Code != ServerErrNotFound {
		t.Errorf("APIError.Code = %d, want %d", apiErr.Code, ServerErrNotFound)
	}
	if !strings.Contains(apiErr.Error(), body) {
		t.Errorf("APIError.Error() = %q, want it to carry the server body", apiErr.Error())
	}
}

// ErrorHandler wraps current application errors under "error". Older servers
// used a top-level code; both forms must stay usable through public SDK calls.
func TestKnowledgeOperationPreservesServerErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		code       int
	}{
		{"standard conflict", `{"success":false,"error":{"code":1005,"message":"moving"}}`, 409, ServerErrConflict},
		{"domain code", `{"error":{"code":2400,"message":"import prerequisite missing"}}`, 400, 2400},
		{"nested takes precedence", `{"code":1003,"error":{"code":1005}}`, 409, ServerErrConflict},
		{"invalid legacy code", `{"code":"invalid","error":{"code":1005}}`, 409, ServerErrConflict},
		{"overflowing legacy code", `{"code":92233720368547758080,"error":{"code":1005}}`, 409, ServerErrConflict},
		{"legacy code", `{"code":1003,"message":"not found"}`, 404, ServerErrNotFound},
		{"legacy string error", `{"code":1003,"error":"not found"}`, 404, ServerErrNotFound},
		{"legacy array error", `{"code":1003,"error":[]}`, 404, ServerErrNotFound},
		{"missing nested code", `{"code":1003,"error":{"message":"not found"}}`, 404, ServerErrNotFound},
		{"null nested code", `{"code":1003,"error":{"code":null}}`, 404, ServerErrNotFound},
		{"null error", `{"code":1003,"error":null}`, 404, ServerErrNotFound},
		{"string nested code fallback", `{"code":1003,"error":{"code":"1005"}}`, 404, ServerErrNotFound},
		{"fractional nested code fallback", `{"code":1003,"error":{"code":1005.5}}`, 404, ServerErrNotFound},
		{"nested overflow fallback", `{"code":1003,"error":{"code":92233720368547758080}}`, 404, ServerErrNotFound},
		{"explicit nested zero", `{"code":1003,"error":{"code":0}}`, 409, 0},
		{"string nested code", `{"error":{"code":"1005"}}`, 409, 0},
		{"non-integer nested number", `{"error":{"code":1005.0}}`, 409, 0},
		{"overflowing nested code", `{"error":{"code":92233720368547758080}}`, 409, 0},
		{"missing codes", `{"success":false,"error":{"message":"failed"}}`, 500, 0},
		{"null body", `null`, 500, 0},
		{"partial body", `{"error":{"code":1005},"message":`, 409, 0},
		{"non-JSON body", `<html>gateway error</html>`, 502, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != "/api/v1/knowledge/tags" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			err := NewClient(server.URL).BatchUpdateKnowledgeTags(context.Background(), map[string]*string{"doc": nil})
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %v, want *APIError", err)
			}
			if apiErr.Code != tc.code {
				t.Errorf("APIError.Code = %d, want %d", apiErr.Code, tc.code)
			}
			if apiErr.StatusCode != tc.status || apiErr.Body != tc.body {
				t.Errorf("HTTP diagnostics changed: %+v", apiErr)
			}
			if want := fmt.Sprintf("HTTP error %d: %s", tc.status, tc.body); apiErr.Error() != want {
				t.Errorf("Error() = %q, want %q", apiErr.Error(), want)
			}
		})
	}
}

// A successful body must not be able to grow without bound either: the decoder
// streams it, so an oversized envelope would be buffered up to the cap before
// json.Decoder ever saw the end of it.
func TestParseResponseCapsSuccessBody(t *testing.T) {
	t.Run("oversized body is rejected", func(t *testing.T) {
		// Valid JSON that only ends past the cap, so the decoder keeps reading
		// instead of failing on the first byte.
		body := io.MultiReader(
			strings.NewReader(`{"pad":"`),
			&fillerReader{remaining: maxResponseBodyBytes * 2},
			strings.NewReader(`"}`),
		)
		var got struct {
			Pad string `json:"pad"`
		}

		err := parseResponse(newTestResponse(http.StatusOK, body), &got)

		if !errors.Is(err, errResponseBodyTooLarge) {
			t.Fatalf("parseResponse() = %v, want %v", err, errResponseBodyTooLarge)
		}
	})

	t.Run("body exactly at the cap decodes", func(t *testing.T) {
		pad := strings.Repeat("a", int(maxResponseBodyBytes)-len(`{"pad":""}`))
		var got struct {
			Pad string `json:"pad"`
		}

		err := parseResponse(newTestResponse(http.StatusOK, strings.NewReader(`{"pad":"`+pad+`"}`)), &got)

		if err != nil {
			t.Fatalf("parseResponse() = %v, want nil", err)
		}
		if len(got.Pad) != len(pad) {
			t.Errorf("decoded pad = %d bytes, want %d", len(got.Pad), len(pad))
		}
	})
}

// The cap must not disturb the normal success path: a small body still decodes.
func TestParseResponseStillDecodesSuccessBody(t *testing.T) {
	var got struct {
		Name string `json:"name"`
	}

	if err := parseResponse(newTestResponse(http.StatusOK, strings.NewReader(`{"name":"ok"}`)), &got); err != nil {
		t.Fatalf("parseResponse() = %v, want nil", err)
	}
	if got.Name != "ok" {
		t.Errorf("decoded name = %q, want %q", got.Name, "ok")
	}
}
