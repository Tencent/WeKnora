package langfuse

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMergeMetadataHeader(t *testing.T) {
	tests := []struct {
		name     string
		initial  map[string]interface{}
		header   string
		wantKeys map[string]interface{}
	}{
		{
			name:     "empty header keeps builtin fields",
			initial:  map[string]interface{}{"http.method": "POST"},
			header:   "",
			wantKeys: map[string]interface{}{"http.method": "POST"},
		},
		{
			name:     "whitespace header is ignored",
			initial:  map[string]interface{}{"http.path": "/api/v1/knowledge-chat/:id"},
			header:   "   ",
			wantKeys: map[string]interface{}{"http.path": "/api/v1/knowledge-chat/:id"},
		},
		{
			name:     "merges caller json",
			initial:  map[string]interface{}{"http.method": "POST"},
			header:   `{"ticket_id":"T-123","biz_line":"ops"}`,
			wantKeys: map[string]interface{}{"http.method": "POST", "ticket_id": "T-123", "biz_line": "ops"},
		},
		{
			name:     "malformed json is ignored",
			initial:  map[string]interface{}{"http.method": "POST"},
			header:   `{not-json`,
			wantKeys: map[string]interface{}{"http.method": "POST"},
		},
		{
			name:     "non-object json is ignored",
			initial:  map[string]interface{}{},
			header:   `["a","b"]`,
			wantKeys: map[string]interface{}{},
		},
		{
			name:     "builtin fields always win on conflict",
			initial:  map[string]interface{}{"http.path": "/api/v1/chat"},
			header:   `{"http.path":"/attempted/override","biz":"x"}`,
			wantKeys: map[string]interface{}{"http.path": "/api/v1/chat", "biz": "x"},
		},
		{
			name:     "numeric and boolean values pass through",
			initial:  map[string]interface{}{},
			header:   `{"retry":3,"force":true,"score":0.5}`,
			wantKeys: map[string]interface{}{"retry": float64(3), "force": true, "score": 0.5},
		},
		{
			name:     "oversized header is ignored entirely",
			initial:  map[string]interface{}{"http.method": "POST"},
			header:   `{"big":"` + strings.Repeat("x", maxLangfuseMetadataHeaderBytes) + `"}`,
			wantKeys: map[string]interface{}{"http.method": "POST"},
		},
		{
			name:    "key count above the cap keeps first keys only",
			initial: map[string]interface{}{},
			header: func() string {
				parts := make([]string, 0, maxLangfuseMetadataHeaderKeys+8)
				for i := 0; i < maxLangfuseMetadataHeaderKeys+8; i++ {
					parts = append(parts, fmt.Sprintf(`"k%02d":%d`, i, i))
				}
				return "{" + strings.Join(parts, ",") + "}"
			}(),
			wantKeys: func() map[string]interface{} {
				want := map[string]interface{}{}
				for i := 0; i < maxLangfuseMetadataHeaderKeys; i++ {
					want[fmt.Sprintf("k%02d", i)] = float64(i)
				}
				return want
			}(),
		},
		{
			name:     "nested object values are skipped",
			initial:  map[string]interface{}{"http.method": "POST"},
			header:   `{"scalars":{"deep":1},"nested":{"a":"b"},"arr":[1,2],"ok":"yes","num":7}`,
			wantKeys: map[string]interface{}{"http.method": "POST", "ok": "yes", "num": float64(7)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.initial
			mergeMetadataHeader(got, tt.header)
			if len(got) != len(tt.wantKeys) {
				t.Fatalf("key count = %d, want %d (%v)", len(got), len(tt.wantKeys), got)
			}
			for k, want := range tt.wantKeys {
				gotV, ok := got[k]
				if !ok {
					t.Fatalf("missing key %q in %v", k, got)
				}
				gb, _ := json.Marshal(gotV)
				wb, _ := json.Marshal(want)
				if string(gb) != string(wb) {
					t.Fatalf("key %q = %s, want %s", k, gb, wb)
				}
			}
		})
	}
}

