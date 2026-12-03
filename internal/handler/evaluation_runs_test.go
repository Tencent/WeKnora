package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type evaluationRunHTTPStub struct {
	interfaces.EvaluationService
	interfaces.EvaluationCenter
	revision string
}

func (s *evaluationRunHTTPStub) StartEvaluationRun(
	_ context.Context,
	r interfaces.EvaluationRunRequest,
) (*interfaces.EvaluationRunView, error) {
	s.revision = r.EngineRevision
	return &interfaces.EvaluationRunView{}, nil
}

func TestEvaluationRunHTTPValidationAndTrustedRevision(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &evaluationRunHTTPStub{}
	h := &EvaluationHandler{evaluationService: stub}
	r := gin.New()
	r.POST("/runs", h.StartEvaluationRun)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"engine_revision":"forged"}`, 202},
		{`{"unknown":"PRIVATE_SECRET"}`, 400},
		{`{} {}`, 400},
		{strings.Repeat(" ", 16<<10) + "{}", 400},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/runs", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code)
		require.NotContains(t, w.Body.String(), "PRIVATE_SECRET")
	}
	require.Equal(t, CommitID, stub.revision)
}
