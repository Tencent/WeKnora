package native

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type fakeHTTPManager struct {
	state   store.State
	err     error
	request aclservice.ManageUpdate
	updates int
}

func (m *fakeHTTPManager) Read(context.Context, int64, string, string) (store.State, error) {
	return m.state, m.err
}

func (m *fakeHTTPManager) Update(_ context.Context, r aclservice.ManageUpdate) (int64, error) {
	m.request = r
	m.updates++
	return 3, m.err
}

type fakeHTTPEffective struct {
	allowed bool
	err     error
}

func (f fakeHTTPEffective) Check(context.Context, string, string) (bool, error) {
	return f.allowed, f.err
}

func TestManagementHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := &fakeHTTPManager{}
	h := NewManagementHTTP(
		fakeKnowledgeReader{&types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}},
		manager,
		fakeHTTPEffective{allowed: true},
	)
	router := gin.New()
	group := router.Group("/api/v1/extensions/document-acl")
	h.Register(group)
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/v1/extensions/document-acl/documents/doc", nil))
	if get.Code != 200 || !strings.Contains(get.Body.String(), `"mode":"inherit"`) ||
		!strings.Contains(get.Body.String(), `"version":0`) {
		t.Fatalf("get: %d %s", get.Code, get.Body.String())
	}
	put := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPut,
		"/api/v1/extensions/document-acl/documents/doc",
		bytes.NewBufferString(`{"mode":"restricted","expected_version":2,"subjects":[{"type":"user","id":"alice"}]}`),
	)
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(put, request)
	if put.Code != 200 || manager.request.TenantID != 1 || manager.request.KnowledgeBaseID != "kb" ||
		manager.request.ExpectedVersion != 2 ||
		len(manager.request.Grants) != 1 ||
		manager.request.Grants[0].Type != policy.User {
		t.Fatalf("put: %d %s %#v", put.Code, put.Body.String(), manager.request)
	}
	manager.err = store.ErrConflict
	conflict := httptest.NewRecorder()
	router.ServeHTTP(
		conflict,
		httptest.NewRequest(
			http.MethodPut,
			"/api/v1/extensions/document-acl/documents/doc",
			strings.NewReader(`{"mode":"inherit","expected_version":2,"subjects":[]}`),
		),
	)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict: %d %s", conflict.Code, conflict.Body.String())
	}
	manager.err = aclservice.ErrManagementDenied
	denied := httptest.NewRecorder()
	router.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/api/v1/extensions/document-acl/documents/doc", nil))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("denied: %d %s", denied.Code, denied.Body.String())
	}
	manager.err = nil
	manager.state = store.State{Protected: true}
	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/extensions/document-acl/documents/doc", nil))
	if missing.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing policy: %d %s", missing.Code, missing.Body.String())
	}
	effective := httptest.NewRecorder()
	router.ServeHTTP(
		effective,
		httptest.NewRequest(http.MethodGet, "/api/v1/extensions/document-acl/documents/doc/effective", nil),
	)
	if effective.Code != 200 || !strings.Contains(effective.Body.String(), `"allowed":true`) {
		t.Fatalf("effective: %d %s", effective.Code, effective.Body.String())
	}
	h.effective = fakeHTTPEffective{err: apperrors.NewForbiddenError("native key scope denied")}
	keyDenied := httptest.NewRecorder()
	router.ServeHTTP(
		keyDenied,
		httptest.NewRequest(http.MethodGet, "/api/v1/extensions/document-acl/documents/doc/effective", nil),
	)
	if keyDenied.Code != http.StatusForbidden {
		t.Fatalf("native key scope denial: %d %s", keyDenied.Code, keyDenied.Body.String())
	}
	malformed := httptest.NewRecorder()
	router.ServeHTTP(
		malformed,
		httptest.NewRequest(
			http.MethodPut,
			"/api/v1/extensions/document-acl/documents/doc",
			strings.NewReader(`{"mode":"restricted"}`),
		),
	)
	if malformed.Code != http.StatusBadRequest {
		t.Fatalf("missing version: %d %s", malformed.Code, malformed.Body.String())
	}
	manager.err = errors.New("database unavailable")
	unavailable := httptest.NewRecorder()
	router.ServeHTTP(
		unavailable,
		httptest.NewRequest(http.MethodGet, "/api/v1/extensions/document-acl/documents/doc", nil),
	)
	if unavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable: %d %s", unavailable.Code, unavailable.Body.String())
	}
}

func TestRestrictedUpdateRequiresExplicitGrants(t *testing.T) {
	manager := &fakeHTTPManager{}
	h := NewManagementHTTP(
		fakeKnowledgeReader{&types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}},
		manager, fakeHTTPEffective{},
	)
	router := gin.New()
	h.Register(router.Group("/api/v1/extensions/document-acl"))
	for _, body := range []string{
		`{"mode":"restricted","expected_version":2}`,
		`{"mode":"restricted","expected_version":2,"subjects":null}`,
	} {
		invalid := httptest.NewRecorder()
		url := "/api/v1/extensions/document-acl/documents/doc"
		router.ServeHTTP(invalid, httptest.NewRequest(http.MethodPut, url, strings.NewReader(body)))
		if invalid.Code != http.StatusBadRequest || manager.updates != 0 {
			t.Fatalf("implicit empty grants: %d, writes: %d", invalid.Code, manager.updates)
		}
	}
}

func TestManagementRejectsChangedKnowledgeBase(t *testing.T) {
	manager := &fakeHTTPManager{}
	h := NewManagementHTTP(
		fakeKnowledgeReader{&types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "new"}},
		manager, fakeHTTPEffective{},
	)
	router := gin.New()
	h.Register(router.Group("/acl"))
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		w := httptest.NewRecorder()
		body := strings.NewReader(`{"mode":"inherit","expected_version":0,"subjects":[]}`)
		router.ServeHTTP(w, httptest.NewRequest(method, "/acl/documents/doc?expected_kb_id=old", body))
		if w.Code != http.StatusNotFound || manager.updates != 0 {
			t.Fatalf("%s after move: %d, writes: %d", method, w.Code, manager.updates)
		}
	}
}
