package repository

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// wikiPagesTestDDL is a minimal SQLite-compatible subset of the
// production wiki_pages DDL (migrations/versioned/000037_wiki_and_indexing.up.sql).
// JSONB is stored as TEXT in SQLite; the StringArray Scan/Value pair
// handles the JSON round-trip unchanged.
const wikiPagesTestDDL = `
CREATE TABLE IF NOT EXISTS wiki_pages (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    slug              VARCHAR(255) NOT NULL,
    title             VARCHAR(512) NOT NULL DEFAULT '',
    page_type         VARCHAR(32) NOT NULL DEFAULT 'summary',
    status            VARCHAR(32) NOT NULL DEFAULT 'published',
    content           TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    parent_slug       VARCHAR(255) NOT NULL DEFAULT '',
    folder_id         VARCHAR(36) NOT NULL DEFAULT '',
    category_path     TEXT DEFAULT '[]',
    wiki_path         VARCHAR(1024) NOT NULL DEFAULT '',
    depth             INTEGER NOT NULL DEFAULT 0,
    sort_order        INTEGER NOT NULL DEFAULT 0,
    source_refs       TEXT DEFAULT '[]',
    chunk_refs        TEXT DEFAULT '[]',
    in_links          TEXT DEFAULT '[]',
    out_links         TEXT DEFAULT '[]',
    page_metadata     TEXT DEFAULT '{}',
    aliases           TEXT DEFAULT '[]',
    version           INTEGER NOT NULL DEFAULT 1,
    last_edit_source  VARCHAR(16) NOT NULL DEFAULT '',
    last_editor_id    VARCHAR(64) NOT NULL DEFAULT '',
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at        DATETIME
);
`

// wikiPageRevisionsTestDDL mirrors the production wiki_page_revisions DDL
// (migrations/versioned/000075_wiki_page_revisions.up.sql) for SQLite.
const wikiPageRevisionsTestDDL = `
CREATE TABLE IF NOT EXISTS wiki_page_revisions (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    page_id           VARCHAR(36) NOT NULL,
    slug              VARCHAR(255) NOT NULL,
    version           INTEGER NOT NULL,
    title             VARCHAR(512) NOT NULL DEFAULT '',
    page_type         VARCHAR(32) NOT NULL DEFAULT 'summary',
    status            VARCHAR(32) NOT NULL DEFAULT 'published',
    content           TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    aliases           TEXT DEFAULT '[]',
    edit_source       VARCHAR(16) NOT NULL DEFAULT '',
    editor_id         VARCHAR(64) NOT NULL DEFAULT '',
    edited_at         DATETIME DEFAULT CURRENT_TIMESTAMP,
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_page_revisions_page_version
    ON wiki_page_revisions (page_id, version);
`

// wikiPageIssuesTestDDL mirrors the production wiki_page_issues DDL for SQLite.
const wikiPageIssuesTestDDL = `
CREATE TABLE IF NOT EXISTS wiki_page_issues (
    id                      VARCHAR(36) PRIMARY KEY,
    tenant_id               INTEGER NOT NULL,
    knowledge_base_id      VARCHAR(36) NOT NULL,
    slug                    VARCHAR(255) NOT NULL,
    issue_type              VARCHAR(50) NOT NULL,
    description             TEXT NOT NULL,
    suspected_knowledge_ids TEXT,
    status                  VARCHAR(20) NOT NULL DEFAULT 'pending',
    reported_by             VARCHAR(100) NOT NULL,
    created_at              DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at              DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at              DATETIME
);
`

// wikiFoldersTestDDL mirrors the production wiki_folders DDL for SQLite.
const wikiFoldersTestDDL = `
CREATE TABLE IF NOT EXISTS wiki_folders (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL DEFAULT 0,
    knowledge_base_id VARCHAR(36) NOT NULL,
    parent_id         VARCHAR(36) NOT NULL DEFAULT '',
    name              VARCHAR(255) NOT NULL,
    path              VARCHAR(1024) NOT NULL DEFAULT '',
    depth             INTEGER NOT NULL DEFAULT 0,
    sort_order        INTEGER NOT NULL DEFAULT 0,
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at        DATETIME
);
`

func setupWikiPagesTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(wikiPagesTestDDL).Error)
	require.NoError(t, db.Exec(wikiFoldersTestDDL).Error)
	require.NoError(t, db.Exec(wikiPageIssuesTestDDL).Error)
	for _, stmt := range strings.Split(strings.TrimSpace(wikiPageRevisionsTestDDL), ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		require.NoError(t, db.Exec(stmt).Error)
	}
	return db
}

