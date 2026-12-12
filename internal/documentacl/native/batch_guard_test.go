package native

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type batchTestChecker struct{ fail bool }

func (a batchTestChecker) Check(_ context.Context, _, id string) (bool, error) {
	if a.fail {
		return false, errors.New("offline")
	}
	return id == "allowed", nil
}

func (a batchTestChecker) CheckTransfer(ctx context.Context, kb, id string) (bool, error) {
	return a.Check(ctx, kb, id)
}

func TestBatchFilterAndFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	docs := []*types.Knowledge{
		{ID: "allowed", KnowledgeBaseID: "kb", TenantID: 1},
		{ID: "denied", KnowledgeBaseID: "kb", TenantID: 1},
	}
	if _, err := FilterBatch(context.Background(), docs); err == nil {
		t.Fatal("missing checker accepted")
	}
	guard := NewDocumentGuard(nil, nil, batchTestChecker{})
	r := gin.New()
	r.GET("/batch", guard.BatchContext(), func(c *gin.Context) {
		if ok, err := CheckBatchTransferIDs(c.Request.Context(), "kb", []string{"allowed"}); err != nil || !ok {
			t.Fatal("ordinary document transfer rejected")
		}
		if ok, err := CheckBatchTransferIDs(c.Request.Context(), "kb", []string{"allowed", "denied"}); err != nil ||
			ok {
			t.Fatal("restricted transfer accepted")
		}
		if _, err := CheckBatchTransferIDs(context.Background(), "kb", []string{"allowed"}); err == nil {
			t.Fatal("missing transfer checker accepted")
		}
		if ok, err := CheckBatchIDs(c.Request.Context(), "kb", []string{"allowed"}); err != nil || !ok {
			t.Fatal("allowed batch rejected")
		}
		if ok, err := CheckBatchIDs(c.Request.Context(), "kb", []string{"allowed", "denied"}); err != nil || ok {
			t.Fatal("partially denied batch accepted")
		}
		if _, err := CheckBatchIDs(context.Background(), "kb", []string{"allowed"}); err == nil {
			t.Fatal("missing checker accepted")
		}
		got, err := FilterBatch(c.Request.Context(), docs)
		if err != nil || len(got) != 1 || got[0].ID != "allowed" {
			t.Fatalf("filtered: %#v %v", got, err)
		}
		if _, err := FilterBatch(c.Request.Context(), []*types.Knowledge{nil}); err == nil {
			t.Fatal("invalid document accepted")
		}
		guard.check = batchTestChecker{fail: true}
		ctx := context.WithValue(c.Request.Context(), batchCheckerKey{}, guard.check)
		if got, err := FilterBatch(ctx, docs); err == nil || got != nil {
			t.Fatal("failure returned partial batch")
		}
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/batch", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status: %d", w.Code)
	}
}
