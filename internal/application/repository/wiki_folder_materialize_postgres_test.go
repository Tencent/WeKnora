package repository

import (
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMaterializeWikiFolderPostgresConcurrentAndRollback(t *testing.T) {
	dsn := os.Getenv("WIKI_FOLDER_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL; no production database may be used")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	schema := "wiki_folder_" + uuid.NewString()[:8]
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
	require.NoError(t, db.AutoMigrate(&types.WikiFolder{}, &types.WikiPage{}))
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX live_folder_sibling ON wiki_folders
 (knowledge_base_id,parent_id,name) WHERE deleted_at IS NULL`).Error)
	require.NoError(
		t,
		db.Exec(`ALTER TABLE wiki_pages ADD CONSTRAINT reject_failed_page CHECK(title<>'storage failure')`).Error,
	)
	manual := &types.WikiFolder{
		ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: "kb", Name: "Shared",
		Path: "Shared", Depth: 1, Origin: "manual", RetainEmpty: true,
	}
	require.NoError(t, db.Create(manual).Error)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			<-start
			page := makeWikiPage("kb", fmt.Sprintf("concept/%d", i), "concept", "published")
			page.PlannedFolderPath = []string{"Shared", "Concurrent"}
			page.OutLinks = types.StringArray{"concept/target"}
			results <- db.Transaction(func(tx *gorm.DB) error {
				if err := materializeWikiPageFolder(tx, page); err != nil {
					return err
				}
				return tx.Create(page).Error
			})
		})
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	var count int64
	require.NoError(t, db.Model(&types.WikiFolder{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
	var pages []types.WikiPage
	require.NoError(t, db.Find(&pages).Error)
	require.Len(t, pages, 2)
	require.Equal(t, pages[0].FolderID, pages[1].FolderID)
	links, err := (&wikiPageRepository{db: db}).CountLinks(t.Context(), "kb")
	require.NoError(t, err)
	require.EqualValues(t, 2, links)
	failed := makeWikiPage("kb", "concept/fail", "concept", "published")
	failed.Title = "storage failure"
	failed.PlannedFolderPath = []string{"Rollback", "Leaf"}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := materializeWikiPageFolder(tx, failed); err != nil {
			return err
		}
		return tx.Create(failed).Error
	})
	require.Error(t, err)
	require.NoError(
		t,
		db.Model(&types.WikiFolder{}).Where("name IN ?", []string{"Rollback", "Leaf"}).Count(&count).Error,
	)
	require.Zero(t, count, "a real failed PostgreSQL insert must roll back the entire new chain")
	foreign := makeWikiPage("kb", "concept/foreign", "concept", "published")
	foreign.TenantID = 2
	foreign.PlannedFolderPath = []string{"Shared", "Concurrent"}
	require.Error(t, db.Transaction(func(tx *gorm.DB) error { return materializeWikiPageFolder(tx, foreign) }),
		"a corrupted cross-tenant sibling must fail closed")
	for _, intent := range []string{"rename", "generated page", "manual child"} {
		t.Run("prune waits for "+intent, func(t *testing.T) {
			folder := &types.WikiFolder{
				ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: "kb",
				Name: intent, Path: intent, Depth: 1, Origin: "ai",
			}
			require.NoError(t, db.Create(folder).Error)
			tx := db.Begin()
			require.NoError(t, tx.Error)
			t.Cleanup(func() { _ = tx.Rollback().Error })
			switch intent {
			case "rename":
				require.NoError(t, tx.Model(folder).Update("retain_empty", true).Error)
			case "manual child":
				child := &types.WikiFolder{
					ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: "kb",
					ParentID: folder.ID, Name: "Child", Path: intent + "/Child", Depth: 2,
					Origin: "manual", RetainEmpty: true,
				}
				require.NoError(t, NewWikiPageRepository(tx).CreateFolder(t.Context(), child))
			default:
				page := makeWikiPage("kb", "concept/locked", "concept", "published")
				page.PlannedFolderPath = []string{intent}
				require.NoError(t, materializeWikiPageFolder(tx, page))
				require.NoError(t, tx.Create(page).Error)
			}
			result := make(chan error, 1)
			go func() {
				result <- (&wikiPageRepository{db: db}).DeleteAutoFolderIfEmpty(t.Context(), "kb", folder.ID)
			}()
			// Prove the competing delete reached PostgreSQL and waits for our
			// transaction, rather than relying on goroutine scheduling or sleeps.
			require.Eventually(t, func() bool {
				var waiting int64
				err := db.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() " +
					"AND wait_event_type='Lock' AND query LIKE '%wiki_folders%'").
					Scan(&waiting).
					Error
				return err == nil && waiting > 0
			}, 5*time.Second, 10*time.Millisecond)
			require.NoError(t, tx.Commit().Error)
			require.ErrorIs(t, <-result, ErrWikiFolderNotEmpty)
			var retained types.WikiFolder
			require.NoError(t, db.First(&retained, "id=?", folder.ID).Error)
		})
	}
}
