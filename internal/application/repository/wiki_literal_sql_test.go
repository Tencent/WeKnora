package repository

import (
	"context"
	"database/sql/driver"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestWikiSearchLiteralPostgresUsesBoundEscapedPattern(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repo := NewWikiPageRepository(db)
	for _, tc := range []struct {
		query   string
		literal bool
	}{
		{`C++`, true}, {`a.b`, true}, {`dir\file`, true}, {`x' OR 1=1 --`, true}, {`stardust|skyvault`, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			pattern := tc.query
			if tc.literal {
				pattern = regexp.QuoteMeta(pattern)
			}
			args := []driver.Value{
				pattern, pattern, pattern, pattern, "kb-1",
				pattern, pattern, pattern, pattern, "archived", int64(10),
			}
			expected := mock.ExpectQuery(`SELECT .*~\* \$1`).WithArgs(args...)
			expected.WillReturnRows(sqlmock.NewRows([]string{"id"}))
			if tc.literal {
				_, err = repo.SearchLiteral(context.Background(), "kb-1", tc.query, 10)
			} else {
				_, err = repo.Search(context.Background(), "kb-1", tc.query, 10)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWikiSourceRefsPostgresUsesJSONBContainmentAndEscapedLike(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repo := NewWikiPageRepository(db)
	ctx := context.Background()

	const kid = `doc_1%a`
	const wantNeedle = `["doc_1%a"]`
	const wantLike = `%"doc\_1\%a|%`

	t.Run("ListBySourceRef", func(t *testing.T) {
		mock.ExpectQuery(
			`SELECT \* FROM "wiki_pages" WHERE knowledge_base_id = \$1 AND `+
				`\(\(source_refs @> \$2::jsonb OR source_refs::text LIKE \$3 ESCAPE \$4\)\)`,
		).WithArgs("kb-1", wantNeedle, wantLike, `\`).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		_, err := repo.ListBySourceRef(ctx, "kb-1", kid)
		if err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("ListSlugsBySourceRef", func(t *testing.T) {
		mock.ExpectQuery(
			`SELECT "slug" FROM "wiki_pages" WHERE knowledge_base_id = \$1 AND `+
				`\(\(source_refs @> \$2::jsonb OR source_refs::text LIKE \$3 ESCAPE \$4\)\)`,
		).WithArgs("kb-1", wantNeedle, wantLike, `\`).
			WillReturnRows(sqlmock.NewRows([]string{"slug"}))
		_, err := repo.ListSlugsBySourceRef(ctx, "kb-1", kid)
		if err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("ListSummariesByKnowledgeIDs", func(t *testing.T) {
		mock.ExpectQuery(
			`SELECT "content","source_refs" FROM "wiki_pages" WHERE `+
				`\(knowledge_base_id = \$1 AND page_type = \$2 AND status <> \$3\) AND `+
				`\(\(source_refs @> \$4::jsonb OR source_refs::text LIKE \$5 ESCAPE \$6 OR `+
				`source_refs @> \$7::jsonb OR source_refs::text LIKE \$8 ESCAPE \$9\)\)`,
		).WithArgs(
			"kb-1", "summary", "archived",
			wantNeedle, wantLike, `\`,
			`["doc-2"]`, `%"doc-2|%`, `\`,
		).WillReturnRows(sqlmock.NewRows([]string{"content", "source_refs"}))
		_, err := repo.ListSummariesByKnowledgeIDs(ctx, "kb-1", []string{kid, "doc-2", kid})
		if err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

// TestList_QueryPostgresPredicateMatchesTitleFTSOrTextFields pins the
// PostgreSQL keyword predicate of wiki_pages List: full-text search over the
// title-only tsvector (idx_wiki_pages_fulltext_title, migration 000143) OR
// ILIKE over title, content and aliases with the escaped %pattern%. Chinese
// queries cannot match the FTS branch — the 'simple' tokenizer turns a whole
// Chinese phrase into a single lexeme — so the ILIKE branches are what make
// substring search work for CJK content, matching the SQLite branch's field
// coverage.
func TestList_QueryPostgresPredicateMatchesTitleFTSOrTextFields(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repo := NewWikiPageRepository(db)

	const predicate = `to_tsvector\('simple', coalesce\(title, ''\)\) @@ plainto_tsquery\('simple', \$2\) OR ` +
		`coalesce\(title, ''\) ILIKE \$3 ESCAPE \$4 OR ` +
		`coalesce\(content, ''\) ILIKE \$5 ESCAPE \$6 OR ` +
		`aliases::text ILIKE \$7 ESCAPE \$8\)\)`

	mock.ExpectQuery(`SELECT count\(\*\) FROM "wiki_pages" WHERE knowledge_base_id = \$1 AND \(\(`+predicate).
		WithArgs("kb-zh", "数据安全", "%数据安全%", `\`, "%数据安全%", `\`, "%数据安全%", `\`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`FROM "wiki_pages" WHERE knowledge_base_id = \$1 AND \(\(` + predicate).
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug"}))

	pages, total, err := repo.List(context.Background(), &types.WikiPageListRequest{
		KnowledgeBaseID: "kb-zh",
		Query:           "数据安全",
		Page:            1,
		PageSize:        10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("total = %d, want 1", total)
	}
	if len(pages) != 0 {
		t.Fatalf("pages = %d, want 0 (mocked rows carry only id/slug)", len(pages))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
