package postgres

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"

	"github.com/Tencent/WeKnora/internal/logger"
)

// Exact vector search for small candidate sets.
//
// HNSW is approximate. When the filtered candidate set is small enough, an
// exact scan returns the true nearest neighbours at low cost: about 28 ms for
// 30,000 halfvec(1024) rows. Below a configurable size the exact result is
// therefore cheap. The candidate count is bounded with LIMIT, so the check
// costs at most maxRows+1 index-filtered rows.

// exactSearchMaxRowsFromEnv reads PG_VECTOR_EXACT_SEARCH_MAX_ROWS (0 or unset = off).
func exactSearchMaxRowsFromEnv() int {
	n, err := strconv.Atoi(os.Getenv("PG_VECTOR_EXACT_SEARCH_MAX_ROWS"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

var placeholderRE = regexp.MustCompile(`\$(\d+)`)

// shiftPlaceholders renumbers $n to $(n+delta) so a WHERE clause built for the
// vector query (where $1 is the query vector) can run without that argument.
func shiftPlaceholders(clause string, delta int) string {
	return placeholderRE.ReplaceAllStringFunc(clause, func(m string) string {
		n, _ := strconv.Atoi(m[1:])
		return "$" + strconv.Itoa(n+delta)
	})
}

// useExactVectorSearch reports whether the rows matching whereClause are at
// most g.exactSearchMaxRows. filterVars are the vector query's arguments
// without the leading query vector. Any error keeps the HNSW path.
func (g *pgRepository) useExactVectorSearch(ctx context.Context, whereClause string, filterVars []interface{}) bool {
	if g.exactSearchMaxRows <= 0 {
		return false
	}
	countSQL := fmt.Sprintf("SELECT count(*) FROM (SELECT 1 FROM embeddings %s LIMIT %d) AS c",
		shiftPlaceholders(whereClause, -1), g.exactSearchMaxRows+1)
	var n int64
	if err := g.db.WithContext(ctx).Raw(countSQL, filterVars...).Scan(&n).Error; err != nil {
		logger.GetLogger(ctx).Warnf("[Postgres] Candidate count for exact vector search failed, using HNSW: %v", err)
		return false
	}
	exact := n <= int64(g.exactSearchMaxRows)
	logger.GetLogger(ctx).Debugf("[Postgres] Vector candidates %d (limit %d): exact=%v", n, g.exactSearchMaxRows, exact)
	return exact
}
