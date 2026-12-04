package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type defaultSourceService struct {
	interfaces.DataSourceService
	created *types.DataSource
}

func (s *defaultSourceService) CreateDataSource(_ context.Context, ds *types.DataSource) (*types.DataSource, error) {
	s.created = ds
	ds.ID = "created"
	return ds, nil
}

func TestNewDataSourceDefaultsPreserveExplicitSchedules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct{ name, extra, schedule, mode string }{
		{"omitted", "", "0 0 2 * * *", "incremental"},
		{"manual", `,"sync_schedule":""`, "", "incremental"},
		{"custom", `,"sync_schedule":"0 0 */6 * * *","sync_mode":"full"`, "0 0 */6 * * *", "full"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			body := `{"knowledge_base_id":"kb-1","name":"Source","type":"gitlab"` + tc.extra + `}`
			c.Request = httptest.NewRequest(http.MethodPost, "/datasource", strings.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(types.TenantIDContextKey.String(), uint64(1))
			svc := &defaultSourceService{}
			h := NewDataSourceHandler(svc, &stubFolderKBService{})
			h.CreateDataSource(c)
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			require.Equal(t, tc.schedule, svc.created.SyncSchedule)
			require.Equal(t, tc.mode, svc.created.SyncMode)
		})
	}
}