func TestGinMiddlewareMergesMetadataHeader(t *testing.T) {
	_, exp := newTestManager(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinMiddleware())
	var observed map[string]interface{}
	r.POST("/api/v1/knowledge-chat/:id", func(c *gin.Context) {
		if tr, ok := TraceFromContext(c.Request.Context()); ok {
			observed = tr.metadata
		}
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-chat/sess-1", nil)
	req.Header.Set("X-Langfuse-Metadata", `{"ticket_id":"T-99","priority":"P1"}`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if observed["ticket_id"] != "T-99" || observed["priority"] != "P1" {
		t.Fatalf("metadata header not merged into trace: %v", observed)
	}
	// Builtin correlation fields must survive.
	if observed["http.method"] != "POST" || observed["http.path"] != "/api/v1/knowledge-chat/:id" {
		t.Fatalf("builtin fields corrupted: %v", observed)
	}

	spans := exp.GetSpans()
	if len(spans) == 0 {
		t.Fatal("no span exported")
	}
	spanMeta := spanAttr(spans[len(spans)-1].Attributes, attrTraceMetadata)
	if spanMeta == "" {
		t.Fatal("langfuse.trace.metadata attribute missing")
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(spanMeta), &got); err != nil {
		t.Fatalf("metadata attribute not valid json: %v", err)
	}
	if got["ticket_id"] != "T-99" {
		t.Fatalf("ticket_id not exported in trace metadata: %v", got)
	}
}

func TestGinMiddlewareIgnoresMalformedMetadataHeader(t *testing.T) {
	_, exp := newTestManager(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinMiddleware())
	var observed map[string]interface{}
	r.POST("/api/v1/agent-chat/:id", func(c *gin.Context) {
		if tr, ok := TraceFromContext(c.Request.Context()); ok {
			observed = tr.metadata
		}
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent-chat/sess-1", nil)
	req.Header.Set("X-Langfuse-Metadata", `{broken json`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("request failed on malformed header, status = %d", w.Code)
	}
	if observed["http.method"] != "POST" {
		t.Fatalf("malformed header corrupted or blocked trace: %v", observed)
	}
	// No caller key should be injected.
	if _, ok := observed["ticket_id"]; ok {
		t.Fatalf("malformed header unexpectedly injected keys: %v", observed)
	}

	if len(exp.GetSpans()) == 0 {
		t.Fatal("no span exported despite invalid header (request must still be traced)")
	}
}

func TestGinMiddlewareIgnoresOversizedMetadataHeader(t *testing.T) {
	_, exp := newTestManager(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinMiddleware())
	var observed map[string]interface{}
	r.POST("/api/v1/knowledge-search", func(c *gin.Context) {
		if tr, ok := TraceFromContext(c.Request.Context()); ok {
			observed = tr.metadata
		}
		c.Status(http.StatusOK)
	})

	huge := fmt.Sprintf(`{"ticket_id":"%s"}`, strings.Repeat("x", 8<<10))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-search", nil)
	req.Header.Set("X-Langfuse-Metadata", huge)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("request failed on oversized header, status = %d", w.Code)
	}
	if _, ok := observed["ticket_id"]; ok {
		t.Fatalf("oversized header unexpectedly merged: %v", observed)
	}
	if observed["http.method"] != "POST" {
		t.Fatalf("builtin fields corrupted by oversized header: %v", observed)
	}
	if len(exp.GetSpans()) == 0 {
		t.Fatal("no span exported despite oversized header (request must still be traced)")
	}
}

func TestShouldTraceTemporaryDocumentUploadOnly(t *testing.T) {
	_, exp := newTestManager(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinMiddleware())

	var uploadTraced bool
	r.POST("/api/v1/sessions/:session_id/attachments", func(c *gin.Context) {
		if _, ok := TraceFromContext(c.Request.Context()); ok {
			uploadTraced = true
		}
		c.Status(http.StatusAccepted)
	})
	nonTracedHit := 0
	nonTracedHandler := func(c *gin.Context) {
		if _, ok := TraceFromContext(c.Request.Context()); ok {
			nonTracedHit++
		}
		c.Status(http.StatusOK)
	}
	r.GET("/api/v1/sessions/:id/attachments", nonTracedHandler)
	r.GET("/api/v1/sessions/:id/attachments/:attachment_id", nonTracedHandler)
	r.GET("/api/v1/sessions/:id/attachments/:attachment_id/preview", nonTracedHandler)
	r.DELETE("/api/v1/sessions/:id/attachments/:attachment_id", nonTracedHandler)
	r.PUT("/api/v1/sessions/:session_id/attachments", nonTracedHandler)

	// Upload POST must be traced and inherit the session ID.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/sess-upload/attachments", nil))
	if w.Code != http.StatusAccepted {
		t.Fatalf("upload status = %d, want 202", w.Code)
	}
	if !uploadTraced {
		t.Fatal("POST /api/v1/sessions/:session_id/attachments was not traced")
	}
	spans := exp.GetSpans()
	uploadSpanCount := len(spans)
	if uploadSpanCount == 0 {
		t.Fatal("expected exported span for attachment upload")
	}
	if got := spanAttr(spans[uploadSpanCount-1].Attributes, attrSessionID); got != "sess-upload" {
		t.Fatalf("upload span session.id = %q, want %q", got, "sess-upload")
	}

	// Non-upload attachment routes must stay untraced.
	for _, tc := range []struct {
		method string
		target string
	}{
		{http.MethodGet, "/api/v1/sessions/sess-upload/attachments"},
		{http.MethodGet, "/api/v1/sessions/sess-upload/attachments/doc-1"},
		{http.MethodGet, "/api/v1/sessions/sess-upload/attachments/doc-1/preview"},
		{http.MethodDelete, "/api/v1/sessions/sess-upload/attachments/doc-1"},
		{http.MethodPut, "/api/v1/sessions/sess-upload/attachments"},
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s status = %d, want 200", tc.method, tc.target, rec.Code)
		}
	}
	if nonTracedHit != 0 {
		t.Fatalf("non-upload attachment endpoints should not be traced, traced count = %d", nonTracedHit)
	}
	if got := len(exp.GetSpans()); got != uploadSpanCount {
		t.Fatalf("exported spans grew from %d to %d after non-upload attachment requests", uploadSpanCount, got)
	}
}
