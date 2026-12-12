package postgres

import (
	"strings"
	"testing"

	"gorm.io/gorm/clause"
)

// ParadeDB parses || inside a BM25 query as its "match any" operator, so the
// generated-question exclusion used to make every keyword query fail with
// "Unsupported query shape (SQLSTATE XX000)". concat() keeps the SQL standard
// operator out of the statement.
func TestGeneratedQuestionExclusionClauseUsesConcat(t *testing.T) {
	exclusion := generatedQuestionExclusionClause([]string{"kb-1", "kb-2"})
	if exclusion == nil {
		t.Fatal("expected a clause for a non-empty KB list")
	}
	expr, ok := exclusion.(clause.Expr)
	if !ok {
		t.Fatalf("want clause.Expr, got %T", exclusion)
	}
	if strings.Contains(expr.SQL, "||") {
		t.Fatalf("clause still contains ||: %s", expr.SQL)
	}
	if !strings.Contains(expr.SQL, "starts_with(source_id, concat(chunk_id, '-'))") {
		t.Fatalf("clause does not build the prefix with concat: %s", expr.SQL)
	}
	if len(expr.Vars) != 2 {
		t.Fatalf("want 2 placeholder vars, got %d", len(expr.Vars))
	}
}

func TestGeneratedQuestionExclusionClauseEmptyList(t *testing.T) {
	if got := generatedQuestionExclusionClause(nil); got != nil {
		t.Fatalf("want nil clause for an empty KB list, got %v", got)
	}
}
