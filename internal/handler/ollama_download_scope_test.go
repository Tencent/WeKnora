package handler

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOllamaTasksWorkspace(t *testing.T) {
	tasksMutex.Lock()
	old := downloadTasks
	downloadTasks = map[string]*DownloadTask{"own": {ID: "own", TenantID: 7}, "other": {ID: "other", TenantID: 8}}
	tasksMutex.Unlock()
	defer func() { tasksMutex.Lock(); downloadTasks = old; tasksMutex.Unlock() }()
	h := &InitializationHandler{}
	for _, id := range []string{"", "own", "other"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
		c.Request = httptest.NewRequestWithContext(ctx, "GET", "/", nil)
		if id == "" {
			h.ListDownloadTasks(c)
		} else {
			c.Params = gin.Params{{Key: "taskId", Value: id}}
			h.GetDownloadProgress(c)
		}
		require.NotContains(t, w.Body.String(), "other")
		if id == "other" {
			require.NotEmpty(t, c.Errors)
		} else {
			require.Contains(t, w.Body.String(), "own")
		}
	}
}
