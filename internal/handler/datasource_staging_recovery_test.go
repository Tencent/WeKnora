package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stagingRecoveryStub struct {
	stubDataSourceService
	requests int
}

func (*stagingRecoveryStub) StagingRecoveryPlan(
	context.Context,
	string,
	string,
) (*types.FeishuStagingRecoveryPlan, error) {
	return &types.FeishuStagingRecoveryPlan{}, nil
}

func (s *stagingRecoveryStub) RequestStagingRecovery(
	_ context.Context,
	source, resource, binding string,
	_ *types.KnowledgeProcessOverrides,
) (*types.FeishuDocumentReparseStatus, error) {
	s.requests++
	return &types.FeishuDocumentReparseStatus{ID: "accepted", State: "queued"}, nil
}

func (*stagingRecoveryStub) StagingRecoveryStatus(
	context.Context,
	string,
	string,
) (*types.FeishuDocumentReparseStatus, error) {
	return nil, nil
}

func TestStagingRecoveryHandlerRejectsIdentityInjectionAndForeignTenant(t *testing.T) {
	resource := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, body string
		tenant     uint64
		expected   int
	}{
		{"accepted", `{"binding_sha256":"` + strings.Repeat("b", 64) + `"}`, 1, 202},
		{"injected-root", `{"binding_sha256":"` + strings.Repeat("b", 64) + `","root_id":"forged"}`, 1, 400},
		{"injected-type", `{"binding_sha256":"` + strings.Repeat("b", 64) + `","file_type":"docx"}`, 1, 400},
		{"trailing-payload", `{"binding_sha256":"` + strings.Repeat("b", 64) + `"} {}`, 1, 400},
		{"missing-plan", `{}`, 1, 400},
		{"foreign", `{"binding_sha256":"` + strings.Repeat("b", 64) + `"}`, 2, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stagingRecoveryStub{
				stubDataSourceService: stubDataSourceService{
					getDataSource: func(context.Context, string) (*types.DataSource, error) {
						return &types.DataSource{ID: "source", TenantID: 1, KnowledgeBaseID: "kb"}, nil
					},
				},
			}
			kb := &stubKBServiceForDS{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
				return &types.KnowledgeBase{ID: "kb", TenantID: 1}, nil
			}}
			h := NewDataSourceHandler(svc, kb)
			router := newDataSourceTestRouter(h)
			router.POST("/datasource/:id/staging/:resource_id/retry", h.RetryStagingResource)
			req := httptest.NewRequest(
				http.MethodPost,
				"/datasource/source/staging/"+resource+"/retry",
				strings.NewReader(tc.body),
			)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, withDSCtx(req, tc.tenant))
			require.Equal(t, tc.expected, w.Code, w.Body.String())
			if tc.expected == 202 {
				require.Equal(t, 1, svc.requests)
			} else {
				require.Zero(t, svc.requests, "rejected inputs must not queue any recovery")
			}
		})
	}
}
