package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type stubCreateWikiPageService struct {
	interfaces.WikiPageService
	createPage func(ctx context.Context, page *types.WikiPage) (*types.WikiPage, error)
}

func (s *stubCreateWikiPageService) CreatePage(
	ctx context.Context, page *types.WikiPage,
) (*types.WikiPage, error) {
	return s.createPage(ctx, page)
}

func newWikiCreateTestRouter(wikiSvc interfaces.WikiPageService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Next()
	})
	h := &WikiPageHandler{wikiService: wikiSvc, kbService: &stubWikiKBService{}}
	r.POST("/knowledgebase/:kb_id/wiki/pages", h.CreatePage)
	return r
}

func TestWikiCreatePageErrorMapping(t *testing.T) {
	cases := []struct {
		name          string
		body          string
		serviceErr    error
		wantStatus    int
		wantError     string
		expectService bool
		forbidSubstr  []string
	}{
		{
			name:          "duplicate slug returns 409 without raw SQL leak",
			body:          `{"slug":"test-page","title":"Test Page","content":"hello"}`,
			serviceErr:    fmt.Errorf("create wiki page: %w", repository.ErrWikiPageAlreadyExists),
			wantStatus:    http.StatusConflict,
			wantError:     repository.ErrWikiPageAlreadyExists.Error(),
			expectService: true,
			forbidSubstr:  []string{"SQLSTATE", "idx_wiki_pages_kb_slug"},
		},
		{
			name:          "empty or whitespace slug returns 400 before service call",
			body:          `{"slug":"   ","title":"Test Page","content":"hello"}`,
			wantStatus:    http.StatusBadRequest,
			wantError:     "wiki page slug is required",
			expectService: false,
		},
		{
			name:          "missing folder returns 404",
			body:          `{"slug":"test-page","title":"Test Page","folder_id":"missing"}`,
			serviceErr:    repository.ErrWikiFolderNotFound,
			wantStatus:    http.StatusNotFound,
			wantError:     repository.ErrWikiFolderNotFound.Error(),
			expectService: true,
		},
		{
			name:          "unexpected internal error returns 500",
			body:          `{"slug":"test-page","title":"Test Page","content":"hello"}`,
			serviceErr:    errors.New("db connection reset"),
			wantStatus:    http.StatusInternalServerError,
			wantError:     "db connection reset",
			expectService: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			wikiSvc := &stubCreateWikiPageService{
				createPage: func(_ context.Context, page *types.WikiPage) (*types.WikiPage, error) {
					called = true
					if tc.serviceErr != nil {
						return nil, tc.serviceErr
					}
					return page, nil
				},
			}

			w := httptest.NewRecorder()
			req := httptest.NewRequest(
				http.MethodPost,
				"/knowledgebase/kb1/wiki/pages",
				bytes.NewBufferString(tc.body),
			)
			req.Header.Set("Content-Type", "application/json")
			newWikiCreateTestRouter(wikiSvc).ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", w.Code, tc.wantStatus, w.Body.String())
			}
			if called != tc.expectService {
				t.Fatalf("CreatePage called = %t, want %t", called, tc.expectService)
			}

			var resp map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("invalid json response: %v (body=%s)", err, w.Body.String())
			}
			if resp["error"] != tc.wantError {
				t.Fatalf("error = %q, want %q", resp["error"], tc.wantError)
			}
			for _, forbid := range tc.forbidSubstr {
				if strings.Contains(w.Body.String(), forbid) {
					t.Fatalf("response body unexpectedly contains %q: %s", forbid, w.Body.String())
				}
			}
		})
	}
}
