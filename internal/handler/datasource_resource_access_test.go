package handler

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type resourceProbeService struct {
	interfaces.DataSourceService
	calls int
	fail  bool
}

func (s *resourceProbeService) GetDataSource(context.Context, string) (*types.DataSource, error) {
	return &types.DataSource{ID: "source", TenantID: 1, KnowledgeBaseID: "kb"}, nil
}

func (s *resourceProbeService) ProbeDataSourceResourceAccess(
	context.Context, string, []string,
) (*types.DataSourceResourceAccessReport, error) {
	s.calls++
	if s.fail {
		return nil, errors.New("secret-ticket http://internal/private")
	}
	return &types.DataSourceResourceAccessReport{
		AllMetadataVerified: true,
		Checks: []types.DataSourceResourceAccessCheck{{
			Index: 0, MetadataVerified: true, ContentAccess: "not_checked",
		}},
	}, nil
}

type resourceProbeKB struct {
	interfaces.KnowledgeBaseService
	tenant uint64
}

func (s resourceProbeKB) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: "kb", TenantID: s.tenant}, nil
}

func TestResourceAccessProbeHandlerScopesAndRedaction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name        string
		tenant      uint64
		body        string
		fail        bool
		want, calls int
	}{
		{"ok", 1, `{"resource_ids":["space"]}`, false, 200, 1},
		{"cross-tenant", 2, `{"resource_ids":["space"]}`, false, 403, 0},
		{"invalid", 1, `{"resource_ids":[]}`, false, 400, 0},
		{"redact", 1, `{"resource_ids":["space"]}`, true, 400, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &resourceProbeService{fail: tc.fail}
			h := NewDataSourceHandler(svc, resourceProbeKB{tenant: tc.tenant})
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
			c.Request = httptest.NewRequest("POST", "/", strings.NewReader(tc.body)).WithContext(ctx)
			c.Set(types.TenantIDContextKey.String(), uint64(1))
			c.Params = gin.Params{{Key: "id", Value: "source"}}
			h.ProbeResourceAccess(c)
			require.Equal(t, tc.want, w.Code)
			require.Equal(t, tc.calls, svc.calls)
			require.NotContains(t, w.Body.String(), "secret-ticket")
			require.NotContains(t, w.Body.String(), "internal/private")
		})
	}
}
