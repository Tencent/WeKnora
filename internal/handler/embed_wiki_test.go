package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type wikiEmbedSvc struct {
	interfaces.EmbedChannelService
	page func(context.Context, *types.EmbedChannel, string, string) (*types.WikiPage, error)
}

func (s *wikiEmbedSvc) EmbedWikiPage(
	ctx context.Context, ch *types.EmbedChannel, kbID, slug string,
) (*types.WikiPage, error) {
	return s.page(ctx, ch, kbID, slug)
}

func newEmbedWikiCtx(ch *types.EmbedChannel, kbID, slug string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/knowledgebase/"+kbID+"/wiki/pages/"+slug, nil)
	c.Params = gin.Params{
		{Key: "kb_id", Value: kbID},
		{Key: "slug", Value: "/" + slug},
	}
	if ch != nil {
		ctx := context.WithValue(c.Request.Context(), types.EmbedChannelContextKey, ch)
		c.Request = c.Request.WithContext(ctx)
	}
	return c, w
}

func TestGetEmbedWikiPageSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, kbID, slug string) (*types.WikiPage, error) {
				return &types.WikiPage{
					ID: "page-1", TenantID: ch.TenantID, KnowledgeBaseID: kbID, Slug: slug, Title: "Acme",
				}, nil
			},
		},
	}

	c, w := newEmbedWikiCtx(ch, "kb-1", "entity/acme")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Success bool           `json:"success"`
		Data    types.WikiPage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Success || resp.Data.ID != "page-1" || resp.Data.Slug != "entity/acme" {
		t.Fatalf("unexpected response: %#v", resp)
	}
}

func TestGetEmbedWikiPageForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, _, _ string) (*types.WikiPage, error) {
				return nil, service.ErrEmbedWikiPageForbidden
			},
		},
	}

	c, w := newEmbedWikiCtx(ch, "kb-1", "entity/acme")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestGetEmbedWikiPageNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, _, _ string) (*types.WikiPage, error) {
				return nil, service.ErrEmbedWikiPageNotFound
			},
		},
	}

	c, w := newEmbedWikiCtx(ch, "kb-1", "entity/missing")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestGetEmbedWikiPageInternalError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, _, _ string) (*types.WikiPage, error) {
				return nil, errors.New("database is down")
			},
		},
	}

	c, w := newEmbedWikiCtx(ch, "kb-1", "entity/acme")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestGetEmbedWikiPageMissingSlug(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, _, _ string) (*types.WikiPage, error) {
				t.Fatal("service must not be called without a slug")
				return nil, nil
			},
		},
	}

	c, w := newEmbedWikiCtx(ch, "kb-1", "")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestGetEmbedWikiPageMissingKnowledgeBase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, _, _ string) (*types.WikiPage, error) {
				t.Fatal("service must not be called without a knowledge base")
				return nil, nil
			},
		},
	}

	c, w := newEmbedWikiCtx(ch, "", "entity/acme")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestGetEmbedWikiPageUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &EmbedChannelHandler{
		embedSvc: &wikiEmbedSvc{
			page: func(_ context.Context, _ *types.EmbedChannel, _, _ string) (*types.WikiPage, error) {
				t.Fatal("service must not be called without an embed channel")
				return nil, nil
			},
		},
	}

	c, w := newEmbedWikiCtx(nil, "kb-1", "entity/acme")
	h.GetEmbedWikiPage(c)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}
