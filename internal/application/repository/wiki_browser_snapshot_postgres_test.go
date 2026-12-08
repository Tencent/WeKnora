package repository

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestWikiBrowserSnapshotPostgresStatistics(t *testing.T) {
	dsn := os.Getenv("WIKI_FOLDER_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	schema := "wiki_snapshot_" + uuid.NewString()[:8]
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.Open(parsed.String()), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.AutoMigrate(&types.WikiPage{}, &types.TaskPendingOp{}))
	// Match the versioned PostgreSQL schema; AutoMigrate uses the generic JSON type.
	require.NoError(t, db.Exec(`ALTER TABLE wiki_pages
 ALTER COLUMN in_links TYPE jsonb USING in_links::jsonb,
 ALTER COLUMN out_links TYPE jsonb USING out_links::jsonb`).Error)
	ordinary := makeWikiPage("kb", "concept/ordinary", "concept", "published")
	ordinary.OutLinks = types.StringArray{"concept/a", "concept/b"}
	ordinary.InLinks = types.StringArray{"index/main"}
	retained := makeWikiPage("kb", "summary/retained", "summary", "published")
	retained.Content = "verified old browser content"
	retained.OutLinks = types.StringArray{"concept/a"}
	foreign := makeWikiPage("kb", "entity/foreign", "entity", "published")
	foreign.TenantID = 2
	require.NoError(t, db.Create([]*types.WikiPage{ordinary, retained, foreign}).Error)
	require.NoError(t, db.Exec(`INSERT INTO task_pending_ops
 (tenant_id,scope,scope_id,task_type,op,dedup_key,payload)
 SELECT tenant_id,'wiki_published_snapshot',knowledge_base_id,'wiki:published_snapshot','retained',id,
 jsonb_build_object('page',to_jsonb(p),'row_digest',md5(to_jsonb(p)::text))
 FROM wiki_pages p WHERE id=?`, retained.ID).Error)
	require.NoError(t, db.Model(&types.WikiPage{}).Where("id=?", retained.ID).Updates(map[string]any{
		"status": "draft", "page_type": "entity", "content": "unfinished model content",
		"out_links": `["a","b","c","d","e"]`, "in_links": `["index/main"]`,
	}).Error)
	web := types.WithPrincipal(types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer,
	}), types.Principal{Type: types.PrincipalWebUser, ID: "viewer"})
	repo := &wikiPageRepository{db: db}
	counts, err := repo.CountByType(web, "kb")
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"concept": 1, "summary": 1}, counts)
	links, err := repo.CountLinks(web, "kb")
	require.NoError(t, err)
	require.EqualValues(t, 3, links)
	orphans, err := repo.CountOrphans(web, "kb")
	require.NoError(t, err)
	require.EqualValues(t, 1, orphans)
	var page types.WikiPage
	require.NoError(t, wikiBrowserPageDB(web, db).Where("id=?", retained.ID).First(&page).Error)
	require.Equal(t, "verified old browser content", page.Content)
	page = types.WikiPage{}
	require.NoError(t, wikiBrowserPageDB(context.Background(), db).Where("id=?", retained.ID).First(&page).Error)
	require.Equal(t, "unfinished model content", page.Content)
	require.NoError(t, db.Exec(`UPDATE task_pending_ops SET
 payload=jsonb_set(payload,'{row_digest}','"invalid"'::jsonb)`).Error)
	counts, err = repo.CountByType(web, "kb")
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"concept": 1, "entity": 1}, counts,
		"an unverified snapshot must not influence browser counts")
	links, err = repo.CountLinks(web, "kb")
	require.NoError(t, err)
	require.EqualValues(t, 7, links)
	for _, value := range []string{"NULL", "'null'::jsonb", "'[]'::jsonb"} {
		t.Run("empty_links_"+value, func(t *testing.T) {
			require.NoError(t, db.Exec("UPDATE wiki_pages SET in_links="+value+" WHERE id=?", ordinary.ID).Error)
			orphans, err := repo.CountOrphans(web, "kb")
			require.NoError(t, err)
			require.EqualValues(t, 1, orphans, "native rows and retained snapshots share empty-link semantics")
		})
	}
}
