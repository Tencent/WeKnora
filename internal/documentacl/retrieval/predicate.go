// Package retrieval integrates document authorization with PostgreSQL retrieval.
package retrieval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
)

// ErrInvalidScope reports an invalid caller or knowledge base scope for retrieval.
var ErrInvalidScope = errors.New("invalid document ACL scope")

// Target is a native-authorized knowledge base and its verified owner.
type Target struct {
	KnowledgeBaseID string `json:"knowledge_base_id"`
	TenantID        int64  `json:"tenant_id"`
}

// PostgresPredicate is a parameterized predicate for the embeddings table.
// The zero value denies all rows.
type PostgresPredicate struct {
	args        []any
	targetCount int
}

// NewPostgresPredicate validates and binds a caller and knowledge base targets for SQL prefiltering.
func NewPostgresPredicate(targets []Target, p policy.Principal) (PostgresPredicate, error) {
	if len(targets) == 0 || p.TenantID <= 0 || strings.TrimSpace(p.ID) == "" {
		return PostgresPredicate{}, ErrInvalidScope
	}
	switch p.Kind {
	case policy.User, policy.APIKey, policy.MCPEndpoint, policy.IMUser, policy.EmbedViewer:
		if p.Namespace != "" {
			return PostgresPredicate{}, ErrInvalidScope
		}
	case policy.ExternalUser:
		if strings.TrimSpace(p.Namespace) == "" {
			return PostgresPredicate{}, ErrInvalidScope
		}
	default:
		return PostgresPredicate{}, ErrInvalidScope
	}
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		if t.TenantID <= 0 || t.KnowledgeBaseID == "" || seen[t.KnowledgeBaseID] {
			return PostgresPredicate{}, ErrInvalidScope
		}
		seen[t.KnowledgeBaseID] = true
	}
	encoded, err := json.Marshal(targets)
	if err != nil {
		return PostgresPredicate{}, err
	}
	return PostgresPredicate{
		args:        []any{string(encoded), string(p.Kind), p.ID, p.Namespace},
		targetCount: len(targets),
	}, nil
}

// SQL emits GORM placeholders when firstParameter is zero, or numbered
// PostgreSQL placeholders beginning at firstParameter otherwise.
func (p PostgresPredicate) SQL(firstParameter int) (string, []any) {
	return p.documentSQL(firstParameter, "")
}

// OrderedVectorSQL keeps authorization correlated to each vector index
// candidate, avoiding a whole-library semi-join before the ordered limit.
func (p PostgresPredicate) OrderedVectorSQL(firstParameter int) (string, []any) {
	return p.documentSQL(firstParameter, "\n\tOFFSET 0")
}

func (p PostgresPredicate) documentSQL(firstParameter int, suffix string) (string, []any) {
	if len(p.args) == 0 || firstParameter < 0 {
		return "FALSE", nil
	}
	query := "EXISTS (SELECT 1 " + documentAuthorization + documentEmbeddingBinding + suffix + "\n)"
	return numberedSQL(query, firstParameter), append([]any(nil), p.args...)
}

// AuthorizedDocumentsSQL returns the same authorized document relation for
// exact ranking, where it can be evaluated before joining the embeddings.
func (p PostgresPredicate) AuthorizedDocumentsSQL(firstParameter int) string {
	if len(p.args) == 0 || firstParameter < 0 {
		return "SELECT id, knowledge_base_id FROM knowledges WHERE FALSE"
	}
	// jsonb_to_recordset has a generic row estimate. Use the exact size
	// of the validated target list to bound the recovery plan's estimate.
	targets := grantTargets + " LIMIT " + strconv.Itoa(p.targetCount)
	return numberedSQL(targets+authorizedDocuments, firstParameter)
}

const documentEmbeddingBinding = "\n AND k.id = embeddings.knowledge_id " +
	"AND k.knowledge_base_id = embeddings.knowledge_base_id"

func numberedSQL(query string, firstParameter int) string {
	if firstParameter == 0 {
		return query
	}
	var sql strings.Builder
	for i, part := range strings.Split(query, "?") {
		if i > 0 {
			sql.WriteByte('$')
			sql.WriteString(strconv.Itoa(firstParameter + i - 1))
		}
		sql.WriteString(part)
	}
	return sql.String()
}

type postgresPredicateKey struct{}

// WithPostgresPredicate carries the authorized SQL predicate to the PostgreSQL retrieval engine.
func WithPostgresPredicate(ctx context.Context, predicate PostgresPredicate) context.Context {
	return context.WithValue(ctx, postgresPredicateKey{}, predicate)
}

// PostgresPredicateFromContext returns the request's bound SQL predicate when present.
func PostgresPredicateFromContext(ctx context.Context) (PostgresPredicate, bool) {
	predicate, ok := ctx.Value(postgresPredicateKey{}).(PostgresPredicate)
	return predicate, ok
}

