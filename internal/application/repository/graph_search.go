package repository

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/database/workspacedb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

type graphSearchEvidenceRepository struct {
	db     *gorm.DB
	router workspacedb.Router
}

// NewGraphSearchEvidenceRepository constructs the single-DB projection, kept
// for callers and tests that operate on one explicit handle.
func NewGraphSearchEvidenceRepository(db *gorm.DB) interfaces.GraphSearchEvidenceRepository {
	return &graphSearchEvidenceRepository{db: db}
}

// NewGraphSearchEvidenceRepositoryWithRouter builds the container instance.
// tenantID is the KB's owning tenant (which for a shared KB differs from the
// request tenant), so chunk evidence must be routed by it explicitly and
// never by an ambient context.
func NewGraphSearchEvidenceRepositoryWithRouter(
	db *gorm.DB, r workspacedb.Router,
) interfaces.GraphSearchEvidenceRepository {
	return &graphSearchEvidenceRepository{db: db, router: r}
}

func (r *graphSearchEvidenceRepository) chunkDB(ctx context.Context, tenantID uint64) (*gorm.DB, error) {
	if r.router == nil {
		return r.db.WithContext(ctx), nil
	}
	db, err := r.router.For(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return db.WithContext(ctx), nil
}

// GetGraphSourceChunks reads chunk evidence from the workspace store and
// document metadata from the primary DB. The two stores cannot be joined in a
// single SQL statement, so the live-document predicates are applied with a
// batched metadata lookup and an in-memory filter instead.
func (r *graphSearchEvidenceRepository) GetGraphSourceChunks(
	ctx context.Context, tenantID uint64, kbID string, ids []string,
) ([]types.GraphSearchSourceChunk, error) {
	if tenantID == 0 || kbID == "" || len(ids) > types.GraphSearchMaxEvidence {
		return nil, fmt.Errorf("invalid graph evidence scope or budget")
	}
	rows := []types.GraphSearchSourceChunk{}
	if len(ids) == 0 {
		return rows, nil
	}
	// Explicit soft-delete predicates are necessary: Table does not apply the
	// model's GORM default scopes. SUBSTR is supported by every SQL backend;
	// fetching one extra character detects clipping without loading unbounded
	// content or doing a second, racy metadata-to-content lookup.
	chunkDB, err := r.chunkDB(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	err = chunkDB.Table("chunks AS c").
		Select(`c.id, c.tenant_id, c.knowledge_base_id, c.knowledge_id,
			c.chunk_index, c.start_at, c.end_at,
			SUBSTR(c.content, 1, ?) AS content`, types.GraphSearchMaxContentRunes+1).
		Where("c.tenant_id = ? AND c.knowledge_base_id = ? AND c.id IN ?", tenantID, kbID, ids).
		Where("c.deleted_at IS NULL AND c.is_enabled = ?", true).
		Where("(c.index_status = ? OR c.index_status = ?)", "ready", "").
		Order("c.id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return rows, nil
	}

	seen := make(map[string]struct{}, len(rows))
	knowledgeIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		if _, ok := seen[row.KnowledgeID]; ok {
			continue
		}
		seen[row.KnowledgeID] = struct{}{}
		knowledgeIDs = append(knowledgeIDs, row.KnowledgeID)
	}
	var docs []struct {
		ID              string `gorm:"column:id"`
		KnowledgeBaseID string `gorm:"column:knowledge_base_id"`
		Title           string `gorm:"column:title"`
	}
	if err := r.db.WithContext(ctx).Table("knowledges").
		Select("id, knowledge_base_id, title").
		Where("tenant_id = ? AND knowledge_base_id = ? AND id IN ?", tenantID, kbID, knowledgeIDs).
		Where("deleted_at IS NULL AND enable_status = ? AND parse_status <> ?", "enabled", types.ParseStatusDeleting).
		Scan(&docs).Error; err != nil {
		return nil, err
	}
	titles := make(map[string]string, len(docs))
	for _, doc := range docs {
		if doc.KnowledgeBaseID == kbID {
			titles[doc.ID] = doc.Title
		}
	}

	live := rows[:0]
	for _, row := range rows {
		title, ok := titles[row.KnowledgeID]
		if !ok {
			continue
		}
		row.Content, row.ContentTruncated = graphSearchClip(row.Content, types.GraphSearchMaxContentRunes)
		row.Title, row.TitleTruncated = graphSearchClip(title, 512)
		live = append(live, row)
	}
	return live, nil
}

func graphSearchClip(text string, limit int) (string, bool) {
	runes := []rune(text) // SQL has already bounded this allocation.
	if len(runes) > limit {
		return string(runes[:limit]), true
	}
	return text, false
}
