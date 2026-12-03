package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

type DocumentCitationRepository struct{ db *gorm.DB }

func NewDocumentCitationRepository(db *gorm.DB) *DocumentCitationRepository {
	return &DocumentCitationRepository{db: db}
}

// List counts only answers from the calling workspace. For a shared KB,
// documentTenant is the source workspace and sessionTenant is the recipient.
func (r *DocumentCitationRepository) List(ctx context.Context, sessionTenant, documentTenant uint64, kbID string,
	from, to time.Time, top int) ([]types.DocumentCitationStat, error) {
	var expand, documentID string
	switch r.db.Name() {
	case "postgres":
		expand = "CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(m.knowledge_references) = 'array' THEN m.knowledge_references ELSE '[]'::jsonb END) AS ref(value)"
		documentID = "ref.value->>'knowledge_id'"
	case "sqlite":
		expand = "CROSS JOIN json_each(CAST(m.knowledge_references AS TEXT)) ref"
		documentID = "json_extract(CASE WHEN ref.type = 'object' THEN ref.value END, '$.knowledge_id')"
	default:
		return nil, fmt.Errorf("unsupported citation statistics database %q", r.db.Name())
	}
	// Join against the KB before counting so unrelated documents never enter
	// the aggregate. The outer join also returns documents with no citations.
	query := `WITH documents AS (
		SELECT id, title FROM knowledges
		WHERE tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL
	), counts AS (
		SELECT d.id, COUNT(DISTINCT m.id) AS answers
		FROM messages m JOIN sessions s ON s.id = m.session_id
		` + expand + `
		JOIN documents d ON d.id = ` + documentID + `
		WHERE s.tenant_id = ? AND s.deleted_at IS NULL AND m.deleted_at IS NULL
		  AND m.role = 'assistant' AND m.is_completed = TRUE
		  AND m.created_at >= ? AND m.created_at < ?
		GROUP BY d.id
	)
	SELECT d.id AS knowledge_id, d.title AS knowledge_title, COALESCE(c.answers, 0) AS cited_answers
	FROM documents d LEFT JOIN counts c ON c.id = d.id
	ORDER BY cited_answers DESC, d.id ASC LIMIT ?`
	stats := []types.DocumentCitationStat{}
	err := r.db.WithContext(ctx).Raw(query, documentTenant, kbID, sessionTenant, from.UTC(), to.UTC(), top).Scan(&stats).Error
	return stats, err
}
