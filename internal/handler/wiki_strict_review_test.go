package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type strictReviewReaderStub struct {
	selectedReadWikiStub
	reads int
}

func (s *strictReviewReaderStub) ReadStrictTableReview(
	_ context.Context, _ string, at time.Time, review, _ string,
) (*types.WikiStrictReviewView, error) {
	s.reads++
	return &types.WikiStrictReviewView{ReviewID: review, CheckedAt: at, Status: "unavailable"}, nil
}

func TestWikiStrictReviewManagementDoesNotIssuePublishedReadScope(t *testing.T) {
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "true")
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "reviewed")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	query := url.Values{"checked_at": {time.Now().UTC().Format(time.RFC3339Nano)}, "review_id": {uuid.NewString()}}
	c.Request = httptest.NewRequest(http.MethodGet, "/table-review?"+query.Encode(), nil).
		WithContext(fixture.Web("A", 1))
	c.Params = gin.Params{{Key: "kb_id", Value: "reviewed"}}
	c.Set(types.TenantIDContextKey.String(), uint64(1))
	reader := &strictReviewReaderStub{}
	h := &WikiPageHandler{wikiService: reader, kbService: selectedReadKBStub{tenant: 1}}
	h.ReadStrictTableReview(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	require.Equal(t, 1, reader.reads)
	require.Zero(t, reader.calls, "a published-page context is not unpublished-result authority")
}
