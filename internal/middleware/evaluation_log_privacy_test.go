package middleware

import (
	"bytes"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEvaluationHTTPDiagnosticsExcludePrivateMaterial(t *testing.T) {
	for _, path := range []string{
		"/api/v1/evaluation/datasets", "/api/v1/evaluation/runs/run-id",
		"/api/v1/evaluation/unknown/private-document-name",
	} {
		t.Run(path, func(t *testing.T) {
			const canary = "SYNTHETIC_EVALUATION_QUESTION_EVIDENCE_CANARY"
			var output bytes.Buffer
			logger.SetOutput(&output)
			defer logger.SetOutput(os.Stdout)
			g := gin.New()
			g.ContextWithFallback = true
			g.Use(RequestID(), Logger())
			g.NoRoute(func(c *gin.Context) {
				body, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				require.Contains(t, string(body), canary)
				logger.Errorf(c.Request.Context(), "provider echoed %s", canary)
				_ = c.Error(errors.New(canary))
				c.JSON(403, gin.H{"question": canary})
			})
			r := httptest.NewRequest("POST", path+"?question="+canary, strings.NewReader(canary))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Request-ID", canary)
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			require.Equal(t, 403, w.Code)
			require.Contains(t, w.Body.String(), canary, "authorized response semantics must survive")
			require.NotContains(t, output.String(), canary)
			require.NotContains(t, output.String(), "private-document-name")
			require.Contains(t, output.String(), "evaluation request")
		})
	}
}
