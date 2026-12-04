package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDocumentCitationStatsRegression(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.Exec(`
		CREATE TABLE sessions (id TEXT PRIMARY KEY, tenant_id INTEGER, deleted_at DATETIME);
		CREATE TABLE knowledges (id TEXT PRIMARY KEY, title TEXT, tenant_id INTEGER, knowledge_base_id TEXT, deleted_at DATETIME);
		CREATE TABLE messages (id TEXT PRIMARY KEY, session_id TEXT, role TEXT, is_completed BOOLEAN, created_at DATETIME, knowledge_references TEXT, deleted_at DATETIME);
		INSERT INTO sessions VALUES ('own',1,NULL),('foreign',2,NULL),('deleted',1,CURRENT_TIMESTAMP);
		INSERT INTO knowledges VALUES ('a','Alpha',1,'kb',NULL),('b','Beta',1,'kb',NULL),
			('shared-d','Shared',2,'private',NULL),('c','Gamma',1,'other',NULL),('d','Deleted',1,'kb',CURRENT_TIMESTAMP);
	`).Error)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	refs := `[{"knowledge_id":"a","id":"chunk1"},{"knowledge_id":"a","id":"chunk2"},{"knowledge_id":"c"},{"knowledge_id":"d"},{"knowledge_id":"shared-d"}]`
	for _, row := range []struct {
		id, session, role string
		completed         bool
		at                time.Time
		deleted           any
	}{
		{"included-at-from", "own", "assistant", true, from, nil},
		{"another-answer", "own", "assistant", true, from.Add(time.Hour), nil},
		{"before", "own", "assistant", true, from.Add(-time.Second), nil},
		{"at-to", "own", "assistant", true, to, nil},
		{"unfinished", "own", "assistant", false, from, nil},
		{"user", "own", "user", true, from, nil},
		{"deleted-message", "own", "assistant", true, from, from},
		{"deleted-session", "deleted", "assistant", true, from, nil},
		{"other-tenant", "foreign", "assistant", true, from, nil},
	} {
		require.NoError(t, db.Exec("INSERT INTO messages VALUES (?,?,?,?,?,?,?)",
			row.id, row.session, row.role, row.completed, row.at, refs, row.deleted).Error)
	}
	h := &KnowledgeBaseHandler{
		citations: repository.NewDocumentCitationRepository(db),
		service: &stubKBOnlyService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			if id == "private" {
				return &types.KnowledgeBase{ID: id, TenantID: 2}, nil
			}
			return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
		}},
	}
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) { c.Set(types.TenantIDContextKey.String(), uint64(1)) })
	r.GET("/knowledge-bases/:id/usage-stats", h.DocumentCitationStats)
	get := func(kb, query string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge-bases/"+kb+"/usage-stats?"+query, nil))
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	interval := "from=2026-11-01T00:00:00Z&to=2026-11-02T00:00:00Z"
	require.JSONEq(t, `{"success":true,"data":[{"knowledge_id":"a","knowledge_title":"Alpha","cited_answers":2},{"knowledge_id":"b","knowledge_title":"Beta","cited_answers":0}]}`, get("kb", interval, 200))
	require.JSONEq(t, `{"success":true,"data":[{"knowledge_id":"a","knowledge_title":"Alpha","cited_answers":2}]}`, get("kb", interval+"&top=1", 200))
	get("private", interval, 403)
	h.kbShareService = &handlerKBShareStub{}
	require.JSONEq(t, `{"success":true,"data":[{"knowledge_id":"shared-d","knowledge_title":"Shared","cited_answers":2}]}`, get("private", interval, 200))
	for _, query := range []string{"", "from=oops&to=2026-11-02T00:00:00Z", "from=2026-11-02T00:00:00Z&to=2026-11-01T00:00:00Z", interval + "&top=0", interval + "&top=201"} {
		get("kb", query, 400)
	}
}
