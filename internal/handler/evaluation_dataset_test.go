package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEvaluationDatasetHTTPValidationAndUnavailableStorage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &EvaluationHandler{}
	r := gin.New()
	r.POST("/datasets", h.ImportEvaluationDataset)
	r.GET("/datasets", h.ListEvaluationDatasets)
	r.GET("/datasets/:dataset_id/versions/:version", h.ExportEvaluationDataset)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/datasets", `{}`, 400},
		{"POST", "/datasets", `{"dataset_id":"default"}`, 400},
		{"POST", "/datasets", `{"dataset_id":"valid","questions_jsonl":"{}","corpus_jsonl":"{}"}`, 400},
		{"POST", "/datasets", `{"dataset_id":"valid","unknown":"PRIVATE_SECRET"}`, 400},
		{"POST", "/datasets", `{"dataset_id":"valid"} {}`, 400},
		{"GET", "/datasets?dataset_id=bad:name", "", 400},
		{"GET", "/datasets", "", 503},
		{"GET", "/datasets/valid/versions/short", "", 400},
		{"GET", "/datasets/valid/versions/" + strings.Repeat("a", 64), "", 503},
	} {
		t.Run(tc.method+tc.path+tc.body, func(t *testing.T) {
			w := httptest.NewRecorder()
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, request)
			require.Equal(t, tc.status, w.Code)
			require.NotContains(t, w.Body.String(), "PRIVATE_SECRET")
		})
	}
}
