package repository

import (
	"context"
	"database/sql/driver"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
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
