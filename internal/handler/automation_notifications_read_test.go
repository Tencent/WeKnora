package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/middleware"
)

// A body that fails to bind is not the "mark everything read" request the empty
// body represents: reporting it as one cleared every unread notification with a
// 200. The handler must reject before it reaches the service - the nil service
// here makes an accidental call panic, which gin.Recovery turns into a 500, so
// the 400 assertion also proves the service was never touched.
func TestMarkNotificationsReadRejectsMalformedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery(), middleware.ErrorHandler())
	router.POST("/notifications/read", (&AutomationHandler{}).MarkNotificationsRead)

	for _, body := range []string{
		`{"ids": 1}`,
		`{"ids": "abc"}`,
		`{"ids": [1, 2]}`,
		`{"ids": ["ok", 2]}`,
		`not json at all`,
		`{"ids": ["a"]`,
	} {
		t.Run(body, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/notifications/read", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}
