package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// serverContractTransport answers like the server's handlers do for the
// routes below: the request field names, response shapes and paths are the
// ones in internal/handler/initialization.go, internal/handler/chunk.go and
// internal/router/routes_knowledge.go.
func serverContractTransport(t *testing.T) http.RoundTripper {
	t.Helper()
	respond := func(status int, body string) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	}
	return tagTransport(func(req *http.Request) (*http.Response, error) {
		var body map[string]json.RawMessage
		if req.Body != nil {
			_ = json.NewDecoder(req.Body).Decode(&body)
		}
		switch req.Method + " " + req.URL.Path {
		case "POST /api/v1/initialization/ollama/models/check":
			return respond(http.StatusOK, `{"success":true,"data":{"models":{"qwen3:8b":true,"bge-m3":false}}}`)
		case "POST /api/v1/initialization/ollama/models/download":
			if _, ok := body["modelName"]; !ok {
				return respond(http.StatusBadRequest, `{"success":false,"error":{"message":"modelName is required"}}`)
			}
			return respond(http.StatusOK,
				`{"success":true,"data":{"id":"task-1","modelName":"qwen3:8b","status":"pending"}}`)
		case "POST /api/v1/initialization/remote/check",
			"POST /api/v1/initialization/embedding/test",
			"POST /api/v1/initialization/rerank/check":
			return respond(http.StatusOK, `{"success":true,"data":{"available":true,"message":"ok"}}`)
		case "POST /api/v1/initialization/multimodal/test":
			return respond(http.StatusOK, `{"success":true,"data":{"success":true,"message":"ok"}}`)
		case "DELETE /api/v1/chunks/by-id/chunk-1/questions":
			if _, ok := body["question_id"]; !ok {
				return respond(http.StatusBadRequest, `{"success":false,"error":{"message":"question_id is required"}}`)
			}
			return respond(http.StatusOK, `{"success":true,"message":"Generated question deleted"}`)
		}
		return respond(http.StatusNotFound, `404 page not found`)
	})
}

func TestOllamaModelCallsMatchServerContract(t *testing.T) {
	c := NewClient("https://example.test", WithTransport(serverContractTransport(t)))
	ctx := context.Background()

	models, err := c.CheckOllamaModels(ctx, []string{"qwen3:8b", "bge-m3"})
	if err != nil {
		t.Fatalf("CheckOllamaModels: %v", err)
	}
	if !models["qwen3:8b"] || models["bge-m3"] || len(models) != 2 {
		t.Fatalf("CheckOllamaModels = %v, want qwen3:8b=true bge-m3=false", models)
	}

	task, err := c.DownloadOllamaModel(ctx, "qwen3:8b")
	if err != nil {
		t.Fatalf("DownloadOllamaModel: %v", err)
	}
	if task == nil || task.ID != "task-1" {
		t.Fatalf("DownloadOllamaModel = %+v, want task-1", task)
	}
}

func TestModelCheckResultReportsAvailableModels(t *testing.T) {
	c := NewClient("https://example.test", WithTransport(serverContractTransport(t)))
	checks := map[string]func(context.Context, map[string]string) (*ModelCheckResult, error){
		"CheckRemoteModel":       c.CheckRemoteModel,
		"TestEmbeddingModel":     c.TestEmbeddingModel,
		"CheckRerankModel":       c.CheckRerankModel,
		"TestMultimodalFunction": c.TestMultimodalFunction,
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			result, err := check(context.Background(), map[string]string{"modelName": "m"})
			if err != nil {
				t.Fatal(err)
			}
			if result == nil || !result.Success || result.Message != "ok" {
				t.Fatalf("result = %+v, want Success=true Message=ok", result)
			}
		})
	}
}

func TestDeleteGeneratedQuestionUsesServerRoute(t *testing.T) {
	c := NewClient("https://example.test", WithTransport(serverContractTransport(t)))
	if err := c.DeleteGeneratedQuestion(context.Background(), "chunk-1", "q-1"); err != nil {
		t.Fatalf("DeleteGeneratedQuestion: %v", err)
	}
}
