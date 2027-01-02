package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type chunkStatusTransport func(req *http.Request) (*http.Response, error)

func (f chunkStatusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// The server returns types.Chunk verbatim from the chunk endpoints
// (internal/handler/chunk.go GetChunkByIDOnly / ListKnowledgeChunks /
// UpdateChunk). types.Chunk (internal/types/chunk.go) carries
// index_status ("ready" | "processing" | "failed", driven by the
// edit/reindex lifecycle), last_editor_id, and flags (ChunkFlags
// bitmask, default 1 = recommended). The client Chunk struct must
// surface all three; otherwise a caller who edits a chunk via
// UpdateChunk can never observe whether the new content finished
// reindexing or failed.
func TestChunkIndexStatusFieldsRoundTrip(t *testing.T) {
	// Payload shape mirrors a types.Chunk marshaled by the server
	// after an edit whose reindexing failed.
	chunkJSON := `{"id":"chunk-1","seq_id":7,"knowledge_id":"doc-1",` +
		`"knowledge_base_id":"kb-1","tenant_id":1,"tag_id":"",` +
		`"content":"edited text","content_revision":3,` +
		`"index_status":"failed","last_editor_id":"user-42",` +
		`"chunk_index":0,"is_enabled":true,"flags":1,"status":0,` +
		`"start_at":0,"end_at":11,"pre_chunk_id":"","next_chunk_id":"",` +
		`"chunk_type":"text","parent_chunk_id":"",` +
		`"relation_chunks":null,"indirect_relation_chunks":null,` +
		`"metadata":null,"content_hash":"abc","image_info":"",` +
		`"created_at":"2026-12-16T00:00:00Z","updated_at":"2026-12-16T01:00:00Z",` +
		`"deleted_at":null}`

	transport := chunkStatusTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		if strings.Contains(req.URL.Path, "/chunks/by-id/") {
			body = `{"success":true,"data":` + chunkJSON + `}`
		} else {
			body = `{"success":true,"data":[` + chunkJSON + `],"total":1,"page":1,"page_size":10}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})
	c := NewClient("https://example.test", WithTransport(transport))

	assertFields := func(t *testing.T, chunk *Chunk) {
		t.Helper()
		if chunk.IndexStatus != "failed" {
			t.Errorf("IndexStatus = %q, want \"failed\"", chunk.IndexStatus)
		}
		if chunk.LastEditorID != "user-42" {
			t.Errorf("LastEditorID = %q, want \"user-42\"", chunk.LastEditorID)
		}
		if chunk.Flags != ChunkFlagRecommended || !chunk.Flags.HasFlag(ChunkFlagRecommended) {
			t.Errorf("Flags = %d, want ChunkFlagRecommended (%d)", chunk.Flags, ChunkFlagRecommended)
		}
		// Re-marshal the decoded struct: any server field the client
		// struct lacks was silently discarded on decode and cannot
		// come back here.
		raw, err := json.Marshal(chunk)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if v := string(got["index_status"]); v != `"failed"` {
			t.Errorf("index_status = %s, want \"failed\" (server sent it; client Chunk dropped it)", v)
		}
		if v := string(got["last_editor_id"]); v != `"user-42"` {
			t.Errorf("last_editor_id = %s, want \"user-42\" (server sent it; client Chunk dropped it)", v)
		}
		if v := string(got["flags"]); v != "1" {
			t.Errorf("flags = %s, want 1 (server sent it; client Chunk dropped it)", v)
		}
	}

	t.Run("GetChunkByIDOnly", func(t *testing.T) {
		chunk, err := c.GetChunkByIDOnly(context.Background(), "chunk-1")
		if err != nil {
			t.Fatal(err)
		}
		assertFields(t, chunk)
	})

	t.Run("ListKnowledgeChunks", func(t *testing.T) {
		chunks, _, err := c.ListKnowledgeChunks(context.Background(), "doc-1", 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(chunks) != 1 {
			t.Fatalf("got %d chunks, want 1", len(chunks))
		}
		assertFields(t, &chunks[0])
	})
}
