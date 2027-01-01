package repository

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/types"
)

// PagesForSearchAnchors re-reads page state in one statement. Several matching chunks
// may cite the same page; only its best hit contributes to the page ranking.
func (r *wikiPageRepository) PagesForSearchAnchors(
	ctx context.Context, tenantID uint64, kbID string, anchors []types.WikiSearchAnchor, limit int,
) ([]*types.WikiPage, error) {
	if len(anchors) == 0 || limit <= 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(anchors)
	if err != nil {
		return nil, err
	}

	hits := `SELECT value->>'page_id' AS page_id, value->>'chunk_id' AS chunk_id, ordinality AS pos
             FROM jsonb_array_elements(?::jsonb) WITH ORDINALITY`
	citations := `jsonb_array_elements_text(
        CASE WHEN jsonb_typeof(p.chunk_refs::jsonb) = 'array' THEN p.chunk_refs::jsonb ELSE '[]'::jsonb END
    ) AS ref(value)`
	if r.wikiDialect() == "sqlite" {
		hits = `SELECT json_extract(value, '$.page_id') AS page_id,
                       json_extract(value, '$.chunk_id') AS chunk_id, CAST(key AS INTEGER) AS pos FROM json_each(?)`
		citations = `json_each(CASE WHEN json_valid(CAST(p.chunk_refs AS TEXT))
            THEN CASE WHEN json_type(CAST(p.chunk_refs AS TEXT)) = 'array' THEN CAST(p.chunk_refs AS TEXT) END
            END) AS ref`
	}
	query := `WITH hits AS (` + hits + `), pages AS (
        SELECT id, chunk_refs FROM wiki_pages
        WHERE tenant_id = ? AND knowledge_base_id = ? AND status = ? AND page_type <> ? AND deleted_at IS NULL
    ), matches AS (
        SELECT p.id, h.pos FROM pages p JOIN hits h ON h.page_id = p.id
        UNION ALL
        SELECT p.id, h.pos FROM pages p CROSS JOIN ` + citations + ` JOIN hits h ON h.chunk_id = ref.value
    ), ranked AS (
        SELECT id, MIN(pos) AS first_hit FROM matches GROUP BY id ORDER BY first_hit, id LIMIT ?
    )
    SELECT wiki_pages.* FROM ranked JOIN wiki_pages ON wiki_pages.id = ranked.id
    ORDER BY ranked.first_hit, ranked.id`
	var pages []*types.WikiPage
	err = r.db.WithContext(ctx).Raw(query, string(encoded), tenantID, kbID,
		types.WikiPageStatusPublished, types.WikiPageTypeIndex, limit).Scan(&pages).Error
	return pages, err
}
