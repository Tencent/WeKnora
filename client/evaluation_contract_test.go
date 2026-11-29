package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func evaluationClient(body string, check func(*http.Request)) *Client {
	return NewClient("https://example.test", WithTransport(tagTransport(func(r *http.Request) (*http.Response, error) {
		check(r)
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(body)),
		}, nil
	})))
}

func TestStartEvaluationUsesKnowledgeBaseAndReadsNestedTask(t *testing.T) {
	c := evaluationClient(`{"success":true,"data":{"task":{"id":"eval-1","dataset_id":"dataset-1",
  "status":0,"start_time":"2026-11-29T00:00:00Z","total":4,"finished":0},"params":{}}}`,
		func(r *http.Request) {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["knowledge_base_id"] != "kb-1" {
				t.Errorf("knowledge_base_id=%q, want kb-1", body["knowledge_base_id"])
			}
		})
	var request EvaluationRequest
	if err := json.Unmarshal([]byte(`{"dataset_id":"dataset-1","knowledge_base_id":"kb-1","chat_id":"chat-1"}`),
		&request); err != nil {
		t.Fatal(err)
	}
	task, err := c.StartEvaluation(context.Background(), &request)
	if err != nil {
		t.Fatal(err)
	}
	if task.ID != "eval-1" || task.Status != "pending" || task.DatasetID != "dataset-1" {
		t.Fatalf("task=%+v, want eval-1/pending/dataset-1", task)
	}
}

func TestGetEvaluationResultReadsNestedStatusProgressAndMetrics(t *testing.T) {
	c := evaluationClient(`{"success":true,"data":{"task":{"id":"eval-1","status":1,"total":4,"finished":2},
 "metric":{"retrieval_metrics":{"precision":0.8,"mrr":0.6},"generation_metrics":{"bleu1":0.4}}}}`,
		func(r *http.Request) {
			if r.URL.Query().Get("task_id") != "eval-1" {
				t.Errorf("query=%s", r.URL.RawQuery)
			}
		})
	result, err := c.GetEvaluationResult(context.Background(), "eval-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.TaskID != "eval-1" || result.Status != "running" || result.Progress != 50 || result.TotalQueries != 4 {
		t.Fatalf("result=%+v", result)
	}
	if result.Metrics["precision"] != 0.8 || result.Metrics["mrr"] != 0.6 || result.Metrics["bleu1"] != 0.4 {
		t.Fatalf("metrics=%v", result.Metrics)
	}
}

func TestEvaluationTerminalStatesAndLegacyResponses(t *testing.T) {
	for _, tc := range []struct {
		body     string
		status   string
		progress int
		message  string
	}{
		{`{"task":{"id":"eval","status":2,"total":4,"finished":4}}`, "completed", 100, ""},
		{
			`{"task":{"id":"eval","status":3,"err_msg":"model unavailable","total":4,"finished":1}}`,
			"failed", 25, "model unavailable",
		},
		{`{"task_id":"eval","status":"completed","progress":100,"metrics":{"mrr":0.5}}`, "completed", 100, ""},
	} {
		t.Run(tc.status+tc.message, func(t *testing.T) {
			c := evaluationClient(`{"success":true,"data":`+tc.body+`}`, func(_ *http.Request) {})
			result, err := c.GetEvaluationResult(context.Background(), "eval")
			if err != nil {
				t.Fatal(err)
			}
			if result.TaskID != "eval" || result.Status != tc.status ||
				result.Progress != tc.progress || result.ErrorMsg != tc.message {
				t.Fatalf("result=%+v", result)
			}
		})
	}
	var legacy EvaluationTaskResponse
	if err := json.Unmarshal([]byte(`{"success":true,"data":{"id":"old","status":"running","progress":10}}`),
		&legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Data.ID != "old" || legacy.Data.Progress != 10 {
		t.Fatalf("legacy=%+v", legacy)
	}
}
