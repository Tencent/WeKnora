package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type stubFeishuSystemAppInfo struct {
	info types.DataSourceSystemAccountInfo
}

func (s *stubFeishuSystemAppInfo) DatasourceAppInfo(context.Context) types.DataSourceSystemAccountInfo {
	return s.info
}

type stubModeSwitchDataSourceService struct {
	stubDataSourceService
	switchMode func(ctx context.Context, id, mode string, credentials map[string]interface{}) (*types.DataSource, error)
}

func (s *stubModeSwitchDataSourceService) SwitchDataSourceCredentialMode(
	ctx context.Context,
	id string,
	mode string,
	credentials map[string]interface{},
) (*types.DataSource, error) {
	return s.switchMode(ctx, id, mode, credentials)
}

func TestSystemConfluenceCredentialsCannotBeMutated(t *testing.T) {
	svc := &stubDataSourceService{getDataSource: func(context.Context, string) (*types.DataSource, error) {
		return &types.DataSource{
			ID:              "managed",
			Type:            types.ConnectorTypeConfluence,
			KnowledgeBaseID: "kb",
			Config:          types.JSON(`{"settings":{"credential_source":"system"}}`),
		}, nil
	}}
	kb := &stubKBServiceForDS{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: "kb", TenantID: 1}, nil
	}}
	router := newDataSourceTestRouter(NewDataSourceHandler(svc, kb))
	h := NewDataSourceCredentialsHandler(svc, kb)
	router.PUT("/datasource/:id/credentials", h.Put)
	router.DELETE("/datasource/:id/credentials/:field", h.DeleteField)
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		path := "/datasource/managed/credentials"
		if method == http.MethodDelete {
			path += "/credentials"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{"credentials":{"password":"replacement"}}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, withDSCtx(req, 1))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d", method, w.Code)
		}
	}
}

func TestSystemFeishuCredentialsCannotBeMutated(t *testing.T) {
	for _, connType := range []string{types.ConnectorTypeFeishu, types.ConnectorTypeFeishuDrive} {
		t.Run(connType, func(t *testing.T) {
			svc := &stubDataSourceService{getDataSource: func(context.Context, string) (*types.DataSource, error) {
				return &types.DataSource{
					ID:              "feishu-sys",
					Type:            connType,
					KnowledgeBaseID: "kb",
					Config:          types.JSON(`{"settings":{"credential_source":"system"}}`),
				}, nil
			}}
			kb := &stubKBServiceForDS{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
				return &types.KnowledgeBase{ID: "kb", TenantID: 1}, nil
			}}
			router := newDataSourceTestRouter(NewDataSourceHandler(svc, kb))
			h := NewDataSourceCredentialsHandler(svc, kb)
			router.PUT("/datasource/:id/credentials", h.Put)
			router.DELETE("/datasource/:id/credentials/:field", h.DeleteField)

			for _, method := range []string{http.MethodPut, http.MethodDelete} {
				path := "/datasource/feishu-sys/credentials"
				if method == http.MethodDelete {
					path += "/credentials"
				}
				body := strings.NewReader(`{"credentials":{"app_id":"cli_x","app_secret":"sec"}}`)
				req := httptest.NewRequest(method, path, body)
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, withDSCtx(req, 1))
				if w.Code != http.StatusForbidden {
					t.Fatalf("%s %s: expected 403, got %d", connType, method, w.Code)
				}
			}
		})
	}
}

