package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// resolveStubDataSourceService captures the resolve request and returns a canned
// result or error, so the handler contract can be tested without a connector.
type resolveStubDataSourceService struct {
	stubDataSourceService
	resolve    func(context.Context, string, types.ResourceTargetRequest) (*types.ResourceTargetResolution, error)
	lastReq    types.ResourceTargetRequest
	lastDsID   string
	resolveHit bool
}

func (s *resolveStubDataSourceService) ResolveResourceTargets(
	ctx context.Context, dsID string, req types.ResourceTargetRequest,
) (*types.ResourceTargetResolution, error) {
	s.resolveHit = true
	s.lastDsID = dsID
	s.lastReq = req
	return s.resolve(ctx, dsID, req)
}

func newResolveTestRouter(h *DataSourceHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(errorCapture())
	r.Use(func(c *gin.Context) {
		if tenantID, ok := c.Request.Context().Value(types.TenantIDContextKey).(uint64); ok {
			c.Set(types.TenantIDContextKey.String(), tenantID)
		}
		c.Next()
	})
	r.POST("/datasource/:id/resources/resolve", h.ResolveResources)
	return r
}

func resolveTestHandler(svc *resolveStubDataSourceService) *DataSourceHandler {
	return NewDataSourceHandler(svc, &stubKBServiceForDS{
		getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
		},
	})
}

func ownedDataSourceStub(
	_ context.Context, _ string, _ types.ResourceTargetRequest,
) (*types.ResourceTargetResolution, error) {
	return &types.ResourceTargetResolution{}, nil
}

