package physicalcall

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPhysicalReplayObservation(t *testing.T) {
	for _, mode := range []string{
		"sent_timeout", "incomplete_body", "successful_http", "terminal_write_failed", "rejected_429",
	} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("X-Request-ID", "retained-provider-id")
				if mode == "sent_timeout" {
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
					return
				}
				if mode == "incomplete_body" {
					w.Header().Set("Content-Length", "1000")
					_, _ = io.WriteString(w, "partial")
					return
				}
				if mode == "rejected_429" {
					w.WriteHeader(http.StatusTooManyRequests)
				}
				_, _ = io.WriteString(w, `{"usage":{"input_tokens":0,"output_tokens":0}}`)
			}))
			defer server.Close()
			recorder := &memoryRecorder{failFinish: mode == "terminal_write_failed"}
			ctx, observation := Observe(scopeContext(recorder))
			client := clientFor(server)
			client.Timeout = 100 * time.Millisecond
			_, _ = send(ctx, t, client, server.URL)
			if mode == "rejected_429" {
				if observation.Err() != nil {
					t.Fatal("explicit complete rejection should retain safe retry")
				}
			} else if !errors.Is(observation.Err(), ErrOutcomeUnknown) {
				t.Fatal("sent or successfully generated HTTP must not be replayed after a client failure")
			}
			if mode != "sent_timeout" && mode != "rejected_429" &&
				!strings.Contains(observationError(observation), "retained-provider-id") {
				t.Fatal("provider request identity lost")
			}
		})
	}
}

func observationError(o *Observation) string {
	if err := o.Err(); err != nil {
		return err.Error()
	}
	return ""
}

func TestPhysicalReplayConfirmedDialFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	recorder := &memoryRecorder{}
	ctx, observation := Observe(scopeContext(recorder))
	client := &http.Client{Transport: Transport{Base: &http.Transport{Proxy: nil}}, Timeout: time.Second}
	_, err = send(ctx, t, client, "http://"+address)
	if err == nil || observation.Err() != nil || len(recorder.finished) != 1 ||
		recorder.finished[0].Outcome != "request_not_sent" {
		t.Fatal("confirmed pre-send failure lost safe retry classification")
	}
}

func TestPhysicalReplayIdentityAndRejections(t *testing.T) {
	m := Metadata{TenantID: 1, LogicalOperationID: "page", PromptHash: "prompt", ContextHash: "context"}
	key := ReplayKey(m)
	m.TaskID, m.GenerationOwner, m.GenerationID, m.AttemptNo = "new-task", "new-owner", "new-generation", 3
	m.LogicalOperationID, m.WikiPageID = "new-event", "new-random-page"
	m.MapStageReceiptKey = strings.Repeat("a", 64)
	if ReplayKey(m) != key {
		t.Fatal("worker/task recovery changed paid-operation identity")
	}
	m.SourceRevision = "real-update"
	if ReplayKey(m) == key {
		t.Fatal("real source update incorrectly blocked")
	}
	for _, code := range []int{408, 429, 500, 502, 503, 504} {
		result := Finished{Outcome: "http_error", BodyComplete: true, HTTPStatus: &code}
		if RetrySafeHTTPError(result) != (code == 429) {
			t.Fatalf("unsafe rejection policy for HTTP %d", code)
		}
	}
	ctx, o := Observe(context.Background())
	observe(ctx, Finished{PhysicalCallID: "retained"}, false)
	if !errors.Is(o.Err(), ErrOutcomeUnknown) {
		t.Fatal("unknown sentinel missing")
	}
}
