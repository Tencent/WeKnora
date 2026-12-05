package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type wikiBatchChunkRepository struct {
	interfaces.ChunkRepository
	deleted []string
}

func (r *wikiBatchChunkRepository) DeleteChunk(_ context.Context, _ uint64, id string) error {
	r.deleted = append(r.deleted, id)
	return nil
}

func newWikiBatchDeleteEngine(h *WikiPageHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
		c.Request = c.Request.WithContext(ctx)
	})
	r.DELETE("/knowledgebase/:kb_id/wiki/pages", h.BatchDeletePages)
	return r
}

func deleteWikiBatch(r *gin.Engine, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/knowledgebase/kb-1/wiki/pages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestWikiBatchDeleteUsesNormalCleanupAndReturnsPartialResults(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "wiki-batch.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.WikiFolder{}, &types.WikiPage{}, &types.WikiPageRevision{}))
	pages := []*types.WikiPage{
		{
			ID: "a", TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a",
			Content: "retained A", OutLinks: types.StringArray{"keep"},
		},
		{ID: "b", TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/b", Content: "retained B"},
		{ID: "c", TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/c", Content: "retained C"},
		{
			ID: "keep", TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "keep",
			InLinks: types.StringArray{"concept/a", "other"},
		},
		{ID: "foreign", TenantID: 2, KnowledgeBaseID: "kb-2", Slug: "foreign-only", Content: "foreign body"},
	}
	for _, page := range pages {
		require.NoError(t, db.Create(page).Error)
	}
	require.NoError(t, db.Create(&types.WikiPageRevision{
		ID: "revision-a", PageID: "a", TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a", Version: 1,
	}).Error)
	// A real failed database write must not prevent the remaining page results.
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_b_delete BEFORE UPDATE ON wiki_pages
		WHEN OLD.id = 'b' AND NEW.deleted_at IS NOT NULL
		BEGIN SELECT RAISE(ABORT, 'internal database detail'); END`).Error)
	chunks := &wikiBatchChunkRepository{}
	audit := &capturingAuditService{}
	h := &WikiPageHandler{
		wikiService: service.NewWikiPageService(repository.NewWikiPageRepository(db), chunks, nil, nil, nil, nil),
		kbService:   &stubWikiKBService{}, auditService: audit,
	}
	w := deleteWikiBatch(newWikiBatchDeleteEngine(h),
		`{"slugs":["concept/a"," /concept/a ","missing","concept/b","concept/c","foreign-only"]}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	t.Logf("batch response: %s", w.Body.String())
	var response WikiBatchDeleteResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, 2, response.Deleted)
	require.Equal(t, 2, response.NotFound)
	require.Equal(t, 1, response.Failed)
	require.Equal(t, []WikiBatchDeleteResult{
		{Slug: "concept/a", Status: "deleted"},
		{Slug: "missing", Status: "not_found"},
		{Slug: "concept/b", Status: "failed", Reason: "delete_failed"},
		{Slug: "concept/c", Status: "deleted"},
		{Slug: "foreign-only", Status: "not_found"},
	}, response.Results)
	require.NotContains(t, w.Body.String(), "internal database detail")
	require.Equal(t, []string{"wp-a", "wp-c"}, chunks.deleted)
	var deleted types.WikiPage
	require.NoError(t, db.Unscoped().First(&deleted, "id = ?", "a").Error)
	require.True(t, deleted.DeletedAt.Valid)
	require.Equal(t, "retained A", deleted.Content)
	var keep types.WikiPage
	require.NoError(t, db.First(&keep, "id = ?", "keep").Error)
	require.Equal(t, types.StringArray{"other"}, keep.InLinks)
	for _, id := range []string{"b", "foreign"} {
		var untouched types.WikiPage
		require.NoError(t, db.First(&untouched, "id = ?", id).Error)
		require.False(t, untouched.DeletedAt.Valid)
	}
	var revisions int64
	require.NoError(t, db.Model(&types.WikiPageRevision{}).Where("page_id = ?", "a").Count(&revisions).Error)
	require.Zero(t, revisions, "single-page deletion also removes snapshot history")
	require.Len(t, audit.entries, 2, "successful deletes retain manual wiki activity")
}

type countingWikiBatchService struct {
	interfaces.WikiPageService
	calls int
}

func (s *countingWikiBatchService) GetPageBySlug(context.Context, string, string) (*types.WikiPage, error) {
	s.calls++
	return nil, repository.ErrWikiPageNotFound
}

func (s *countingWikiBatchService) DeletePage(context.Context, string, string) error {
	s.calls++
	return nil
}

func TestWikiBatchDeleteValidatesWholeSelectionBeforeMutation(t *testing.T) {
	for _, body := range []string{
		`{`, `{}`, `{"slugs":[]}`, `{"slugs":["concept/a"," "]}`, `{"slugs":["/"]}`,
		`{"slugs":[` + strings.Repeat(`"a",`, 100) + `"b"]}`,
		`{"slugs":["` + strings.Repeat("x", 256) + `"]}`,
	} {
		t.Run(body[:min(len(body), 32)], func(t *testing.T) {
			svc := &countingWikiBatchService{}
			h := &WikiPageHandler{wikiService: svc, kbService: &stubWikiKBService{}}
			w := deleteWikiBatch(newWikiBatchDeleteEngine(h), body)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			require.Zero(t, svc.calls)
		})
	}
}

func TestWikiBatchDeleteAcceptsTheHundredPageBoundary(t *testing.T) {
	svc := &countingWikiBatchService{}
	h := &WikiPageHandler{wikiService: svc, kbService: &stubWikiKBService{}}
	slugs := make([]string, 100)
	for i := range slugs {
		slugs[i] = fmt.Sprintf("page-%d", i)
	}
	body, err := json.Marshal(WikiBatchDeleteRequest{Slugs: slugs})
	require.NoError(t, err)
	w := deleteWikiBatch(newWikiBatchDeleteEngine(h), string(body))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response WikiBatchDeleteResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, 100, response.Deleted)
	require.Len(t, response.Results, 100)
}

func TestWikiBatchDeleteCancelledRequestDoesNotMutate(t *testing.T) {
	svc := &countingWikiBatchService{}
	h := &WikiPageHandler{wikiService: svc, kbService: &stubWikiKBService{}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodDelete, "/knowledgebase/kb-1/wiki/pages",
		strings.NewReader(`{"slugs":["a","b"]}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	newWikiBatchDeleteEngine(h).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Zero(t, svc.calls)
	require.Contains(t, w.Body.String(), `"failed":2`)
	require.Contains(t, w.Body.String(), `"reason":"request_cancelled"`)
}

func TestWikiBatchDeleteBoundsRawJSONBeforeDecoding(t *testing.T) {
	svc := &countingWikiBatchService{}
	h := &WikiPageHandler{wikiService: svc, kbService: &stubWikiKBService{}}
	body := `{"slugs":["a"],"padding":"` + strings.Repeat("x", 513<<10) + `"}`
	w := deleteWikiBatch(newWikiBatchDeleteEngine(h), body)
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
	require.Zero(t, svc.calls)
}
