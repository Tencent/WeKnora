package postgres

import (
	"context"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm/clause"

	"github.com/Tencent/WeKnora/internal/logger"
)

const (
	keywordContentField = "content"
	// keywordStemField is an optional second copy of content in the BM25 index,
	// tokenized with a stemmer. See "Word stems for keyword search" in
	// website-docs/03-features/05-retrieval-engines.md.
	keywordStemField = "content_stem"

	// keywordStemTTL bounds how long a replaced index goes unnoticed.
	keywordStemTTL = time.Minute
)

// unspacedScript matches text that chinese_lindera segments and a
// whitespace-based tokenizer does not.
var unspacedScript = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}\p{Thai}]`)

// hasKeywordStemField reports whether the BM25 index carries content_stem. The
// index definition is the only switch, so code and index cannot disagree for
// longer than keywordStemTTL. A failed lookup keeps the search on content.
func (g *pgRepository) hasKeywordStemField(ctx context.Context) bool {
	g.keywordStemMu.Lock()
	defer g.keywordStemMu.Unlock()
	if !g.keywordStemRead.IsZero() && time.Since(g.keywordStemRead) < keywordStemTTL {
		return g.keywordStem
	}
	var definition string
	if err := g.db.WithContext(ctx).
		Raw(`SELECT coalesce(pg_get_indexdef(to_regclass('embeddings_search_idx')), '')`).
		Scan(&definition).Error; err != nil {
		logger.GetLogger(ctx).Warnf("[Postgres] Read keyword index definition: %v", err)
		return false
	}
	g.keywordStem = strings.Contains(definition, `"`+keywordStemField+`"`)
	g.keywordStemRead = time.Now()
	return g.keywordStem
}

// keywordMatch matches any token of the query with ParadeDB's ||| operator.
func (g *pgRepository) keywordMatch(ctx context.Context, query string) clause.Expression {
	column := keywordContentField
	if !unspacedScript.MatchString(query) && g.hasKeywordStemField(ctx) {
		column = "content::pdb.alias('" + keywordStemField + "')"
	}
	return clause.Expr{SQL: column + " ||| ?", Vars: []interface{}{query}}
}
