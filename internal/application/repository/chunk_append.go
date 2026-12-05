package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrChunkAppendConflict means the completed document changed before append.
var ErrChunkAppendConflict = errors.New("document is no longer available for manual chunk creation")

// AppendDocumentChunk assigns order and neighbour links inside a short DB transaction.
// PostgreSQL writers serialize on the parent row; SQLite uses the application's
// single-connection writer pool. Embedding/index requests happen after commit.
func (r *chunkRepository) AppendDocumentChunk(ctx context.Context, chunk *types.Chunk) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var knowledge types.Knowledge
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			"id = ? AND tenant_id = ? AND knowledge_base_id = ?",
			chunk.KnowledgeID, chunk.TenantID, chunk.KnowledgeBaseID,
		).First(&knowledge).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrChunkAppendConflict
			}
			return err
		}
		if knowledge.ParseStatus != types.ParseStatusCompleted ||
			(knowledge.EnableStatus == "disabled" && chunk.IsEnabled) {
			return ErrChunkAppendConflict
		}
		if err := access.RejectMovingKnowledge(&knowledge); err != nil {
			return err
		}
		var lastIndex int
		if err := tx.Model(&types.Chunk{}).Where("tenant_id = ? AND knowledge_id = ?",
			chunk.TenantID, chunk.KnowledgeID).
			Select("COALESCE(MAX(chunk_index), -1)").Scan(&lastIndex).Error; err != nil {
			return err
		}
		chunk.ChunkIndex = lastIndex + 1
		var previous types.Chunk
		liveStatuses := []types.ChunkStatus{types.ChunkStatusDefault, types.ChunkStatusIndexed}
		err := tx.Where("tenant_id = ? AND knowledge_id = ? AND chunk_type = ? AND status IN ?",
			chunk.TenantID, chunk.KnowledgeID, types.ChunkTypeText, liveStatuses).
			Where("COALESCE(parent_chunk_id, '') = ''").Order("chunk_index DESC, id DESC").First(&previous).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			chunk.PreChunkID = previous.ID
			if err := tx.Model(&types.Chunk{}).Where("id = ? AND tenant_id = ?", previous.ID, chunk.TenantID).
				UpdateColumn("next_chunk_id", chunk.ID).Error; err != nil {
				return err
			}
		}
		if tx.Name() == "sqlite" {
			if err := types.AssignChunkSeqIDs(tx, []*types.Chunk{chunk}); err != nil {
				return fmt.Errorf("assign manual chunk sequence ID: %w", err)
			}
		}
		// Preserve an explicit disabled value despite the model's default:true.
		row := struct {
			*types.Chunk
			IsEnabled *bool
		}{Chunk: chunk, IsEnabled: &chunk.IsEnabled}
		return tx.Table("chunks").Select("*").Create(&row).Error
	})
}
