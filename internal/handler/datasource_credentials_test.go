package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type dataSourceCredentialTestService struct {
	stubDataSourceService
	write func(context.Context, string)
}

func (s *dataSourceCredentialTestService) UpdateDataSourceCredentials(ctx context.Context, id string, _ map[string]interface{}) (*types.DataSource, error) {
	s.write(ctx, id)
	return &types.DataSource{ID: id, Type: types.ConnectorTypeIMA}, nil
}

func (s *dataSourceCredentialTestService) ClearDataSourceCredentials(ctx context.Context, id string) error {
	s.write(ctx, id)
	return nil
}

type dataSourceCredentialMemberLookup func(context.Context, string, types.Caller) (types.OrgMemberRole, bool, error)

func (f dataSourceCredentialMemberLookup) CheckMemberKB(ctx context.Context, id string, caller types.Caller) (types.OrgMemberRole, bool, error) {
	return f(ctx, id, caller)
}

func TestDataSourceCredentialsRequireKnowledgeBaseManagement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name         string
		callerTenant uint64
		execution    uint64
		sourceTenant uint64
		memberMode   bool
		memberRole   types.OrgMemberRole
		policyError  bool
		noPolicy     bool
		keyScope     []string
		want         int
	}{
		{name: "workspace admin on ordinary KB", callerTenant: 1, want: http.StatusOK},
		{name: "creator on member KB", callerTenant: 1, memberMode: true, memberRole: types.OrgRoleAdmin, want: http.StatusOK},
		{name: "viewer on member KB", callerTenant: 1, memberMode: true, memberRole: types.OrgRoleViewer, want: http.StatusForbidden},
		{name: "editor on member KB", callerTenant: 1, memberMode: true, memberRole: types.OrgRoleEditor, want: http.StatusForbidden},
		{name: "workspace admin without member grant", callerTenant: 1, memberMode: true, want: http.StatusForbidden},
		{name: "member policy unavailable", callerTenant: 1, memberMode: true, noPolicy: true, want: http.StatusForbidden},
		{name: "member policy lookup fails", callerTenant: 1, policyError: true, want: http.StatusForbidden},
		{name: "API key allows target KB", callerTenant: 1, keyScope: []string{"kb"}, want: http.StatusOK},
		{name: "API key excludes target KB", callerTenant: 1, keyScope: []string{"other"}, want: http.StatusForbidden},
		{name: "different workspace", callerTenant: 2, want: http.StatusNotFound},
		{name: "source points to a different workspace KB", callerTenant: 2, sourceTenant: 2, want: http.StatusForbidden},
		{name: "execution tenant cannot replace caller", callerTenant: 2, execution: 1, want: http.StatusForbidden},
		{name: "missing workspace", want: http.StatusBadRequest},
	}
	for _, tt := range tests {
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			t.Run(tt.name+"/"+method, func(t *testing.T) {
				caller := types.Caller{TenantID: tt.callerTenant, UserID: "signed-in-user", Role: types.TenantRoleAdmin}
				writes := 0
				sourceTenant := tt.sourceTenant
				if sourceTenant == 0 {
					sourceTenant = 1
				}
				svc := &dataSourceCredentialTestService{
					stubDataSourceService: stubDataSourceService{
						getDataSource: func(context.Context, string) (*types.DataSource, error) {
							return &types.DataSource{ID: "ds", TenantID: sourceTenant, KnowledgeBaseID: "kb"}, nil
						},
					},
					write: func(ctx context.Context, id string) {
						tenant, _ := types.TenantIDFromContext(ctx)
						if id != "ds" || types.CallerFromContext(ctx) != caller || tenant != caller.TenantID {
							t.Fatalf("write received wrong source or request scope: id=%q tenant=%d", id, tenant)
						}
						writes++
					},
				}
				kbs := &stubKBServiceForDS{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
					return &types.KnowledgeBase{ID: "kb", TenantID: 1, MemberSharingEnabled: tt.memberMode}, nil
				}}
				h := NewDataSourceCredentialsHandler(svc, kbs)
				router := gin.New()
				router.Use(errorCapture(), func(c *gin.Context) {
					c.Set(types.TenantIDContextKey.String(), uint64(1))
					c.Next()
				})
				router.PUT("/datasource/:id/credentials", h.Put)
				router.DELETE("/datasource/:id/credentials/:field", h.DeleteField)

				path, want := "/datasource/ds/credentials", tt.want
				if method == http.MethodDelete {
					path += "/credentials"
					if want == http.StatusOK {
						want = http.StatusNoContent
					}
				}
				req := httptest.NewRequest(method, path, strings.NewReader(`{"credentials":{"api_key":"test-key"}}`))
				ctx := types.WithCaller(req.Context(), caller)
				execution := tt.execution
				if execution == 0 {
					execution = caller.TenantID
				}
				ctx = types.WithExecutionTenant(ctx, execution)
				if !tt.noPolicy {
					ctx = access.WithKBMemberPolicyLookup(ctx, dataSourceCredentialMemberLookup(
						func(_ context.Context, id string, got types.Caller) (types.OrgMemberRole, bool, error) {
							if id != "kb" || got != caller {
								t.Fatalf("policy received wrong resource or caller: id=%q caller=%+v", id, got)
							}
							if tt.policyError {
								return "", false, errors.New("member policy unavailable")
							}
							return tt.memberRole, tt.memberMode, nil
						}))
				}
				if tt.keyScope != nil {
					ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{KnowledgeBaseIDs: tt.keyScope})
				}
				response := httptest.NewRecorder()
				router.ServeHTTP(response, req.WithContext(ctx))
				if response.Code != want || (want < 300 && writes != 1) || (want >= 400 && writes != 0) {
					t.Fatalf("status=%d want=%d writes=%d body=%s", response.Code, want, writes, response.Body)
				}
			})
		}
	}
}