// makeWikiPage builds a minimal WikiPage suitable for insert. Title is
// derived from the slug so ORDER BY title ASC yields a predictable
// test ordering without callers having to spell out both fields.
func makeWikiPage(kbID, slug, pageType, status string) *types.WikiPage {
	title := slug
	if idx := strings.LastIndex(slug, "/"); idx >= 0 {
		title = slug[idx+1:]
	}
	return &types.WikiPage{
		ID:              uuid.New().String(),
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Slug:            slug,
		Title:           title,
		PageType:        pageType,
		Status:          status,
		Content:         "body of " + slug,
		Summary:         "summary of " + slug,
		WikiPath:        pageType + "/" + title,
		Version:         1,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
}

func makeCategorizedWikiPage(kbID, slug, pageType, status string, categoryPath ...string) *types.WikiPage {
	page := makeWikiPage(kbID, slug, pageType, status)
	page.CategoryPath = types.StringArray(categoryPath)
	if len(categoryPath) > 0 {
		page.WikiPath = pageType + "/" + strings.Join(categoryPath, "/") + "/" + page.Title
		page.Depth = len(categoryPath)
	}
	return page
}

func TestWikiSourceRefLookupsSQLite(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()
	const source = `quote"slash\percent%underscore_`
	const secondary = "another"

	for _, row := range []struct {
		base, slug, status string
		refs               []string
	}{
		{"kb", "bare", types.WikiPageStatusPublished, []string{source}},
		{"kb", "with-title", types.WikiPageStatusPublished, []string{source + "|原标题", secondary}},
		{"kb", "longer-id", types.WikiPageStatusPublished, []string{source + "more|标题"}},
		{"kb", "in-title", types.WikiPageStatusPublished, []string{"diff|" + source + "|标题"}},
		{"kb", "archived", types.WikiPageStatusArchived, []string{source}},
		{"kb", "deleted", types.WikiPageStatusPublished, []string{source}},
		{"other-kb", "foreign", types.WikiPageStatusPublished, []string{source}},
	} {
		page := makeWikiPage(row.base, row.slug, types.WikiPageTypeSummary, row.status)
		page.SourceRefs = row.refs
		require.NoError(t, db.Create(page).Error)
	}
	require.NoError(t, repo.Delete(ctx, "kb", "deleted"))

	want := []string{"bare", "with-title", "archived"}
	slugs, err := repo.ListSlugsBySourceRef(ctx, "kb", source)
	require.NoError(t, err)
	assert.ElementsMatch(t, want, slugs)
	pages, err := repo.ListBySourceRef(ctx, "kb", source)
	require.NoError(t, err)
	got := make([]string, 0, len(pages))
	for _, page := range pages {
		got = append(got, page.Slug)
	}
	assert.ElementsMatch(t, want, got)

	summaries, err := repo.ListSummariesByKnowledgeIDs(ctx, "kb", []string{source, secondary, "missing", ""})
	require.NoError(t, err)
	require.Len(t, summaries, 2)
	assert.Contains(t, []string{"body of bare", "body of with-title"}, summaries[source])
	assert.Equal(t, "body of with-title", summaries[secondary])
}

// TestList_WikiPathSortReturnsCategorizedPagesFirst protects the sidebar's
// IDE-like tree contract. Pagination happens in the repository, so the DB
// must return pages with category_path before loose root pages; otherwise the
// frontend cannot know about directories hiding on later pages.
func TestList_WikiPathSortReturnsCategorizedPagesFirst(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	pages := []*types.WikiPage{
		makeWikiPage("kb-a", "entity/000-root", types.WikiPageTypeEntity, types.WikiPageStatusPublished),
		makeCategorizedWikiPage("kb-a", "entity/999-child", types.WikiPageTypeEntity, types.WikiPageStatusPublished, "zzz-folder"),
		makeWikiPage("kb-a", "entity/001-root", types.WikiPageTypeEntity, types.WikiPageStatusPublished),
	}
	for _, p := range pages {
		require.NoError(t, db.Create(p).Error)
	}

	got, total, err := repo.List(ctx, &types.WikiPageListRequest{
		KnowledgeBaseID: "kb-a",
		PageType:        types.WikiPageTypeEntity,
		Page:            1,
		PageSize:        10,
		SortBy:          "wiki_path",
		SortOrder:       "asc",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, got, 3)
	assert.Equal(t, "entity/999-child", got[0].Slug)
	assert.Equal(t, "entity/000-root", got[1].Slug)
	assert.Equal(t, "entity/001-root", got[2].Slug)
}

// TestList_CategoryPathFilterMatchesOnSQLite protects the directory view on the
// SQLite build: the sidebar loads a folder's pages with category_path +
// category_depth, and StringArray is stored as a BLOB there, so a plain
// equality against a TEXT bind never matched and every folder listed empty.
func TestList_CategoryPathFilterMatchesOnSQLite(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	entity, published := types.WikiPageTypeEntity, types.WikiPageStatusPublished
	pages := []*types.WikiPage{
		makeCategorizedWikiPage("kb-c", "entity/in-ai", entity, published, "AI"),
		makeCategorizedWikiPage("kb-c", "entity/in-ai-llm", entity, published, "AI", "LLM"),
		makeCategorizedWikiPage("kb-c", "entity/in-people", entity, published, "人物"),
		makeWikiPage("kb-c", "entity/root", entity, published),
	}
	for _, p := range pages {
		require.NoError(t, db.Create(p).Error)
	}

	depth := 1
	got, total, err := repo.List(ctx, &types.WikiPageListRequest{
		KnowledgeBaseID: "kb-c",
		PageType:        types.WikiPageTypeEntity,
		CategoryPath:    types.StringArray{"AI"},
		CategoryDepth:   &depth,
		Page:            1,
		PageSize:        10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, got, 1)
	assert.Equal(t, "entity/in-ai", got[0].Slug)

	got, total, err = repo.List(ctx, &types.WikiPageListRequest{
		KnowledgeBaseID: "kb-c",
		PageType:        types.WikiPageTypeEntity,
		CategoryPath:    types.StringArray{"人物"},
		Page:            1,
		PageSize:        10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, got, 1)
	assert.Equal(t, "entity/in-people", got[0].Slug)
}

func TestList_QuerySearchesSQLiteTextFieldsAndEscapesWildcards(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	title := makeWikiPage("kb-search", "entity/title", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	title.Title = "SQLite Search Guide"
	content := makeWikiPage("kb-search", "entity/content", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	content.Title = "Content page"
	content.Content = "The important phrase is stored in CONTENT."
	alias := makeWikiPage("kb-search", "entity/alias", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	alias.Title = "Alias page"
	alias.Aliases = types.StringArray{"SQLiteAlias"}
	wildcard := makeWikiPage("kb-search", "entity/wildcard", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	wildcard.Title = "literal_%_token"
	for _, page := range []*types.WikiPage{title, content, alias, wildcard} {
		require.NoError(t, db.Create(page).Error)
	}

	for _, tc := range []struct {
		query string
		slug  string
	}{
		{query: "search guide", slug: "entity/title"},
		{query: "important phrase", slug: "entity/content"},
		{query: "sqlitealias", slug: "entity/alias"},
		{query: "literal_%", slug: "entity/wildcard"},
	} {
		pages, total, err := repo.List(ctx, &types.WikiPageListRequest{
			KnowledgeBaseID: "kb-search",
			Query:           tc.query,
			Page:            1,
			PageSize:        10,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), total, tc.query)
		require.Len(t, pages, 1, tc.query)
		assert.Equal(t, tc.slug, pages[0].Slug, tc.query)
	}
}

// TestFolderTree_CRUDAndChildListing exercises the wiki_folders repository:
// child listing ordered by sort_order/name, find-by-name, page counting under
// a folder, and that ListDistinctCategoryPaths reflects the folder paths.
func TestFolderTree_CRUDAndChildListing(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	mk := func(id, parentID, name, path string, depth int) *types.WikiFolder {
		return &types.WikiFolder{
			ID: id, TenantID: 1, KnowledgeBaseID: "kb-f",
			ParentID: parentID, Name: name, Path: path, Depth: depth,
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}
	}
	ai := mk("f-ai", types.WikiFolderRootID, "AI", "AI", 1)
	people := mk("f-people", types.WikiFolderRootID, "人物", "人物", 1)
	llm := mk("f-llm", "f-ai", "LLM", "AI/LLM", 2)
	for _, f := range []*types.WikiFolder{ai, people, llm} {
		require.NoError(t, repo.CreateFolder(ctx, f))
	}

	// Root children: AI, 人物 (ordered by name within equal sort_order).
	roots, err := repo.ListChildFolders(ctx, "kb-f", types.WikiFolderRootID)
	require.NoError(t, err)
	require.Len(t, roots, 2)

	// Direct child of AI is LLM.
	child, err := repo.GetChildFolderByName(ctx, "kb-f", "f-ai", "LLM")
	require.NoError(t, err)
	assert.Equal(t, "f-llm", child.ID)

	// Missing child surfaces the typed not-found error.
	_, err = repo.GetChildFolderByName(ctx, "kb-f", "f-ai", "Nope")
	assert.ErrorIs(t, err, ErrWikiFolderNotFound)

	// Pages filed into folders are counted (archived excluded).
	pAI := makeCategorizedWikiPage("kb-f", "entity/a1", types.WikiPageTypeEntity, types.WikiPageStatusPublished, "AI")
	pAI.FolderID = "f-ai"
	pLLM := makeCategorizedWikiPage("kb-f", "entity/a2", types.WikiPageTypeEntity, types.WikiPageStatusPublished, "AI", "LLM")
	pLLM.FolderID = "f-llm"
	pArch := makeCategorizedWikiPage("kb-f", "entity/a3", types.WikiPageTypeEntity, types.WikiPageStatusArchived, "AI")
	pArch.FolderID = "f-ai"
	for _, p := range []*types.WikiPage{pAI, pLLM, pArch} {
		require.NoError(t, db.Create(p).Error)
	}

	aiCount, err := repo.CountPagesInFolder(ctx, "kb-f", "f-ai")
	require.NoError(t, err)
	assert.Equal(t, int64(1), aiCount, "archived page excluded; LLM page is under f-llm, not f-ai")

	// ListDistinctCategoryPaths returns the folder paths split into segments.
	paths, err := repo.ListDistinctCategoryPaths(ctx, "kb-f", 100)
	require.NoError(t, err)
	assert.Contains(t, paths, []string{"AI"})
	assert.Contains(t, paths, []string{"AI", "LLM"})
	assert.Contains(t, paths, []string{"人物"})

	// Pages can be fetched by their folder ids for subtree recompute.
	pages, err := repo.ListPagesByFolderIDs(ctx, "kb-f", []string{"f-ai", "f-llm"})
	require.NoError(t, err)
	assert.Len(t, pages, 3)

	// Repository deletion re-checks emptiness atomically, so a concurrent page
	// move / child create cannot slip between the service check and soft delete.
	err = repo.DeleteFolder(ctx, "kb-f", "f-ai")
	assert.ErrorIs(t, err, ErrWikiFolderNotEmpty)
	require.NoError(t, repo.DeleteFolder(ctx, "kb-f", "f-people"))
	_, err = repo.GetFolderByID(ctx, "kb-f", "f-people")
	assert.ErrorIs(t, err, ErrWikiFolderNotFound)
}

// TestListByTypeLight_ProjectsNarrowColumnsAndExcludesArchived verifies
// that the index-view projection only emits the slug/title/summary
// triples and respects the archived-status filter. This is the whole
// point of splitting the method off ListByType — the index reader must
// not pay for TEXT content transport.
func TestListByTypeLight_ProjectsNarrowColumnsAndExcludesArchived(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	pages := []*types.WikiPage{
		makeWikiPage("kb-a", "entity/alpha", types.WikiPageTypeEntity, types.WikiPageStatusPublished),
		makeWikiPage("kb-a", "entity/beta", types.WikiPageTypeEntity, types.WikiPageStatusDraft),
		makeWikiPage("kb-a", "entity/gamma", types.WikiPageTypeEntity, types.WikiPageStatusArchived),
		makeWikiPage("kb-a", "concept/delta", types.WikiPageTypeConcept, types.WikiPageStatusPublished),
		makeWikiPage("kb-other", "entity/leaked", types.WikiPageTypeEntity, types.WikiPageStatusPublished),
	}
	for _, p := range pages {
		require.NoError(t, db.Create(p).Error)
	}

	entries, total, err := repo.ListByTypeLight(ctx, "kb-a", types.WikiPageTypeEntity, 50, 0)
	require.NoError(t, err)

	// Archived is excluded; sibling KB is excluded; everything else
	// surfaces regardless of draft/published status (the index shows
	// both so admins notice newly-drafted pages).
	assert.Equal(t, int64(2), total)
	require.Len(t, entries, 2)

	// ORDER BY title ASC => alpha, beta.
	assert.Equal(t, "entity/alpha", entries[0].Slug)
	assert.Equal(t, "alpha", entries[0].Title)
	assert.Equal(t, "summary of entity/alpha", entries[0].Summary)
	assert.Equal(t, "entity/beta", entries[1].Slug)
}

// TestListByTypeLight_Pagination walks the type list using offsets and
// asserts the count stays stable regardless of where in the list we
// are — the index handler uses total to render "showing N of M".
func TestListByTypeLight_Pagination(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	for _, s := range []string{"entity/a", "entity/b", "entity/c", "entity/d", "entity/e"} {
		page := makeWikiPage("kb-a", s, types.WikiPageTypeEntity, types.WikiPageStatusPublished)
		require.NoError(t, db.Create(page).Error)
	}

	page1, total1, err := repo.ListByTypeLight(ctx, "kb-a", types.WikiPageTypeEntity, 2, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(5), total1)
	require.Len(t, page1, 2)
	assert.Equal(t, "entity/a", page1[0].Slug)
	assert.Equal(t, "entity/b", page1[1].Slug)

	page2, total2, err := repo.ListByTypeLight(ctx, "kb-a", types.WikiPageTypeEntity, 2, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(5), total2, "total should be stable across pages")
	require.Len(t, page2, 2)
	assert.Equal(t, "entity/c", page2[0].Slug)
	assert.Equal(t, "entity/d", page2[1].Slug)

	page3, total3, err := repo.ListByTypeLight(ctx, "kb-a", types.WikiPageTypeEntity, 2, 4)
	require.NoError(t, err)
	assert.Equal(t, int64(5), total3)
	require.Len(t, page3, 1)
	assert.Equal(t, "entity/e", page3[0].Slug)

	// Offset past the end yields an empty list, not an error — the
	// handler relies on this to short-circuit pagination tails.
	page4, total4, err := repo.ListByTypeLight(ctx, "kb-a", types.WikiPageTypeEntity, 2, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(5), total4)
	assert.Empty(t, page4)
}

// TestListByTypeLight_EmptyType_ReturnsZero exercises the "no rows"
// short-circuit. We skip the SELECT entirely when count is zero, so
// a KB with no pages of a type shouldn't burn a pointless query.
func TestListByTypeLight_EmptyType_ReturnsZero(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	entries, total, err := repo.ListByTypeLight(ctx, "kb-empty", types.WikiPageTypeSynthesis, 50, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Empty(t, entries)
}

func TestListPagesCursorExcludesArchivedPages(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	mk := func(id, slug, status string) *types.WikiPage {
		page := makeWikiPage("kb-lint", slug, types.WikiPageTypeConcept, status)
		page.ID = id
		return page
	}
	pages := []*types.WikiPage{
		mk("001", "concept/live-a", types.WikiPageStatusPublished),
		mk("002", "concept/archived", types.WikiPageStatusArchived),
		mk("003", "concept/live-b", types.WikiPageStatusDraft),
		mk("004", "concept/other-kb", types.WikiPageStatusPublished),
	}
	pages[3].KnowledgeBaseID = "kb-other"
	for _, p := range pages {
		require.NoError(t, db.Create(p).Error)
	}

	first, next, err := repo.ListPagesCursor(ctx, "kb-lint", "", 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	assert.Equal(t, "concept/live-a", first[0].Slug)
	assert.Equal(t, "001", next)

	second, next, err := repo.ListPagesCursor(ctx, "kb-lint", next, 1)
	require.NoError(t, err)
	require.Len(t, second, 1)
	assert.Equal(t, "concept/live-b", second[0].Slug)
	assert.Equal(t, "003", next)

	third, next, err := repo.ListPagesCursor(ctx, "kb-lint", next, 1)
	require.NoError(t, err)
	assert.Empty(t, third)
	assert.Empty(t, next)
}

// TestListByTypeLight_ClampsLimit verifies the [1, 200] clamp. We don't
// want a client passing limit=100000 and forcing the DB to return a
// multi-MB response.
func TestListByTypeLight_ClampsLimit(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	for i := 0; i < 250; i++ {
		slug := "entity/bulk-"
		// Use a stable, zero-padded suffix so title ordering is
		// deterministic for the cap assertion below.
		slug += string(rune('a'+(i/26)%26)) + string(rune('a'+i%26))
		page := makeWikiPage("kb-cap", slug, types.WikiPageTypeEntity, types.WikiPageStatusPublished)
		require.NoError(t, db.Create(page).Error)
	}

	// limit=0 falls back to the default of 50.
	defaultEntries, _, err := repo.ListByTypeLight(ctx, "kb-cap", types.WikiPageTypeEntity, 0, 0)
	require.NoError(t, err)
	assert.Len(t, defaultEntries, 50)

	// limit=5000 clamps to 200.
	clampedEntries, _, err := repo.ListByTypeLight(ctx, "kb-cap", types.WikiPageTypeEntity, 5000, 0)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(clampedEntries), 200)
}

func TestCountOrphans_SQLiteCountsEmptyInLinks(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	orphan := makeWikiPage("kb-orphans", "entity/orphan", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	orphan.InLinks = types.StringArray{}
	linked := makeWikiPage("kb-orphans", "entity/linked", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	linked.InLinks = types.StringArray{"entity/source"}
	indexPage := makeWikiPage("kb-orphans", "index", types.WikiPageTypeIndex, types.WikiPageStatusPublished)
	indexPage.InLinks = types.StringArray{}
	otherKB := makeWikiPage("kb-other", "entity/other", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	otherKB.InLinks = types.StringArray{}

	for _, p := range []*types.WikiPage{orphan, linked, indexPage, otherKB} {
		require.NoError(t, db.Create(p).Error)
	}

	got, err := repo.CountOrphans(ctx, "kb-orphans")
	require.NoError(t, err)
	assert.Equal(t, int64(1), got)
}

func TestCountOrphans_CountsJSONNullInLinks(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			var db *gorm.DB
			if backend == "postgres" {
				db = setupWikiSnapshotPostgresDB(t)
			} else {
				db = setupWikiPagesTestDB(t)
			}
			repo := NewWikiPageRepository(db)
			ctx := context.Background()

			const kbID = "kb-null-links"
			entity, published := types.WikiPageTypeEntity, types.WikiPageStatusPublished
			nullLinks := makeWikiPage(kbID, "entity/null", entity, published)
			emptyLinks := makeWikiPage(kbID, "entity/empty", entity, published)
			emptyLinks.InLinks = types.StringArray{}
			linked := makeWikiPage(kbID, "entity/linked", entity, published)
			linked.InLinks = types.StringArray{"entity/null"}
			for _, p := range []*types.WikiPage{nullLinks, emptyLinks, linked} {
				require.NoError(t, db.Create(p).Error)
			}

			var stored string
			require.NoError(t, db.Raw(
				"SELECT CAST(in_links AS TEXT) FROM wiki_pages WHERE id = ?", nullLinks.ID,
			).Scan(&stored).Error)
			require.Equal(t, "null", stored)

			got, err := repo.CountOrphans(ctx, kbID)
			require.NoError(t, err)
			assert.Equal(t, int64(2), got)
		})
	}
}

func TestWikiStatsQueriesExcludeArchivedPages(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	live := makeWikiPage("kb-stats", "entity/live", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	live.InLinks = types.StringArray{"index"}
	live.OutLinks = types.StringArray{"concept/live-target"}
	archived := makeWikiPage("kb-stats", "entity/archived", types.WikiPageTypeEntity, types.WikiPageStatusArchived)
	archived.InLinks = types.StringArray{}
	archived.OutLinks = types.StringArray{"concept/archived-target"}
	indexPage := makeWikiPage("kb-stats", "index", types.WikiPageTypeIndex, types.WikiPageStatusPublished)
	indexPage.InLinks = types.StringArray{}
	otherKB := makeWikiPage("kb-other", "entity/other", types.WikiPageTypeEntity, types.WikiPageStatusPublished)

	for _, p := range []*types.WikiPage{live, archived, indexPage, otherKB} {
		require.NoError(t, db.Create(p).Error)
	}

	counts, err := repo.CountByType(ctx, "kb-stats")
	require.NoError(t, err)
	assert.Equal(t, int64(1), counts[types.WikiPageTypeEntity])
	assert.Equal(t, int64(1), counts[types.WikiPageTypeIndex])

	orphans, err := repo.CountOrphans(ctx, "kb-stats")
	require.NoError(t, err)
	assert.Equal(t, int64(0), orphans)

	pages, err := repo.ListAll(ctx, "kb-stats")
	require.NoError(t, err)
	assert.Len(t, pages, 2)
	for _, page := range pages {
		assert.NotEqual(t, types.WikiPageStatusArchived, page.Status)
		assert.Equal(t, "kb-stats", page.KnowledgeBaseID)
	}
}

// makeWikiRevision builds a snapshot row for the given page state.
func makeWikiRevision(page *types.WikiPage, version int, editSource string) *types.WikiPageRevision {
	return &types.WikiPageRevision{
		ID:              uuid.New().String(),
		TenantID:        page.TenantID,
		KnowledgeBaseID: page.KnowledgeBaseID,
		PageID:          page.ID,
		Slug:            page.Slug,
		Version:         version,
		Title:           page.Title,
		PageType:        page.PageType,
		Status:          page.Status,
		Content:         "content of v" + strconv.Itoa(version),
		EditSource:      editSource,
		EditedAt:        time.Now(),
		CreatedAt:       time.Now(),
	}
}

func countWikiRevisions(t *testing.T, db *gorm.DB, pageID string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(&types.WikiPageRevision{}).Where("page_id = ?", pageID).Count(&n).Error)
	return n
}

func TestUpdateWithRevisionRollsBackSnapshotOnVersionConflict(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	page := makeWikiPage("kb-tx", "concept/tx", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	require.NoError(t, db.Create(page).Error)

	// Simulate a writer working from a stale read: it expects v1 while the
	// row has already moved on.
	require.NoError(t, db.Model(&types.WikiPage{}).Where("id = ?", page.ID).
		Update("version", 7).Error)

	stale := *page
	stale.Version = 1
	stale.Content = "loser body"
	err := repo.UpdateWithRevision(ctx, &stale, makeWikiRevision(page, 1, types.WikiEditSourceUser))

	require.ErrorIs(t, err, ErrWikiPageConflict)
	assert.Equal(t, 1, stale.Version, "a rejected write must not leave a bumped version behind")
	assert.Zero(t, countWikiRevisions(t, db, page.ID),
		"the snapshot must roll back with the failed update, or history would list a still-current version")
}

func TestUpdateWithRevisionIgnoresDuplicateSnapshot(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	page := makeWikiPage("kb-dup", "concept/dup", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	require.NoError(t, db.Create(page).Error)
	require.NoError(t, repo.UpdateWithRevision(ctx, page, makeWikiRevision(page, 1, types.WikiEditSourceUser)))
	require.Equal(t, 2, page.Version)

	// A concurrent writer that already snapshotted v1 must not fail here.
	again := *page
	again.Version = 2
	require.NoError(t, repo.UpdateWithRevision(ctx, &again, makeWikiRevision(page, 1, types.WikiEditSourceUser)))
	assert.Equal(t, int64(1), countWikiRevisions(t, db, page.ID))
}

func TestPruneRevisionsKeepsHumanEditsUntilHardCap(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	page := makeWikiPage("kb-prune", "concept/prune", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	require.NoError(t, db.Create(page).Error)

	// v1 is a human edit buried under a long tail of pipeline rewrites.
	require.NoError(t, db.Create(makeWikiRevision(page, 1, types.WikiEditSourceUser)).Error)
	require.NoError(t, db.Create(makeWikiRevision(page, 2, types.WikiEditSourceAgent)).Error)
	for v := 3; v <= 120; v++ {
		require.NoError(t, db.Create(makeWikiRevision(page, v, types.WikiEditSourcePipeline)).Error)
	}

	// Soft cap only: pipeline snapshots below v71 go, the two authored ones stay.
	require.NoError(t, repo.PruneRevisions(ctx, types.WikiRevisionPruneRequest{
		PageID:          page.ID,
		KeepFromVersion: 121 - types.WikiMaxRevisionsPerPage,
		PrunableSources: types.WikiPrunableEditSources,
	}))
	for _, v := range []int{1, 2} {
		_, err := repo.GetRevision(ctx, page.KnowledgeBaseID, page.ID, v)
		require.NoError(t, err, "authored v%d must survive pipeline churn", v)
	}
	_, err := repo.GetRevision(ctx, page.KnowledgeBaseID, page.ID, 3)
	require.ErrorIs(t, err, ErrWikiPageNotFound)
	assert.Equal(t, int64(types.WikiMaxRevisionsPerPage+2), countWikiRevisions(t, db, page.ID))

	// Hard cap ignores authorship.
	require.NoError(t, repo.PruneRevisions(ctx, types.WikiRevisionPruneRequest{
		PageID:              page.ID,
		KeepFromVersion:     121 - types.WikiMaxRevisionsPerPage,
		PrunableSources:     types.WikiPrunableEditSources,
		HardKeepFromVersion: 100,
	}))
	_, err = repo.GetRevision(ctx, page.KnowledgeBaseID, page.ID, 1)
	require.ErrorIs(t, err, ErrWikiPageNotFound)
	assert.Equal(t, int64(21), countWikiRevisions(t, db, page.ID))
}

func TestDeleteRevisionsByPageOnlyTouchesThatPage(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	victim := makeWikiPage("kb-del", "concept/victim", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	bystander := makeWikiPage("kb-del", "concept/bystander", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	require.NoError(t, db.Create(victim).Error)
	require.NoError(t, db.Create(bystander).Error)
	require.NoError(t, db.Create(makeWikiRevision(victim, 1, types.WikiEditSourceUser)).Error)
	require.NoError(t, db.Create(makeWikiRevision(bystander, 1, types.WikiEditSourceUser)).Error)

	require.NoError(t, repo.DeleteRevisionsByPage(ctx, victim.ID))
	assert.Zero(t, countWikiRevisions(t, db, victim.ID))
	assert.Equal(t, int64(1), countWikiRevisions(t, db, bystander.ID))

	// An empty id must not turn into a table-wide delete.
	require.NoError(t, repo.DeleteRevisionsByPage(ctx, ""))
	assert.Equal(t, int64(1), countWikiRevisions(t, db, bystander.ID))
}

func TestDeleteByKnowledgeBaseIDScopesSoftAndHardDeletes(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	victim := makeWikiPage("kb-victim", "concept/victim", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	otherKB := makeWikiPage("kb-other", "concept/other", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	otherTenant := makeWikiPage(
		"kb-victim", "concept/other-tenant", types.WikiPageTypeConcept, types.WikiPageStatusPublished,
	)
	otherTenant.TenantID = 2
	for _, p := range []*types.WikiPage{victim, otherKB, otherTenant} {
		require.NoError(t, db.Create(p).Error)
	}
	require.NoError(t, db.Create(makeWikiRevision(victim, 1, types.WikiEditSourceUser)).Error)
	require.NoError(t, db.Create(makeWikiRevision(otherKB, 1, types.WikiEditSourceUser)).Error)
	require.NoError(t, db.Create(makeWikiRevision(otherTenant, 1, types.WikiEditSourceUser)).Error)

	victimFolder := &types.WikiFolder{
		ID: "f-victim", TenantID: 1, KnowledgeBaseID: "kb-victim",
		Name: "victim", Path: "victim", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	otherFolder := &types.WikiFolder{
		ID: "f-other", TenantID: 1, KnowledgeBaseID: "kb-other",
		Name: "other", Path: "other", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, repo.CreateFolder(ctx, victimFolder))
	require.NoError(t, repo.CreateFolder(ctx, otherFolder))

	victimIssue := &types.WikiPageIssue{
		ID: "i-victim", TenantID: 1, KnowledgeBaseID: "kb-victim",
		Slug: victim.Slug, IssueType: "lint", Description: "victim",
		ReportedBy: "test", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	otherIssue := &types.WikiPageIssue{
		ID: "i-other", TenantID: 1, KnowledgeBaseID: "kb-other",
		Slug: otherKB.Slug, IssueType: "lint", Description: "other",
		ReportedBy: "test", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, repo.CreateIssue(ctx, victimIssue))
	require.NoError(t, repo.CreateIssue(ctx, otherIssue))

	// Empty kbID must not become a table-wide delete.
	require.NoError(t, repo.DeleteByKnowledgeBaseID(ctx, 1, ""))
	require.NoError(t, repo.DeleteFoldersByKnowledgeBaseID(ctx, 1, ""))
	require.NoError(t, repo.DeleteRevisionsByKnowledgeBaseID(ctx, 1, ""))
	require.NoError(t, repo.DeleteIssuesByKnowledgeBaseID(ctx, 1, ""))
	_, err := repo.GetBySlug(ctx, "kb-victim", victim.Slug)
	require.NoError(t, err)

	// Wrong tenant must not touch the victim tenant's rows.
	require.NoError(t, repo.DeleteByKnowledgeBaseID(ctx, 99, "kb-victim"))
	require.NoError(t, repo.DeleteFoldersByKnowledgeBaseID(ctx, 99, "kb-victim"))
	require.NoError(t, repo.DeleteRevisionsByKnowledgeBaseID(ctx, 99, "kb-victim"))
	require.NoError(t, repo.DeleteIssuesByKnowledgeBaseID(ctx, 99, "kb-victim"))
	_, err = repo.GetBySlug(ctx, "kb-victim", victim.Slug)
	require.NoError(t, err)

	require.NoError(t, repo.DeleteByKnowledgeBaseID(ctx, 1, "kb-victim"))
	require.NoError(t, repo.DeleteFoldersByKnowledgeBaseID(ctx, 1, "kb-victim"))
	require.NoError(t, repo.DeleteRevisionsByKnowledgeBaseID(ctx, 1, "kb-victim"))
	require.NoError(t, repo.DeleteIssuesByKnowledgeBaseID(ctx, 1, "kb-victim"))

	_, err = repo.GetBySlug(ctx, "kb-victim", victim.Slug)
	require.ErrorIs(t, err, ErrWikiPageNotFound)
	_, err = repo.GetFolderByID(ctx, "kb-victim", "f-victim")
	require.ErrorIs(t, err, ErrWikiFolderNotFound)
	issues, err := repo.ListIssues(ctx, "kb-victim", "", "")
	require.NoError(t, err)
	assert.Empty(t, issues)
	assert.Zero(t, countWikiRevisions(t, db, victim.ID))

	// Soft-deleted rows remain when queried without the GORM deleted_at filter.
	var pageCount, folderCount, issueCount int64
	require.NoError(t, db.Unscoped().Model(&types.WikiPage{}).
		Where("id = ?", victim.ID).Count(&pageCount).Error)
	require.NoError(t, db.Unscoped().Model(&types.WikiFolder{}).
		Where("id = ?", "f-victim").Count(&folderCount).Error)
	require.NoError(t, db.Unscoped().Model(&types.WikiPageIssue{}).
		Where("id = ?", "i-victim").Count(&issueCount).Error)
	assert.Equal(t, int64(1), pageCount)
	assert.Equal(t, int64(1), folderCount)
	assert.Equal(t, int64(1), issueCount)

	// Other KB and other tenant are untouched.
	_, err = repo.GetBySlug(ctx, "kb-other", otherKB.Slug)
	require.NoError(t, err)
	_, err = repo.GetBySlug(ctx, "kb-victim", otherTenant.Slug)
	require.NoError(t, err)
	_, err = repo.GetFolderByID(ctx, "kb-other", "f-other")
	require.NoError(t, err)
	assert.Equal(t, int64(1), countWikiRevisions(t, db, otherKB.ID))
	assert.Equal(t, int64(1), countWikiRevisions(t, db, otherTenant.ID))
	otherIssues, err := repo.ListIssues(ctx, "kb-other", "", "")
	require.NoError(t, err)
	require.Len(t, otherIssues, 1)
}

// Issue IDs are listed to readers of a KB; updating one must be scoped to the
// KB the caller was authorized for.
func TestUpdateIssueStatus_ScopedToKnowledgeBase(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	require.NoError(t, db.Create(&types.WikiPageIssue{
		ID: "issue-1", TenantID: 7, KnowledgeBaseID: "kb-a", Slug: "page", Status: "pending",
	}).Error)
	repo := &wikiPageRepository{db: db}
	status := func() string {
		var got string
		require.NoError(t, db.Raw(`SELECT status FROM wiki_page_issues WHERE id = 'issue-1'`).Scan(&got).Error)
		return got
	}

	err := repo.UpdateIssueStatus(context.Background(), "kb-b", "issue-1", "resolved")
	require.ErrorIs(t, err, ErrWikiIssueNotFound)
	assert.Equal(t, "pending", status())

	require.NoError(t, repo.UpdateIssueStatus(context.Background(), "kb-a", "issue-1", "resolved"))
	assert.Equal(t, "resolved", status())
	// Setting the same status again is not "not found": both supported
	// databases count matched rows, and updated_at changes anyway.
	require.NoError(t, repo.UpdateIssueStatus(context.Background(), "kb-a", "issue-1", "resolved"))
}

func TestSearchAcross_RanksTitleAboveContentAndStaysInRequestedKBs(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	titleHit := makeWikiPage("kb-b", "entity/wangxin", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	titleHit.Title = "王新"
	titleHit.Content = "unrelated body"
	titleHit.UpdatedAt = time.Now().Add(-time.Hour)

	contentHit := makeWikiPage("kb-a", "entity/huawei", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	contentHit.Title = "华为"
	contentHit.Content = "mentions 王新 in passing"
	contentHit.UpdatedAt = time.Now()

	archived := makeWikiPage("kb-a", "entity/wangxin-old", types.WikiPageTypeEntity, types.WikiPageStatusArchived)
	archived.Title = "王新"

	outside := makeWikiPage("kb-c", "entity/wangxin-other", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	outside.Title = "王新"

	for _, p := range []*types.WikiPage{titleHit, contentHit, archived, outside} {
		require.NoError(t, db.Create(p).Error)
	}

	pages, err := repo.SearchAcross(ctx, []string{"kb-a", "kb-b"}, "王新", 10)
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, titleHit.ID, pages[0].ID, "title match in another KB must outrank a newer body mention")
	assert.Equal(t, contentHit.ID, pages[1].ID)
}

func TestSearch_UsesSharedAcrossQueryForSingleKB(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	hit := makeWikiPage("kb-a", "concept/deploy", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	hit.Title = "部署"
	miss := makeWikiPage("kb-b", "concept/deploy-other", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	miss.Title = "部署"
	require.NoError(t, db.Create(hit).Error)
	require.NoError(t, db.Create(miss).Error)

	pages, err := repo.Search(ctx, "kb-a", "部署", 10)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	assert.Equal(t, hit.ID, pages[0].ID)
}

func TestSearchAcross_ClampsLimit(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		p := makeWikiPage("kb-a", "entity/p"+strconv.Itoa(i), types.WikiPageTypeEntity, types.WikiPageStatusPublished)
		p.Title = "match-term"
		p.UpdatedAt = time.Now().Add(time.Duration(i) * time.Minute)
		require.NoError(t, db.Create(p).Error)
	}

	pages, err := repo.SearchAcross(ctx, []string{"kb-a"}, "match-term", 2)
	require.NoError(t, err)
	require.Len(t, pages, 2)

	empty, err := repo.SearchAcross(ctx, nil, "match-term", 10)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestFindSimilarPagesSQLiteRanksAndFiltersCandidates(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	exact := makeWikiPage("kb-a", "entity/acme-corporation", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	exact.Title = "Acme Corporation"
	partial := makeWikiPage("kb-a", "concept/acme-corp", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	partial.Title = "Acme Corp"
	unrelated := makeWikiPage("kb-a", "entity/other", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	unrelated.Title = "Different Company"
	archived := makeWikiPage("kb-a", "entity/acme-archived", types.WikiPageTypeEntity, types.WikiPageStatusArchived)
	archived.Title = "Acme Corporation"
	wrongType := makeWikiPage("kb-a", "summary/acme", "summary", types.WikiPageStatusPublished)
	wrongType.Title = "Acme Corporation"
	otherKB := makeWikiPage("kb-b", "entity/acme-other", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	otherKB.Title = "Acme Corporation"
	for _, page := range []*types.WikiPage{exact, partial, unrelated, archived, wrongType, otherKB} {
		require.NoError(t, db.Create(page).Error)
	}

	pages, err := repo.FindSimilarPages(ctx, "kb-a", "Acme Corporation", nil, 1)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	assert.Equal(t, exact.Slug, pages[0].Slug)

	pages, err = repo.FindSimilarPages(ctx, "kb-a", "Acme Corporation", nil, 10)
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, []string{exact.Slug, partial.Slug}, []string{pages[0].Slug, pages[1].Slug})

	pages, err = repo.FindSimilarPages(ctx, "kb-a", "zzzz", nil, 10)
	require.NoError(t, err)
	assert.Empty(t, pages)
}

func TestFindSimilarPagesSQLiteOrdersEqualScoresBySlug(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	zulu := makeWikiPage("kb-a", "entity/zulu", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	zulu.Title = "Acme"
	alpha := makeWikiPage("kb-a", "entity/alpha", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	alpha.Title = "Acme"
	require.NoError(t, db.Create(zulu).Error)
	require.NoError(t, db.Create(alpha).Error)

	pages, err := repo.FindSimilarPages(ctx, "kb-a", "Acme", nil, 10)
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, []string{alpha.Slug, zulu.Slug}, []string{pages[0].Slug, pages[1].Slug})
}

func TestWikiTitleTrigramsAndJaccard(t *testing.T) {
	assert.Empty(t, wikiTitleTrigrams("  \t"))
	assert.Equal(t, 1.0, wikiTrigramJaccard(wikiTitleTrigrams("Acme"), wikiTitleTrigrams("Acme")))
	assert.Equal(t, 1.0, wikiTrigramJaccard(wikiTitleTrigrams("ACME"), wikiTitleTrigrams("acme")))
	assert.Zero(t, wikiTrigramJaccard(wikiTitleTrigrams("Acme"), wikiTitleTrigrams("Different")))
	assert.Greater(t, wikiTrigramJaccard(wikiTitleTrigrams("Acme Corporation"), wikiTitleTrigrams("Acme Corp")), 0.0)
}

func TestSearchAcross_SQLiteLikeEscapesWildcards(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	literalPct := makeWikiPage("kb-a", "entity/pct", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	literalPct.Title = "100% done"
	other := makeWikiPage("kb-a", "entity/other", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	other.Title = "other page"
	literalUnderscore := makeWikiPage("kb-a", "entity/under", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	literalUnderscore.Title = "a_b"
	plain := makeWikiPage("kb-a", "entity/plain", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	plain.Title = "axb"
	for _, p := range []*types.WikiPage{literalPct, other, literalUnderscore, plain} {
		require.NoError(t, db.Create(p).Error)
	}

	pages, err := repo.SearchAcross(ctx, []string{"kb-a"}, "%", 10)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	assert.Equal(t, literalPct.ID, pages[0].ID)

	pages, err = repo.SearchAcross(ctx, []string{"kb-a"}, "100%", 10)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	assert.Equal(t, literalPct.ID, pages[0].ID)

	pages, err = repo.SearchAcross(ctx, []string{"kb-a"}, "a_b", 10)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	assert.Equal(t, literalUnderscore.ID, pages[0].ID)
}

func TestSearchLiteral_FiltersPageTypesBeforeLimitingResults(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	ctx := context.Background()
	const query = "显微镜校准"
	index := makeWikiPage("kb-a", "index", types.WikiPageTypeIndex, types.WikiPageStatusPublished)
	index.Title = query
	entity := makeWikiPage("kb-a", "entity/calibration-lab", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	entity.Title = query
	concept := makeWikiPage("kb-a", "concept/calibration", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	concept.Content = query
	summary := makeWikiPage("kb-a", "summary/calibration", types.WikiPageTypeSummary, types.WikiPageStatusPublished)
	summary.Summary = query
	archived := makeWikiPage("kb-a", "concept/archived", types.WikiPageTypeConcept, types.WikiPageStatusArchived)
	archived.Title = query
	other := makeWikiPage("kb-b", "concept/foreign", types.WikiPageTypeConcept, types.WikiPageStatusPublished)
	other.Title = query
	for _, page := range []*types.WikiPage{index, entity, concept, summary, archived, other} {
		require.NoError(t, db.Create(page).Error)
	}

	pages, err := repo.SearchLiteral(ctx, "kb-a", query, 2)
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.ElementsMatch(t, []string{entity.ID, index.ID}, []string{pages[0].ID, pages[1].ID})

	pages, err = repo.SearchLiteral(ctx, "kb-a", query, 2, types.WikiPageTypeConcept, types.WikiPageTypeSummary)
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, summary.ID, pages[0].ID)
	assert.Equal(t, concept.ID, pages[1].ID)
}

func TestWikiTitleTrigramsWordBoundaries(t *testing.T) {
	for _, tt := range []struct{ name, left, right string }{
		{"punctuation", "a-b", "a b"},
		{"word order", "a b", "b a"},
		{"repeated whitespace", "a\t  b", "a b"},
		{"unicode words", "甲-乙", "甲 乙"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, wikiTitleTrigrams(tt.left), wikiTitleTrigrams(tt.right))
			assert.Equal(t, 1.0, wikiTrigramJaccard(wikiTitleTrigrams(tt.left), wikiTitleTrigrams(tt.right)))
		})
	}
	assert.Empty(t, wikiTitleTrigrams("--- !!!"))
	assert.Equal(t, map[string]struct{}{
		"  f": {}, " fo": {}, "foo": {}, "oo ": {},
		"  b": {}, " ba": {}, "bar": {}, "ar ": {},
	}, wikiTitleTrigrams("foo|bar"))
}

func TestFindSimilarPagesSQLitePunctuationVariants(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := NewWikiPageRepository(db)
	page := makeWikiPage("kb-a", "entity/a-b", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	page.Title = "A-B"
	require.NoError(t, db.Create(page).Error)

	pages, err := repo.FindSimilarPages(context.Background(), "kb-a", "A B", nil, 10)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	assert.Equal(t, page.Slug, pages[0].Slug)
}

func TestCreateWikiPageRequiresActiveKnowledgeBase(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	require.NoError(t, db.Exec(knowledgeBasesTestDDL).Error)
	kb := makeKB(nil)
	require.NoError(t, db.Create(kb).Error)
	ctx := context.Background()
	wiki := NewWikiPageRepository(db)
	wrongTenant := makeWikiPage(kb.ID, "entity/wrong-owner", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	wrongTenant.TenantID = kb.TenantID + 1
	require.ErrorIs(t, wiki.Create(ctx, wrongTenant), ErrKnowledgeBaseNotFound)

	page := makeWikiPage(kb.ID, "entity/before-delete", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	require.NoError(t, wiki.Create(ctx, page))

	require.NoError(t, NewKnowledgeBaseRepository(db).DeleteKnowledgeBase(ctx, kb.ID))
	require.NoError(t, wiki.DeleteByKnowledgeBaseID(ctx, kb.TenantID, kb.ID))
	late := makeWikiPage(kb.ID, "entity/late", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	require.ErrorIs(t, wiki.Create(ctx, late), ErrKnowledgeBaseNotFound)

	var rows int64
	require.NoError(t, db.Model(&types.WikiPage{}).Where("knowledge_base_id = ?", kb.ID).Count(&rows).Error)
	require.Zero(t, rows)
}

func TestCreateWikiPageWaitsForKnowledgeBaseDeletionPostgres(t *testing.T) {
	db := setupWikiSnapshotPostgresDB(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}))
	kb := makeKB(nil)
	require.NoError(t, db.Create(kb).Error)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	deleting := db.WithContext(ctx).Begin()
	require.NoError(t, deleting.Error)
	defer deleting.Rollback()
	require.NoError(t, NewKnowledgeBaseRepository(deleting).DeleteKnowledgeBase(ctx, kb.ID))

	late := makeWikiPage(kb.ID, "entity/late", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '100ms'").Error; err != nil {
			return err
		}
		return NewWikiPageRepository(tx).Create(ctx, late)
	})
	var lockError *pgconn.PgError
	require.ErrorAs(t, err, &lockError)
	require.Equal(t, "55P03", lockError.Code)

	require.NoError(t, deleting.Commit().Error)
	require.ErrorIs(t, NewWikiPageRepository(db).Create(ctx, late), ErrKnowledgeBaseNotFound)
}

// TestWikiPageRepositoryGetOrCreate covers the idempotent insert behind
// Tencent/WeKnora#5656: two ingest batches can both decide a slug is
// missing from the pre-reduce snapshot and then collide on the unique
// index idx_wiki_pages_kb_slug. The loser must get the winner's row
// back instead of a 23505 that every retry replays.
func TestWikiPageRepositoryGetOrCreate(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}))
	require.NoError(t, db.Exec(`
		CREATE UNIQUE INDEX idx_wiki_pages_kb_slug
		ON wiki_pages (knowledge_base_id, slug)
		WHERE deleted_at IS NULL
	`).Error)

	ctx := context.Background()
	repo := NewWikiPageRepository(db)

	kbA := makeKB(nil)
	kbB := makeKB(nil)
	require.NoError(t, db.Create(kbA).Error)
	require.NoError(t, db.Create(kbB).Error)

	// First writer wins and is reported as created.
	first := makeWikiPage(kbA.ID, "entity/acme", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	got, created, err := repo.GetOrCreate(ctx, first)
	require.NoError(t, err)
	require.True(t, created)
	require.Equal(t, first.ID, got.ID)

	// Second writer with the same slug loses the race: no error, the
	// winner's row comes back untouched.
	loser := makeWikiPage(kbA.ID, "entity/acme", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	loser.Content = "loser content must not overwrite the winner"
	got, created, err = repo.GetOrCreate(ctx, loser)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first.ID, got.ID)
	require.Equal(t, "body of entity/acme", got.Content)

	// The strict Create still rejects the duplicate, so interactive
	// page creation keeps failing loudly instead of silently no-opping.
	duplicate := makeWikiPage(kbA.ID, "entity/acme", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	require.Error(t, repo.Create(ctx, duplicate))

	// Same slug in another knowledge base is a different page.
	otherKB := makeWikiPage(kbB.ID, "entity/acme", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	got, created, err = repo.GetOrCreate(ctx, otherKB)
	require.NoError(t, err)
	require.True(t, created)
	require.Equal(t, otherKB.ID, got.ID)

	// A soft-deleted row does not block a fresh insert under the same
	// slug: the partial index only covers live rows.
	require.NoError(t, db.Delete(&types.WikiPage{}, "id = ?", first.ID).Error)
	revival := makeWikiPage(kbA.ID, "entity/acme", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	got, created, err = repo.GetOrCreate(ctx, revival)
	require.NoError(t, err)
	require.True(t, created)
	require.Equal(t, revival.ID, got.ID)

	// A page for a missing knowledge base is still refused.
	ghost := makeWikiPage("kb-does-not-exist", "entity/ghost", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
	_, _, err = repo.GetOrCreate(ctx, ghost)
	require.ErrorIs(t, err, ErrKnowledgeBaseNotFound)
}

func TestListBySourceRefAndSlugs_MatchesBareAndTitledRefs(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			var db *gorm.DB
			if backend == "postgres" {
				db = setupWikiSnapshotPostgresDB(t)
			} else {
				db = setupWikiPagesTestDB(t)
			}
			repo := NewWikiPageRepository(db)
			ctx := context.Background()

			const (
				kbID      = "kb-source-refs"
				targetKID = "doc_1%a"
			)

			bare := makeWikiPage(kbID, "entity/bare", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
			bare.SourceRefs = types.StringArray{targetKID}

			titled := makeWikiPage(kbID, "entity/titled", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
			titled.SourceRefs = types.StringArray{
				"doc-other|Other",
				targetKID + "|中文标题 | With Pipe",
			}

			decoyWildcard := makeWikiPage(
				kbID, "entity/decoy-wildcard", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
			)
			decoyWildcard.SourceRefs = types.StringArray{"docX100a|Decoy"}

			decoyPrefix := makeWikiPage(
				kbID, "entity/decoy-prefix", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
			)
			decoyPrefix.SourceRefs = types.StringArray{targetKID + "-extra|Prefix Decoy"}

			decoyCase := makeWikiPage(
				kbID, "entity/decoy-case", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
			)
			decoyCase.SourceRefs = types.StringArray{strings.ToUpper(targetKID) + "|Case Decoy"}

			decoyTitle := makeWikiPage(
				kbID, "entity/decoy-title", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
			)
			decoyTitle.SourceRefs = types.StringArray{"doc-unrelated|Mentions " + targetKID + "|fake"}

			jsonNull := makeWikiPage(kbID, "entity/json-null", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
			emptyRefs := makeWikiPage(kbID, "entity/empty", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
			emptyRefs.SourceRefs = types.StringArray{}

			sqlNull := makeWikiPage(kbID, "entity/sql-null", types.WikiPageTypeEntity, types.WikiPageStatusPublished)

			deleted := makeWikiPage(kbID, "entity/deleted", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
			deleted.SourceRefs = types.StringArray{targetKID + "|Deleted"}

			otherKB := makeWikiPage(
				"kb-other", "entity/other-kb", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
			)
			otherKB.SourceRefs = types.StringArray{targetKID + "|Other KB"}

			for _, p := range []*types.WikiPage{
				bare, titled, decoyWildcard, decoyPrefix, decoyCase, decoyTitle,
				jsonNull, emptyRefs, sqlNull, deleted, otherKB,
			} {
				require.NoError(t, db.Create(p).Error)
			}
			require.NoError(t, db.Exec("UPDATE wiki_pages SET source_refs = NULL WHERE id = ?", sqlNull.ID).Error)
			require.NoError(t, db.Delete(deleted).Error)

			wantSlugs := []string{bare.Slug, titled.Slug}
			if backend == "sqlite" {
				// Seed rows covering padded refs, SQLite TEXT storage class,
				// non-array JSON, and corrupted JSON so json_each() stays resilient.
				padded := makeWikiPage(
					kbID, "entity/padded", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
				)
				padded.SourceRefs = types.StringArray{" " + targetKID + " |Padded Title"}
				textRow := makeWikiPage(
					kbID, "entity/text-stored", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
				)
				nonArray := makeWikiPage(
					kbID, "entity/non-array", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
				)
				malformed := makeWikiPage(
					kbID, "entity/malformed", types.WikiPageTypeEntity, types.WikiPageStatusPublished,
				)
				for _, p := range []*types.WikiPage{padded, textRow, nonArray, malformed} {
					require.NoError(t, db.Create(p).Error)
				}
				require.NoError(t, db.Exec(
					"UPDATE wiki_pages SET source_refs = ? WHERE id = ?",
					`["`+targetKID+`|Stored As Text"]`, textRow.ID,
				).Error)
				require.NoError(t, db.Exec(
					"UPDATE wiki_pages SET source_refs = ? WHERE id = ?",
					`{"unexpected":"object"}`, nonArray.ID,
				).Error)
				require.NoError(t, db.Exec(
					"UPDATE wiki_pages SET source_refs = ? WHERE id = ?",
					`not-valid-json`, malformed.ID,
				).Error)
				wantSlugs = append(wantSlugs, padded.Slug, textRow.Slug)
			}

			pages, err := repo.ListBySourceRef(ctx, kbID, targetKID)
			require.NoError(t, err)
			gotPageSlugs := make([]string, 0, len(pages))
			for _, p := range pages {
				gotPageSlugs = append(gotPageSlugs, p.Slug)
				assert.NotEmpty(t, p.SourceRefs, "scanned source_refs must survive for %s", p.Slug)
			}
			assert.ElementsMatch(t, wantSlugs, gotPageSlugs)

			slugs, err := repo.ListSlugsBySourceRef(ctx, kbID, targetKID)
			require.NoError(t, err)
			assert.ElementsMatch(t, wantSlugs, slugs)

			// Empty or absent knowledge IDs return empty without error.
			emptyPages, err := repo.ListBySourceRef(ctx, kbID, "")
			require.NoError(t, err)
			assert.Empty(t, emptyPages)

			emptySlugs, err := repo.ListSlugsBySourceRef(ctx, kbID, "")
			require.NoError(t, err)
			assert.Empty(t, emptySlugs)

			missingPages, err := repo.ListBySourceRef(ctx, kbID, "doc-does-not-exist")
			require.NoError(t, err)
			assert.Empty(t, missingPages)
		})
	}
}

func TestListSummariesByKnowledgeIDs_MatchesBareAndTitledRefs(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			var db *gorm.DB
			if backend == "postgres" {
				db = setupWikiSnapshotPostgresDB(t)
			} else {
				db = setupWikiPagesTestDB(t)
			}
			repo := NewWikiPageRepository(db)
			ctx := context.Background()

			const kbID = "kb-summary-refs"

			sumBare := makeWikiPage(kbID, "summary/doc-1", types.WikiPageTypeSummary, types.WikiPageStatusPublished)
			sumBare.Content = "summary content 1"
			sumBare.SourceRefs = types.StringArray{"doc-1"}

			sumTitled := makeWikiPage(kbID, "summary/doc-2", types.WikiPageTypeSummary, types.WikiPageStatusPublished)
			sumTitled.Content = "summary content 2"
			sumTitled.SourceRefs = types.StringArray{"doc-2|Second Doc | v2", "doc-3|Third Doc"}

			sumArchived := makeWikiPage(
				kbID, "summary/archived", types.WikiPageTypeSummary, types.WikiPageStatusArchived,
			)
			sumArchived.Content = "archived content"
			sumArchived.SourceRefs = types.StringArray{"doc-archived|Archived"}

			entitySame := makeWikiPage(kbID, "entity/doc-1", types.WikiPageTypeEntity, types.WikiPageStatusPublished)
			entitySame.Content = "entity content must not be returned"
			entitySame.SourceRefs = types.StringArray{"doc-1|Doc One"}

			sumNull := makeWikiPage(kbID, "summary/null", types.WikiPageTypeSummary, types.WikiPageStatusPublished)
			sumSQLNull := makeWikiPage(
				kbID, "summary/sql-null", types.WikiPageTypeSummary, types.WikiPageStatusPublished,
			)

			otherKB := makeWikiPage(
				"kb-other", "summary/other-kb", types.WikiPageTypeSummary, types.WikiPageStatusPublished,
			)
			otherKB.Content = "other kb content"
			otherKB.SourceRefs = types.StringArray{"doc-other-kb|Other KB"}

			for _, p := range []*types.WikiPage{
				sumBare, sumTitled, sumArchived, entitySame, sumNull, sumSQLNull, otherKB,
			} {
				require.NoError(t, db.Create(p).Error)
			}
			require.NoError(t, db.Exec("UPDATE wiki_pages SET source_refs = NULL WHERE id = ?", sumSQLNull.ID).Error)

			// Multi-ID lookup exercises the IN ? branch on SQLite and OR clauses on PostgreSQL.
			got, err := repo.ListSummariesByKnowledgeIDs(
				ctx, kbID,
				[]string{"", "doc-1", "doc-2", "doc-1", "doc-archived", "doc-other-kb", "doc-missing"},
			)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{
				"doc-1": "summary content 1",
				"doc-2": "summary content 2",
			}, got)

			// Single-ID lookup exercises the = ? branch on SQLite.
			single, err := repo.ListSummariesByKnowledgeIDs(ctx, kbID, []string{"doc-3"})
			require.NoError(t, err)
			assert.Equal(t, map[string]string{
				"doc-3": "summary content 2",
			}, single)

			// Empty / blank inputs short-circuit cleanly.
			none, err := repo.ListSummariesByKnowledgeIDs(ctx, kbID, nil)
			require.NoError(t, err)
			assert.Nil(t, none)

			blank, err := repo.ListSummariesByKnowledgeIDs(ctx, kbID, []string{""})
			require.NoError(t, err)
			assert.Nil(t, blank)
		})
	}
}