func TestGetAvailableConnectors_FeishuSystemAppMetadataAndLarkIsolation(t *testing.T) {
	svc := &stubDataSourceService{}
	kb := &stubKBServiceForDS{}
	h := NewDataSourceHandler(svc, kb).WithFeishuSystemAppInfo(&stubFeishuSystemAppInfo{
		info: types.DataSourceSystemAccountInfo{
			Enabled:     true,
			DisplayName: "文档小助手（CSBU知识库）",
		},
	})
	router := newDataSourceTestRouter(h)
	router.GET("/datasource/types", h.GetAvailableConnectors)

	req := httptest.NewRequest(http.MethodGet, "/datasource/types", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, withDSCtx(req, 1))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var connectors []struct {
		Type          string                             `json:"type"`
		SystemAccount *types.DataSourceSystemAccountInfo `json:"system_account"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &connectors); err != nil {
		t.Fatalf("unmarshal connectors: %v", err)
	}
	byType := make(map[string]*types.DataSourceSystemAccountInfo, len(connectors))
	for _, c := range connectors {
		byType[c.Type] = c.SystemAccount
	}
	for _, mainlandType := range []string{types.ConnectorTypeFeishu, types.ConnectorTypeFeishuDrive} {
		sa := byType[mainlandType]
		if sa == nil || !sa.Enabled || sa.DisplayName != "文档小助手（CSBU知识库）" {
			t.Fatalf("%s: unexpected system_account %+v", mainlandType, sa)
		}
	}
	for _, larkType := range []string{types.ConnectorTypeLark, types.ConnectorTypeLarkDrive} {
		if byType[larkType] != nil {
			t.Fatalf("%s: lark connector must not expose mainland system_account, got %+v", larkType, byType[larkType])
		}
	}
	if strings.Contains(w.Body.String(), "app_secret") {
		t.Fatalf("response must never expose secret fields: %s", w.Body.String())
	}
}

func TestSwitchCredentialModeHandler(t *testing.T) {
	kb := &stubKBServiceForDS{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: "kb", TenantID: 1}, nil
	}}

	t.Run("successful atomic mode switch", func(t *testing.T) {
		svc := &stubModeSwitchDataSourceService{
			stubDataSourceService: stubDataSourceService{
				getDataSource: func(context.Context, string) (*types.DataSource, error) {
					return &types.DataSource{
						ID:              "ds-1",
						Type:            types.ConnectorTypeFeishu,
						KnowledgeBaseID: "kb",
						Config:          types.JSON(`{"settings":{"credential_source":"system"}}`),
					}, nil
				},
			},
			switchMode: func(
				_ context.Context, id, mode string, creds map[string]interface{},
			) (*types.DataSource, error) {
				if id != "ds-1" || mode != "custom" || creds["app_id"] != "cli_user" {
					return nil, errors.New("unexpected input")
				}
				return &types.DataSource{
					ID:              id,
					Type:            types.ConnectorTypeFeishu,
					KnowledgeBaseID: "kb",
					Config:          types.JSON(`{"credentials":{"app_id":"cli_user","app_secret":"sec"}}`),
				}, nil
			},
		}
		router := newDataSourceTestRouter(NewDataSourceHandler(svc, kb))
		h := NewDataSourceCredentialsHandler(svc, kb)
		router.POST("/datasource/:id/credential-mode", h.SwitchMode)

		req := httptest.NewRequest(http.MethodPost, "/datasource/ds-1/credential-mode",
			strings.NewReader(`{"mode":"custom","credentials":{"app_id":"cli_user","app_secret":"sec"}}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, withDSCtx(req, 1))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), `"sec"`) || strings.Contains(w.Body.String(), "cli_user") {
			t.Fatalf("response leaked custom credentials: %s", w.Body.String())
		}
	})

	t.Run("maps forbidden and validation errors", func(t *testing.T) {
		svc := &stubModeSwitchDataSourceService{
			stubDataSourceService: stubDataSourceService{
				getDataSource: func(context.Context, string) (*types.DataSource, error) {
					return &types.DataSource{ID: "ds-1", Type: types.ConnectorTypeLark, KnowledgeBaseID: "kb"}, nil
				},
			},
			switchMode: func(
				_ context.Context, _ string, mode string, _ map[string]interface{},
			) (*types.DataSource, error) {
				if mode == "forbidden" {
					return nil, access.ErrForbidden
				}
				return nil, errors.New("lark does not support mode switching")
			},
		}
		router := newDataSourceTestRouter(NewDataSourceHandler(svc, kb))
		h := NewDataSourceCredentialsHandler(svc, kb)
		router.POST("/datasource/:id/credential-mode", func(c *gin.Context) {
			h.SwitchMode(c)
		})

		req := httptest.NewRequest(http.MethodPost, "/datasource/ds-1/credential-mode",
			strings.NewReader(`{"mode":"system"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, withDSCtx(req, 1))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on lark validation error, got %d", w.Code)
		}

		reqForb := httptest.NewRequest(http.MethodPost, "/datasource/ds-1/credential-mode",
			strings.NewReader(`{"mode":"forbidden"}`))
		reqForb.Header.Set("Content-Type", "application/json")
		wForb := httptest.NewRecorder()
		router.ServeHTTP(wForb, withDSCtx(reqForb, 1))
		if wForb.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on access.ErrForbidden, got %d", wForb.Code)
		}
	})
}
