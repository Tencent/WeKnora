package native

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type derivedChecker struct {
	allow bool
	err   error
}

func (d *derivedChecker) Check(context.Context, string, string) (bool, error) { return d.allow, d.err }
func (d *derivedChecker) CheckKnowledgeBaseTransfer(context.Context, string) (bool, error) {
	return d.allow, d.err
}

func TestDerivedKnowledgeBaseGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	check := &derivedChecker{allow: true}
	guard := NewDocumentGuard(nil, nil, check)
	r := gin.New()
	r.GET("/kb/:id", guard.UnrestrictedKnowledgeBase("id"), func(c *gin.Context) { c.Status(http.StatusOK) })
	call := func() int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/kb/kb", nil))
		return w.Code
	}
	if got := call(); got != 200 {
		t.Fatalf("ordinary: %d", got)
	}
	check.allow = false
	if got := call(); got != 403 {
		t.Fatalf("restricted: %d", got)
	}
	check.err = errors.New("offline")
	if got := call(); got != 503 {
		t.Fatalf("unavailable: %d", got)
	}
}
