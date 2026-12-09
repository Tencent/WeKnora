package native

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type fakeListAuth struct {
	ids   []string
	allow bool
}

func (a *fakeListAuth) Scope(context.Context, string) ([]string, error) {
	return append([]string(nil), a.ids...), nil
}
func (a *fakeListAuth) Check(context.Context, string, string) (bool, error) { return a.allow, nil }

func TestListScopeBindingAndRecheck(t *testing.T) {
	gin.SetMode(gin.TestMode)
	auth := &fakeListAuth{ids: []string{"allowed"}, allow: true}
	guard := NewListGuard(auth)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1)))
		c.Next()
	})
	router.GET("/kb/:id", guard.KnowledgeBase("id"), func(c *gin.Context) {
		ids, err := ListScopeIDs(c.Request.Context(), 1, "kb")
		if err != nil || len(ids) != 1 || ids[0] != "allowed" {
			t.Fatalf("scope %#v %v", ids, err)
		}
		if _, err := ListScopeIDs(c.Request.Context(), 2, "kb"); err == nil {
			t.Error("scope accepted wrong tenant")
		}
		if _, present, err := OptionalListScopeIDs(c.Request.Context(), 2, "kb"); !present || err == nil {
			t.Error("optional scope accepted wrong tenant")
		}
		if ids, present, err := OptionalListScopeIDs(c.Request.Context(), 1, "kb"); !present || err != nil ||
			len(ids) != 1 {
			t.Error("optional scope failed to return valid scope")
		}
		rows := []*types.Knowledge{{ID: "allowed", TenantID: 1, KnowledgeBaseID: "kb"}}
		if err := RecheckList(c.Request.Context(), 1, "kb", rows); err != nil {
			t.Errorf("valid rows: %v", err)
		}
		auth.allow = false
		if err := RecheckList(c.Request.Context(), 1, "kb", rows); err == nil {
			t.Error("revoked document accepted")
		}
		auth.allow = true
		auth.ids = nil
		if err := RecheckList(c.Request.Context(), 1, "kb", rows); err == nil {
			t.Error("changed scope accepted")
		}
		c.Status(200)
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/kb/kb", nil))
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	if _, err := ListScopeIDs(context.Background(), 1, "kb"); err == nil {
		t.Fatal("missing scope accepted")
	}
	if _, present, err := OptionalListScopeIDs(context.Background(), 1, "kb"); present || err != nil {
		t.Fatal("unscoped internal caller was rejected")
	}
}