const documentAuthorization = `FROM knowledges k
	JOIN jsonb_to_recordset(CAST(? AS jsonb)) AS targets(knowledge_base_id text, tenant_id bigint)
		ON targets.knowledge_base_id = k.knowledge_base_id AND targets.tenant_id = k.tenant_id
	CROSS JOIN (SELECT CAST(? AS text) AS kind, CAST(? AS text) AS id, CAST(? AS text) AS namespace) AS actor
	LEFT JOIN acl_document_policies p ON p.tenant_id = k.tenant_id AND p.knowledge_id = k.id
	` + documentPolicy + correlatedGrantMatch + documentPolicyEnd

const inheritedPolicy = `(NOT k.acl_protected ` +
	`AND (p.knowledge_id IS NULL OR (p.mode = 'inherit' AND p.status = 'active')))`

const documentPolicy = `WHERE k.deleted_at IS NULL
	  AND (` + inheritedPolicy + ` OR (` + protectedPolicy

const protectedPolicy = `k.acl_protected AND p.status = 'active'
		  AND (p.mode = 'restricted' OR (
			p.mode = 'external' AND btrim(p.source_id) <> '' AND btrim(p.source_revision) <> ''
			AND p.expires_at > CURRENT_TIMESTAMP
			AND EXISTS (
			  SELECT 1 FROM acl_external_bindings b
			  WHERE b.tenant_id = k.tenant_id AND b.knowledge_id = k.id
			    AND b.knowledge_base_id = k.knowledge_base_id AND b.source_id = p.source_id
			    AND btrim(b.source_id) = b.source_id
			    AND b.external_document_id <> '' AND btrim(b.external_document_id) = b.external_document_id
			    AND b.identity_namespace <> '' AND btrim(b.identity_namespace) = b.identity_namespace
			    AND NOT EXISTS (
			      SELECT 1 FROM acl_document_grants bad
			      WHERE bad.tenant_id = k.tenant_id AND bad.knowledge_id = k.id AND
			        (bad.subject_type NOT IN ('external_user','external_group','external_org')
			         OR bad.identity_namespace <> b.identity_namespace
			         OR bad.subject_id = '' OR btrim(bad.subject_id) <> bad.subject_id)
			    )
			)
		  ))`

const correlatedGrantMatch = `
		  AND actor.kind NOT IN ('im_user', 'embed_viewer')
		  AND (
			EXISTS (
			  SELECT 1 FROM acl_document_grants g
			  WHERE g.tenant_id = k.tenant_id AND g.knowledge_id = k.id
			    AND g.subject_type = actor.kind AND g.subject_id = actor.id
			    AND g.identity_namespace = actor.namespace AND btrim(g.subject_id) <> ''
			)
			OR (actor.kind = 'user' AND EXISTS (
			  SELECT 1 FROM acl_external_identities i
			  JOIN acl_document_grants g ON g.tenant_id = i.tenant_id
			    AND g.subject_type = 'external_' || i.external_subject_type
			    AND g.identity_namespace = i.identity_namespace AND g.subject_id = i.external_subject_id
			  WHERE i.tenant_id = k.tenant_id AND i.user_id = actor.id AND g.knowledge_id = k.id
			    AND i.status = 'active' AND i.verified_at <= CURRENT_TIMESTAMP
			    AND (i.expires_at IS NULL OR i.expires_at > CURRENT_TIMESTAMP)
			    AND g.subject_type IN ('external_user','external_group','external_org')
			    AND btrim(g.identity_namespace) <> '' AND btrim(g.subject_id) <> ''
			))
		  )`

const documentPolicyEnd = `
		)
	  )`

// SparseCandidateSQL returns a bounded superset of eligible document IDs.
// Reaching the limit requires the caller to use the full retrieval path.
// Every candidate still needs to pass SQL before appearing in results.
func (p PostgresPredicate) SparseCandidateSQL(limit int) (string, []any) {
	if len(p.args) == 0 {
		return "SELECT id FROM knowledges WHERE FALSE", nil
	}
	return sparseCandidates, append(append([]any(nil), p.args...), limit)
}

// SparseRankingSQL wraps trusted ranking SQL that reads sparse_document_ids
// and returns id and distance. The left join reports whether to use full
// retrieval even when ranking produces no hits.
func (p PostgresPredicate) SparseRankingSQL(firstParameter int, rankingSQL string) (string, []any) {
	const limit = 257
	candidateSQL, args := p.SparseCandidateSQL(limit)
	if len(args) == 0 {
		args = []any{limit}
	}
	query := fmt.Sprintf(`
		WITH sparse_candidates(knowledge_id) AS MATERIALIZED (%s),
		sparse_gate AS (SELECT count(*) < $%d AS is_sparse FROM sparse_candidates),
		sparse_document_ids AS MATERIALIZED (
			SELECT DISTINCT knowledge_id FROM sparse_candidates
			WHERE (SELECT is_sparse FROM sparse_gate)
		)
		SELECT sparse_gate.is_sparse, ranked.id IS NOT NULL AS has_hit, ranked.*
		FROM sparse_gate LEFT JOIN LATERAL (%s) ranked ON true
		ORDER BY ranked.distance ASC, ranked.id ASC
	`, numberedSQL(candidateSQL, firstParameter), firstParameter+len(args)-1, rankingSQL)
	return query, args
}

