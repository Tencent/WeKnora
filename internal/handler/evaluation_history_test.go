package handler

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type evaluationHistoryHTTPStub struct {
	evaluationRunHTTPStub
	before string
	calls  int
	err    error
}

func (s *evaluationHistoryHTTPStub) ListEvaluationRunsPage(
	_ context.Context, before string,
) ([]interfaces.EvaluationRunView, string, error) {
	s.calls++
	s.before = before
	return []interfaces.EvaluationRunView{}, "", s.err
}

func TestEvaluationHistoryHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &evaluationHistoryHTTPStub{}
	h := &EvaluationHandler{evaluationService: stub}
	r := gin.New()
	r.GET("/runs", h.ListEvaluationRuns)
	for _, tc := range []struct {
		before string
		status int
	}{
		{"", 200}, {uuid.NewString(), 200}, {"invalid", 400},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/runs?before="+tc.before, nil))
		require.Equal(t, tc.status, w.Code)
		if tc.status == 200 {
			require.Equal(t, tc.before, stub.before)
			require.Contains(t, w.Body.String(), `"next_cursor":""`)
		}
	}
	require.Equal(t, 2, stub.calls)
	stub.err = gorm.ErrRecordNotFound
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/runs?before="+uuid.NewString(), nil))
	require.Equal(t, 404, w.Code)
	require.JSONEq(t, `{"error":"Evaluation not found"}`, w.Body.String())
}

type evaluationLegacyHistoryHTTPStub struct {
	evaluationRunHTTPStub
	calls int
}

func (s *evaluationLegacyHistoryHTTPStub) ListEvaluationRuns(context.Context) ([]interfaces.EvaluationRunView, error) {
	s.calls++
	return []interfaces.EvaluationRunView{}, nil
}

func TestEvaluationHistoryHTTPLegacyCompatibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &evaluationLegacyHistoryHTTPStub{}
	h := &EvaluationHandler{evaluationService: stub}
	r := gin.New()
	r.GET("/runs", h.ListEvaluationRuns)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/runs", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"limit":100`)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/runs?before="+uuid.NewString(), nil))
	require.Equal(t, 400, w.Code)
	require.Equal(t, 1, stub.calls, "an old implementation must not silently repeat the first page")
}