func TestResolveResources_ReturnsOnlyNamedTargets(t *testing.T) {
	svc := &resolveStubDataSourceService{
		stubDataSourceService: stubDataSourceService{
			getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
				return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
			},
		},
		resolve: func(
			_ context.Context, _ string, _ types.ResourceTargetRequest,
		) (*types.ResourceTargetResolution, error) {
			return &types.ResourceTargetResolution{
				Resources: []types.Resource{
					{ExternalID: "spaceA", Name: "Team A Wiki", Type: "wiki_space", ScopeType: "space"},
				},
			}, nil
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/datasource/ds1/resources/resolve",
		strings.NewReader(`{"input":"https://company.feishu.cn/wiki/settings/spaceA"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req = withDSCtx(req, 1)
	newResolveTestRouter(resolveTestHandler(svc)).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"external_id":"spaceA"`) || !strings.Contains(body, `"scope_type":"space"`) {
		t.Fatalf("unexpected body: %s", body)
	}
	if strings.Contains(body, "spaceB") {
		t.Fatalf("response disclosed another space: %s", body)
	}
	if svc.lastReq.Input != "https://company.feishu.cn/wiki/settings/spaceA" {
		t.Fatalf("input was not forwarded: %+v", svc.lastReq)
	}
}

func TestResolveResources_RejectsOversizedInput(t *testing.T) {
	svc := &resolveStubDataSourceService{
		stubDataSourceService: stubDataSourceService{
			getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
				return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
			},
		},
		resolve: ownedDataSourceStub,
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/datasource/ds1/resources/resolve",
		strings.NewReader(`{"input":"`+strings.Repeat("a", datasource.MaxResolveResourceInputLength+1)+`"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req = withDSCtx(req, 1)
	newResolveTestRouter(resolveTestHandler(svc)).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.resolveHit {
		t.Fatal("an oversized request must not reach the service")
	}
}

func TestResolveResources_ErrorStatusAndSafeMessage(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
	}{
		{
			name: "ambiguous request",
			err:  datasource.ErrResourceTargetQueryAmbiguous,
			// Exactly one mode must be supplied; a client error.
			wantStatus:  http.StatusBadRequest,
			wantMessage: "provide exactly one of input or resource_ids",
		},
		{
			name: "invalid link",
			err: &datasource.ResourceTargetError{
				Reason: "invalid",
				Err:    datasource.ErrResourceTargetInvalid,
			},
			wantStatus:  http.StatusBadRequest,
			wantMessage: "the target is not a valid Feishu wiki space or node link",
		},
		{
			name: "inaccessible target",
			err: &datasource.ResourceTargetError{
				Reason: "forbidden",
				Err:    datasource.ErrResourceTargetUnavailable,
			},
			wantStatus:  http.StatusForbidden,
			wantMessage: "the target is unavailable to the platform application",
		},
		{
			name:        "platform app not configured",
			err:         core.ErrSystemFeishuAppNotConfigured,
			wantStatus:  http.StatusServiceUnavailable,
			wantMessage: "platform Feishu application is not configured",
		},
		{
			name:        "platform app disabled",
			err:         core.ErrSystemFeishuAppDisabled,
			wantStatus:  http.StatusServiceUnavailable,
			wantMessage: "platform Feishu application is disabled for data sources",
		},
		{
			name:        "platform app unavailable",
			err:         core.ErrSystemFeishuAppUnavailable,
			wantStatus:  http.StatusServiceUnavailable,
			wantMessage: "platform Feishu application is unavailable",
		},
		{
			// A provider that answers with an unconfirmed identity is an upstream
			// fault, not a verdict about the target; clients must not read it as
			// "forbidden" and drop a selection that may well be valid.
			name:        "unconfirmed provider identity",
			err:         fmt.Errorf("get wiki space: %w", core.ErrWikiIdentityUnconfirmed),
			wantStatus:  http.StatusServiceUnavailable,
			wantMessage: "the provider returned an unconfirmed identity for the target",
		},
		{
			name:        "unsupported mode",
			err:         datasource.ErrResourceTargetModeUnsupported,
			wantStatus:  http.StatusForbidden,
			wantMessage: "target resolution requires a Feishu wiki data source bound to the platform application",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &resolveStubDataSourceService{
				stubDataSourceService: stubDataSourceService{
					getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
						return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
					},
				},
				resolve: func(
					context.Context, string, types.ResourceTargetRequest,
				) (*types.ResourceTargetResolution, error) {
					return nil, tt.err
				},
			}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(
				http.MethodPost,
				"/datasource/ds1/resources/resolve",
				strings.NewReader(`{"input":"spaceA"}`),
			)
			req.Header.Set("Content-Type", "application/json")
			req = withDSCtx(req, 1)
			newResolveTestRouter(resolveTestHandler(svc)).ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d body=%s", w.Code, tt.wantStatus, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tt.wantMessage) {
				t.Fatalf("body %s does not contain %q", w.Body.String(), tt.wantMessage)
			}
		})
	}
}

func TestResolveResources_ProviderDetailNeverEchoed(t *testing.T) {
	svc := &resolveStubDataSourceService{
		stubDataSourceService: stubDataSourceService{
			getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
				return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
			},
		},
		resolve: func(context.Context, string, types.ResourceTargetRequest) (*types.ResourceTargetResolution, error) {
			return nil, &datasource.ResourceTargetError{
				Reason: "unknown",
				Err: errors.New(
					"feishu api request failed code=131006 app_secret=super-secret space=Team B Wiki",
				),
			}
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/datasource/ds1/resources/resolve",
		strings.NewReader(`{"input":"spaceA"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req = withDSCtx(req, 1)
	newResolveTestRouter(resolveTestHandler(svc)).ServeHTTP(w, req)

	body := w.Body.String()
	for _, forbidden := range []string{"super-secret", "Team B Wiki", "131006"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("response leaked %q: %s", forbidden, body)
		}
	}
}

func TestResolveResources_RequiresOwnedDataSource(t *testing.T) {
	svc := &resolveStubDataSourceService{
		stubDataSourceService: stubDataSourceService{
			getDataSource: func(context.Context, string) (*types.DataSource, error) {
				return nil, datasource.ErrDataSourceNotFound
			},
		},
		resolve: ownedDataSourceStub,
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/datasource/ds1/resources/resolve",
		strings.NewReader(`{"input":"spaceA"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req = withDSCtx(req, 1)
	newResolveTestRouter(resolveTestHandler(svc)).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.resolveHit {
		t.Fatal("an unowned data source must not reach the resolver")
	}
}

func TestResolveResources_Unauthorized(t *testing.T) {
	svc := &resolveStubDataSourceService{resolve: ownedDataSourceStub}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/datasource/ds1/resources/resolve",
		strings.NewReader(`{"input":"spaceA"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newResolveTestRouter(resolveTestHandler(svc)).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.resolveHit {
		t.Fatal("an unauthenticated request must not reach the resolver")
	}
}
