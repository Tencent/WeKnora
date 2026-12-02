package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// ListReadableTextPage preserves canonical text semantics, including enabled
// chunks of any indexing status. Body selection is bounded before SQL runs.
func (r *chunkRepository) ListReadableTextPage(
	ctx context.Context, tenant uint64, knowledge, kb string, offset, limit int,
) ([]*types.Chunk, int64, error) {
	return r.listReadableTextPage(ctx, tenant, knowledge, kb, "", offset, limit)
}

// ListReadableTextMatches selects literal matches plus one readable neighbour
// on either side. Only the requested page's bodies leave SQL, even for documents
// beyond the legacy in-memory reader's 1,000-chunk safety limit.
func (r *chunkRepository) ListReadableTextMatches(
	ctx context.Context, tenant uint64, knowledge, kb, phrase string, offset, limit int,
) ([]*types.Chunk, int64, error) {
	if phrase == "" || len(phrase) > 4096 {
		return nil, 0, types.ErrExactDocumentScope
	}
	return r.listReadableTextPage(ctx, tenant, knowledge, kb, phrase, offset, limit)
}

func (r *chunkRepository) listReadableTextPage(
	ctx context.Context, tenant uint64, knowledge, kb, phrase string, offset, limit int,
) ([]*types.Chunk, int64, error) {
	if tenant == 0 || knowledge == "" || kb == "" || offset < 0 || limit < 1 || limit > 100 {
		return nil, 0, types.ErrExactDocumentScope
	}
	var rows []*types.Chunk
	var total int64
	read := func(current context.Context) error {
		db := r.db.WithContext(current)
		if err := types.CheckPrivateKBRead(db, knowledge, kb); err != nil {
			return err
		}
		if err := types.CheckLegacySourceRead(db, knowledge, kb); err != nil {
			return err
		}
		query := db.Model(&types.Chunk{}).Where(
			"tenant_id=? AND knowledge_id=? AND knowledge_base_id=? AND chunk_type=? AND is_enabled=?",
			tenant, knowledge, kb, types.ChunkTypeText, true,
		)
		if phrase != "" {
			contains := "STRPOS(LOWER(content), LOWER(?)) > 0"
			if r.db.Name() == "sqlite" {
				contains = "INSTR(LOWER(content), LOWER(?)) > 0"
			}
			// Materialize identities, ordinals and match flags, not full bodies.
			// All candidate and neighbour rows have the same canonical scope.
			ids := db.Raw(`WITH eligible AS (
				SELECT id, ROW_NUMBER() OVER (ORDER BY chunk_index, id) AS ordinal,
				`+contains+` AS matched FROM chunks
				WHERE tenant_id=? AND knowledge_id=? AND knowledge_base_id=?
				AND chunk_type=? AND is_enabled=? AND deleted_at IS NULL
			) SELECT id FROM eligible WHERE ordinal IN (
				SELECT ordinal FROM eligible WHERE matched
				UNION SELECT ordinal-1 FROM eligible WHERE matched
				UNION SELECT ordinal+1 FROM eligible WHERE matched
			)`, phrase, tenant, knowledge, kb, types.ChunkTypeText, true)
			query = query.Where("id IN (?)", ids)
		}
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		if int64(offset) >= total {
			return nil
		}
		return query.Order("chunk_index ASC, id ASC").Offset(offset).Limit(limit).Find(&rows).Error
	}
	var err error
	if _, boundTenant, boundKnowledge, boundKB, exact := types.ExactPublishedDocumentIdentity(ctx); exact {
		if tenant != boundTenant || knowledge != boundKnowledge || kb != boundKB {
			return nil, 0, types.ErrExactDocumentScope
		}
		err = types.ReadExactPublishedPage(ctx, knowledge, read)
	} else if boundTenant, boundKnowledge, boundKB, exact := types.ExactDocumentIdentity(ctx); exact {
		if tenant != boundTenant || knowledge != boundKnowledge || kb != boundKB {
			return nil, 0, types.ErrExactDocumentScope
		}
		err = types.ReadExactWorkerPage(ctx, tenant, knowledge, kb, read)
	} else {
		err = read(ctx)
	}
	if err != nil {
		return nil, 0, err
	}
	return rows, total, err
}
