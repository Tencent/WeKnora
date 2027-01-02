package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The document list and the processing trace both report the last progress
// time and whether a quiet in-flight parse is queued or stalled. The client
// used to discard them, leaving callers unable to tell the two apart.
func TestKnowledgePreservesInflightActivity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/knowledge-bases/kb/knowledge", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"total":2,"data":[
 {"id":"waiting","parse_status":"processing","last_activity_at":"2026-11-29T12:34:56.123Z","stall_state":"queued"},
 {"id":"done","parse_status":"completed"}
 ]}`)
	})
	mux.HandleFunc("GET /api/v1/knowledge/quiet/spans", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"data":{
 "knowledge_id":"quiet","last_activity_at":"2026-11-29T12:34:56.123Z","stall_state":"stalled"
 }}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient(srv.URL)
	ctx := context.Background()
	docs, _, err := c.ListKnowledgeWithFilter(ctx, "kb", 1, 10, KnowledgeListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 {
		t.Fatalf("got %d documents, want 2", len(docs))
	}
	trace, err := c.GetKnowledgeProcessingSpans(ctx, "quiet", 0)
	if err != nil {
		t.Fatal(err)
	}

	want := time.Date(2026, 11, 29, 12, 34, 56, 123000000, time.UTC)
	if docs[0].StallState != "queued" || docs[0].LastActivityAt == nil || !docs[0].LastActivityAt.Equal(want) {
		t.Errorf("queued document lost progress: %+v", docs[0])
	}
	if trace.StallState != "stalled" || trace.LastActivityAt == nil || !trace.LastActivityAt.Equal(want) {
		t.Errorf("stalled trace lost progress: %+v", trace)
	}

	b, err := json.Marshal(docs[1])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"last_activity_at", "stall_state"} {
		if _, ok := fields[key]; ok {
			t.Errorf("unexpected %s in completed document", key)
		}
	}
}