const grantTargets = `WITH targets AS MATERIALIZED (
	SELECT * FROM jsonb_to_recordset(CAST(? AS jsonb)) AS targets(knowledge_base_id text, tenant_id bigint)`

const grantSubjects = `
), actor AS (
	SELECT CAST(? AS text) AS kind, CAST(? AS text) AS id, CAST(? AS text) AS namespace
), subjects AS (
	SELECT DISTINCT tenant_id, kind, id, namespace FROM targets CROSS JOIN actor
	WHERE actor.kind NOT IN ('im_user', 'embed_viewer')
	UNION ALL
	SELECT i.tenant_id, 'external_' || i.external_subject_type, i.external_subject_id, i.identity_namespace
	FROM actor
	JOIN acl_external_identities i ON actor.kind = 'user' AND i.user_id = actor.id
	WHERE EXISTS (SELECT 1 FROM targets WHERE targets.tenant_id = i.tenant_id)
	  AND i.external_subject_type IN ('user','group','org')
	  AND btrim(i.identity_namespace) <> '' AND btrim(i.external_subject_id) <> ''
	  AND i.status = 'active' AND i.verified_at <= CURRENT_TIMESTAMP
	  AND (i.expires_at IS NULL OR i.expires_at > CURRENT_TIMESTAMP)
)`

// Exact recovery can enumerate matching grant rows once. Ordered HNSW
// retrieval keeps its per-candidate lookup to preserve the index scan.
// Keep each grant lookup keyed by its subject so a generic plan can use
// the subject index. Match by existence so overlapping grants do not
// duplicate documents or require deduplicating the grant rows first.
const authorizedDocuments = grantSubjects + `,
matching_grants AS MATERIALIZED (
	SELECT s.tenant_id, g.knowledge_id
	FROM subjects s
	CROSS JOIN LATERAL (
		SELECT knowledge_id FROM acl_document_grants
		WHERE tenant_id = s.tenant_id AND subject_type = s.kind
		  AND subject_id = s.id AND identity_namespace = s.namespace
		  AND btrim(subject_id) <> ''
		OFFSET 0
	) g
)
SELECT k.id, k.knowledge_base_id FROM knowledges k
JOIN targets t ON t.tenant_id = k.tenant_id AND t.knowledge_base_id = k.knowledge_base_id
LEFT JOIN acl_document_policies p ON p.tenant_id = k.tenant_id AND p.knowledge_id = k.id
WHERE k.deleted_at IS NULL AND ` + inheritedPolicy + `
UNION ALL
SELECT k.id, k.knowledge_base_id FROM knowledges k
JOIN targets t ON t.tenant_id = k.tenant_id AND t.knowledge_base_id = k.knowledge_base_id
JOIN acl_document_policies p ON p.tenant_id = k.tenant_id AND p.knowledge_id = k.id
WHERE k.deleted_at IS NULL AND ` + protectedPolicy + `
  AND EXISTS (
	SELECT 1 FROM matching_grants g
	WHERE g.tenant_id = k.tenant_id AND g.knowledge_id = k.id
  )`

// Keep the lateral lookups parameterized by the outer keys. Flattening them
// allowed PostgreSQL to plan full-table hash joins even for sparse grants.
const sparseCandidates = grantTargets + grantSubjects + `
SELECT inherited.id FROM targets t
CROSS JOIN LATERAL (
	SELECT id FROM knowledges
	WHERE tenant_id = t.tenant_id AND knowledge_base_id = t.knowledge_base_id
	  AND deleted_at IS NULL AND NOT acl_protected
	OFFSET 0
) inherited
UNION ALL
SELECT k.id FROM subjects s
CROSS JOIN LATERAL (
	SELECT knowledge_id FROM acl_document_grants
	WHERE tenant_id = s.tenant_id AND subject_type = s.kind
	  AND subject_id = s.id AND identity_namespace = s.namespace
	OFFSET 0
) grants
CROSS JOIN LATERAL (
	SELECT id FROM knowledges k
	WHERE k.tenant_id = s.tenant_id AND k.id = grants.knowledge_id
	  AND k.deleted_at IS NULL AND k.acl_protected
	  AND EXISTS (SELECT 1 FROM targets WHERE targets.tenant_id = k.tenant_id
	    AND targets.knowledge_base_id = k.knowledge_base_id)
	OFFSET 0
) k
LIMIT ?`
