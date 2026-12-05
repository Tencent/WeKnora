//go:build cgo

package utils

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLRewriteRejectsChangedStructure(t *testing.T) {
	// One quoted window name must never turn into two window definitions.
	// The join alias is another identifier the deparser can lose quotes around.
	for _, q := range []string{
		`SELECT 1 FROM chunks WINDOW "w AS (), extra" AS ()`,
		`SELECT 1 FROM chunks c JOIN knowledges k USING (id) AS "two words"`,
	} {
		out, validation, err := ValidateAndSecureSQL(q,
			WithSecurityDefaults(7), WithSoftDeleteFilter("chunks", "knowledges"),
			WithHiddenKBFilter(), WithChunkEnabledFilter(), WithInjectionRiskCheck(),
			WithSearchScopes([]SearchScope{{TenantID: 7, KnowledgeBaseID: "kb"}}),
		)
		require.Error(t, err)
		require.False(t, validation.Valid)
		require.Empty(t, out)
		require.Empty(t, InjectAndConditions(q, "true"))
	}
}

func TestSQLRewriteAcceptsEquivalentPredicates(t *testing.T) {
	for _, q := range []string{
		`SELECT id FROM chunks WHERE enabled AND (id IS NOT NULL AND content <> '') ORDER BY id LIMIT 10;`,
		`SELECT "My Table".id FROM chunks AS "My Table" WHERE id IS NULL OR id = 'WHERE'`,
		`SELECT count(*) OVER w FROM chunks WINDOW w AS (ORDER BY id)`,
	} {
		out, _, err := ValidateAndSecureSQL(
			q, WithAllowedTables("chunks"), WithTenantIsolation(7, "chunks"), WithSoftDeleteFilter("chunks"),
		)
		require.NoError(t, err, q)
		require.Contains(t, out, "tenant_id = 7")
	}
}
