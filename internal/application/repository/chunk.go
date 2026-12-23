package repository

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/chunkid"
	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/database/dialect"
	"github.com/Tencent/WeKnora/internal/database/workspacedb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var ErrChunkRevisionConflict = errors.New("chunk revision conflict")

// ErrChunkNotFound is returned when a chunk lookup finds no row. A typed
// sentinel (matching the ErrXNotFound convention used by the other repos)
// so callers can errors.Is it safely through wrapping — replacing the
// previous bare errors.New("chunk not found") that forced fragile
// string-equality matching in the service layer.
var ErrChunkNotFound = errors.New("chunk not found")

// chunkRepository implements the ChunkRepository interface.
// db is a fixed connection: either the app's default DB (unbound workspaces)
// or a transaction handle supplied by the publication layer. router is nil on
// those fixed-connection instances; only the container-built instance routes.
type chunkRepository struct {
	db     *gorm.DB
	router workspacedb.Router
}

// NewChunkRepository creates a new chunk repository without store routing.
// Kept for callers (and tests) that operate on a single explicit DB handle.
func NewChunkRepository(db *gorm.DB) interfaces.ChunkRepository {
	return &chunkRepository{db: db}
}

// NewChunkRepositoryWithRouter builds the container instance. A nil router
// makes it behave exactly like NewChunkRepository.
func NewChunkRepositoryWithRouter(db *gorm.DB, r workspacedb.Router) interfaces.ChunkRepository {
	return &chunkRepository{db: db, router: r}
}

// conn resolves the chunk DB for a workspace. Fixed-connection instances
// (transaction-bound repositories) never consult the router.
func (r *chunkRepository) conn(ctx context.Context, tenantID uint64) (*gorm.DB, error) {
	if r.router == nil {
		return r.db, nil
	}
	return r.router.For(ctx, tenantID)
}

// connForChunks resolves the DB from a homogeneous batch of chunk objects.
// Mixed-tenant batches are rejected: a single SQL statement cannot span two
// physical stores.
func (r *chunkRepository) connForChunks(ctx context.Context, chunks []*types.Chunk) (*gorm.DB, error) {
	// A fixed connection has no routing decision to make, so mixed-tenant
	// batches keep their historical behaviour.
	if r.router == nil || len(chunks) == 0 {
		return r.db, nil
	}
	tenantID := chunks[0].TenantID
	for _, c := range chunks {
		if c != nil && c.TenantID != tenantID {
			return nil, fmt.Errorf("chunk batch spans tenants %d and %d", tenantID, c.TenantID)
		}
	}
	return r.conn(ctx, tenantID)
}

// idGroup is one physical workspace store plus the IDs that belong to it. routed
// reports whether the IDs carry a workspace prefix, which allows the query to
// also constrain tenant_id as a consistency check.
type idGroup struct {
	tenantID uint64
	routed   bool
	ids      []string
	db       *gorm.DB
}

// connForIDs partitions IDs by the store encoded in the ID itself, so an
// ID-only lookup touches only the stores that can actually own the rows.
// Legacy UUIDs have no prefix and go to tenant 0 (the primary DB).
//
// A dedicated store can only be bound before the workspace has any knowledge
// base, and the binding is irreversible, so a legacy UUID never lives in a
// dedicated store and a prefixed ID never changes store. This is what makes
// the ID prefix a complete routing key without a lookup table.
func (r *chunkRepository) connForIDs(ctx context.Context, ids []string) ([]idGroup, error) {
	// Fixed-connection instances (transaction-bound repositories) have no
	// routing decision to make and keep their historical unscoped behaviour.
	if r.router == nil {
		return []idGroup{{ids: ids, db: r.db}}, nil
	}
	byTenant := make(map[uint64]*idGroup)
	for _, id := range ids {
		tenantID, ok := chunkid.TenantID(id)
		g := byTenant[tenantID]
		if g == nil {
			g = &idGroup{tenantID: tenantID, routed: ok}
			byTenant[tenantID] = g
		}
		g.ids = append(g.ids, id)
	}
	tenants := make([]uint64, 0, len(byTenant))
	for tenantID := range byTenant {
		tenants = append(tenants, tenantID)
	}
	sort.Slice(tenants, func(i, j int) bool { return tenants[i] < tenants[j] })
	groups := make([]idGroup, 0, len(tenants))
	for _, tenantID := range tenants {
		g := byTenant[tenantID]
		db, err := r.conn(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		g.db = db
		groups = append(groups, *g)
	}
	return groups, nil
}

// createChunksBatchSize is the number of rows per INSERT statement. Chunk rows
// carry long text columns, so the batch is kept well below the bind-parameter
// limits of the supported drivers while still amortizing round trips.
const createChunksBatchSize = 500

// updateChunksBatchSize bounds the rows per batch UPDATE so the bind-parameter
// count (6 per row) stays far below the PostgreSQL limit of 65535.
const updateChunksBatchSize = 1000

// updateByIDsBatchSize bounds the IN list for UPDATE ... WHERE id IN (...).
const updateByIDsBatchSize = 5000

// CreateChunks creates multiple chunks in batches inside a single transaction.
//
// SourceContent is intentionally left empty on create. It records the parser
// output only once a user edits the chunk (see chunkService.UpdateDocumentChunk,
// which backfills it from Content on the first edit). Writing a copy of Content
// for every chunk doubled the insert volume and the TOAST footprint for no
// benefit.
func (r *chunkRepository) CreateChunks(ctx context.Context, chunks []*types.Chunk) error {
	db, connErr := r.connForChunks(ctx, chunks)
	if connErr != nil {
		return connErr
	}
	if len(chunks) == 0 {
		return nil
	}
	for _, chunk := range chunks {
		chunk.Content = common.CleanInvalidUTF8(chunk.Content)
		chunk.ContextHeader = common.CleanInvalidUTF8(chunk.ContextHeader)
		if chunk.SourceContent != "" {
			chunk.SourceContent = common.CleanInvalidUTF8(chunk.SourceContent)
		}
		if chunk.IndexStatus == "" {
			chunk.IndexStatus = "ready"
		}
	}

	// GORM substitutes defaults for false and zero flags even with Select("*").
	// Non-nil pointers preserve the caller's explicit values on insert, while
	// embedding the original chunk keeps generated seq_ids and timestamps on it.
	type chunkInsert struct {
		*types.Chunk
		IsEnabled *bool
		Flags     *types.ChunkFlags
	}
	rows := make([]chunkInsert, len(chunks))
	for i, chunk := range chunks {
		rows[i] = chunkInsert{Chunk: chunk, IsEnabled: &chunk.IsEnabled, Flags: &chunk.Flags}
	}

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// SQLite doesn't support autoIncrement on non-PK columns, so SeqIDs are
		// pre-assigned from MAX(seq_id). Doing it inside the write transaction
		// keeps the read and the insert on the same connection.
		// PostgreSQL uses a DB sequence — skip to avoid duplicate key races.
		if dialect.IsSQLite(tx) {
			if err := types.AssignChunkSeqIDs(tx, chunks); err != nil {
				return fmt.Errorf("failed to assign chunk seq_ids: %w", err)
			}
		}

		// SeqID=0 is skipped by GORM automatically (autoIncrement tag).
		return tx.Table("chunks").Select("*").CreateInBatches(rows, createChunksBatchSize).Error
	})
}

// GetChunkByID retrieves a chunk by its ID and tenant ID
func (r *chunkRepository) GetChunkByID(ctx context.Context, tenantID uint64, id string) (*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunk types.Chunk
	if err := db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(&chunk).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrChunkNotFound
		}
		return nil, err
	}
	return &chunk, nil
}

// findChunksByIDOnly loads chunks by ID from every store the IDs can belong
// to (see connForIDs). Routed IDs also constrain tenant_id as a consistency
// check; columns, when given, narrows the projection. Find keeps Chunk's
// default soft-delete scope.
func (r *chunkRepository) findChunksByIDOnly(
	ctx context.Context, ids []string, columns []string,
) ([]*types.Chunk, error) {
	groups, err := r.connForIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	var merged []*types.Chunk
	for _, g := range groups {
		query := g.db.WithContext(ctx)
		if len(columns) > 0 {
			query = query.Select(columns)
		}
		query = query.Where("id IN ?", g.ids)
		if g.routed {
			query = query.Where("tenant_id = ?", g.tenantID)
		}
		var chunks []*types.Chunk
		if err := query.Find(&chunks).Error; err != nil {
			return nil, err
		}
		merged = append(merged, chunks...)
	}
	return merged, nil
}

// GetChunkByIDOnly retrieves a chunk by its ID without tenant filter (for permission resolution).
func (r *chunkRepository) GetChunkByIDOnly(ctx context.Context, id string) (*types.Chunk, error) {
	chunks, err := r.findChunksByIDOnly(ctx, []string{id}, nil)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, ErrChunkNotFound
	}
	return chunks[0], nil
}

// GetChunkBySeqID retrieves a chunk by its seq_id and tenant ID
func (r *chunkRepository) GetChunkBySeqID(ctx context.Context, tenantID uint64, seqID int64) (*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunk types.Chunk
	if err := db.WithContext(ctx).Where("tenant_id = ? AND seq_id = ?", tenantID, seqID).First(&chunk).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrChunkNotFound
		}
		return nil, err
	}
	return &chunk, nil
}

// PublishedChunkIDs checks remote search candidates without reading the
// (potentially large) chunk bodies. GORM excludes soft-deleted chunks.
func (r *chunkRepository) PublishedChunkIDs(
	ctx context.Context, tenantID uint64, kbIDs, ids []string,
) (map[string]bool, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var live []string
	if err := db.WithContext(ctx).Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_base_id IN ? AND id IN ?", tenantID, kbIDs, ids).
		Where("is_enabled = ? AND COALESCE(index_status, '') NOT IN ?", true, []string{"processing", "failed"}).
		Pluck("id", &live).Error; err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(live))
	for _, id := range live {
		result[id] = true
	}
	return result, nil
}

// ListChunksByID retrieves multiple chunks by their IDs
func (r *chunkRepository) ListChunksByID(
	ctx context.Context, tenantID uint64, ids []string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListChunksByIDOnly retrieves multiple chunks by their IDs without tenant filter (for shared KB resolution).
func (r *chunkRepository) ListChunksByIDOnly(ctx context.Context, ids []string) ([]*types.Chunk, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return r.findChunksByIDOnly(ctx, ids, nil)
}

// ListChunkEvidenceByIDOnly validates graph references without loading content.
// Find retains Chunk's default soft-delete scope; the caller checks KB access.
func (r *chunkRepository) ListChunkEvidenceByIDOnly(ctx context.Context, ids []string) ([]*types.Chunk, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return r.findChunksByIDOnly(ctx, ids,
		[]string{"id", "knowledge_base_id", "knowledge_id", "is_enabled"})
}

// ListChunksBySeqID retrieves multiple chunks by their seq_ids
func (r *chunkRepository) ListChunksBySeqID(
	ctx context.Context, tenantID uint64, seqIDs []int64,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if len(seqIDs) == 0 {
		return []*types.Chunk{}, nil
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND seq_id IN ?", tenantID, seqIDs).
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListChunksByKnowledgeID lists all chunks for a knowledge ID
func (r *chunkRepository) ListChunksByKnowledgeID(
	ctx context.Context, tenantID uint64, knowledgeID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_id = ? and chunk_type = ?", tenantID, knowledgeID, "text").
		Order("chunk_index ASC").
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListChunksByKnowledgeIDAndTypes lists a knowledge's chunks restricted to the
// given chunk types. ListChunksByKnowledgeID is text-only by design, so callers
// that also need summary / parent_text / image chunks come through here rather
// than widening that query underneath its existing callers.
func (r *chunkRepository) ListChunksByKnowledgeIDAndTypes(
	ctx context.Context, tenantID uint64, knowledgeID string, chunkTypes []types.ChunkType,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if len(chunkTypes) == 0 {
		return nil, nil
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_id = ? AND chunk_type IN ?", tenantID, knowledgeID, chunkTypes).
		Order("chunk_index ASC").
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListPagedChunksByKnowledgeID lists chunks for a knowledge ID with pagination
func (r *chunkRepository) ListPagedChunksByKnowledgeID(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
	page *types.Pagination,
	chunkType []types.ChunkType,
	tagIDs []string,
	keyword string,
	searchField string,
	sortOrder string,
	knowledgeType string,
	isEnabled *bool,
) ([]*types.Chunk, int64, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, 0, connErr
	}
	var chunks []*types.Chunk
	var total int64
	keyword = strings.TrimSpace(keyword)

	baseFilter := func(db *gorm.DB) *gorm.DB {
		db = db.Where("tenant_id = ? AND knowledge_id = ? AND chunk_type IN (?) AND status in (?)",
			tenantID, knowledgeID, chunkType, []int{int(types.ChunkStatusIndexed), int(types.ChunkStatusDefault)})
		if len(tagIDs) > 0 {
			db = db.Where("tag_id IN ?", tagIDs)
		}
		if isEnabled != nil {
			db = db.Where("is_enabled = ?", *isEnabled)
		}
		if keyword != "" {
			like := "%" + escapeLikeKeyword(keyword) + "%"

			// Document type: search content only
			if knowledgeType != types.KnowledgeTypeFAQ {
				db = db.Where("content LIKE ? ESCAPE ?", like, likeEscapeChar)
				return db
			}

			// FAQ type: search based on searchField
			// Use PostgreSQL JSONB operators or SQLite JSON functions.
			isPostgres := dialect.IsPostgres(db)

			switch searchField {
			case "standard_question":
				// Search only in standard_question field of metadata
				if isPostgres {
					db = db.Where("metadata->>'standard_question' ILIKE ? ESCAPE ?", like, likeEscapeChar)
				} else {
					db = db.Where("metadata->>'$.standard_question' LIKE ? ESCAPE ?", like, likeEscapeChar)
				}
			case "similar_questions":
				// Search in similar_questions array of metadata
				if isPostgres {
					db = db.Where("(metadata->'similar_questions')::text ILIKE ? ESCAPE ?", like, likeEscapeChar)
				} else {
					db = db.Where("JSON_EXTRACT(metadata, '$.similar_questions') LIKE ? ESCAPE ?",
						like, likeEscapeChar)
				}
			case "answers":
				// Search in answers array of metadata
				if isPostgres {
					db = db.Where("(metadata->'answers')::text ILIKE ? ESCAPE ?", like, likeEscapeChar)
				} else {
					db = db.Where("JSON_EXTRACT(metadata, '$.answers') LIKE ? ESCAPE ?", like, likeEscapeChar)
				}
			default:
				// Search in all fields (content and metadata)
				if isPostgres {
					db = db.Where("(content ILIKE ? ESCAPE ? OR metadata::text ILIKE ? ESCAPE ?)",
						like, likeEscapeChar, like, likeEscapeChar)
				} else {
					db = db.Where("(content LIKE ? ESCAPE ? OR CAST(metadata AS TEXT) LIKE ? ESCAPE ?)",
						like, likeEscapeChar, like, likeEscapeChar)
				}
			}
		}
		return db
	}

	query := baseFilter(db.WithContext(ctx).Model(&types.Chunk{}))

	// First query the total count
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Then query the paginated data
	dataQuery := baseFilter(db.WithContext(ctx))

	// Determine sort order based on knowledge type
	var orderClause string
	if knowledgeType == types.KnowledgeTypeFAQ {
		// FAQ: sort by updated_at, then ID to keep pagination stable when
		// bulk imports give multiple entries the same timestamp.
		orderClause = "updated_at DESC, id DESC"
		if sortOrder == "asc" {
			orderClause = "updated_at ASC, id ASC"
		}
	} else {
		// Document: sort by chunk_index, then ID. FAQ entries read through this
		// branch all have chunk_index 0, so without the ID their pages can
		// repeat and omit entries.
		orderClause = "chunk_index ASC, id ASC"
		if sortOrder == "desc" {
			orderClause = "chunk_index DESC, id DESC"
		}
	}

	if err := dataQuery.
		Order(orderClause).
		Offset(page.Offset()).
		Limit(page.Limit()).
		Find(&chunks).Error; err != nil {
		return nil, 0, err
	}

	return chunks, total, nil
}

func (r *chunkRepository) ListChunkByParentID(
	ctx context.Context,
	tenantID uint64,
	parentID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND parent_chunk_id = ?", tenantID, parentID).
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListChunkNeighbors implements interfaces.ChunkRepository.
func (r *chunkRepository) ListChunkNeighbors(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
	chunkIndex int,
	before int,
	after int,
	chunkTypes []types.ChunkType,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	base := func() *gorm.DB {
		return db.WithContext(ctx).
			Where("tenant_id = ? AND knowledge_id = ? AND chunk_type IN (?) AND status in (?) AND is_enabled = ?",
				tenantID, knowledgeID, chunkTypes,
				[]int{int(types.ChunkStatusIndexed), int(types.ChunkStatusDefault)}, true)
	}
	var preceding, following []*types.Chunk
	if before > 0 {
		if err := base().Where("chunk_index < ?", chunkIndex).
			Order("chunk_index DESC").Limit(before).Find(&preceding).Error; err != nil {
			return nil, err
		}
	}
	if after > 0 {
		if err := base().Where("chunk_index > ?", chunkIndex).
			Order("chunk_index ASC").Limit(after).Find(&following).Error; err != nil {
			return nil, err
		}
	}
	out := make([]*types.Chunk, 0, len(preceding)+len(following))
	for i := len(preceding) - 1; i >= 0; i-- {
		out = append(out, preceding[i])
	}
	return append(out, following...), nil
}

func (r *chunkRepository) ListChunksByParentIDs(
	ctx context.Context,
	tenantID uint64,
	parentIDs []string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if len(parentIDs) == 0 {
		return nil, nil
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND parent_chunk_id IN ?", tenantID, parentIDs).
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListChunksByParentIDsOnly retrieves chunks by parent IDs without tenant
// filter, for expansions whose parent IDs come from org-shared KB retrieval
// results owned by another workspace (#3342).
func (r *chunkRepository) ListChunksByParentIDsOnly(
	ctx context.Context, parentIDs []string,
) ([]*types.Chunk, error) {
	if len(parentIDs) == 0 {
		return nil, nil
	}
	groups, err := r.connForIDs(ctx, parentIDs)
	if err != nil {
		return nil, err
	}
	var merged []*types.Chunk
	for _, g := range groups {
		query := g.db.WithContext(ctx).Where("parent_chunk_id IN ?", g.ids)
		if g.routed {
			query = query.Where("tenant_id = ?", g.tenantID)
		}
		var chunks []*types.Chunk
		if err := query.Find(&chunks).Error; err != nil {
			return nil, err
		}
		merged = append(merged, chunks...)
	}
	return merged, nil
}

// UpdateChunk updates a chunk using GORM Save, which updates ALL fields
// except SeqID (auto-increment, must not be overwritten).
// Make sure the chunk object is complete (e.g., fetched from DB) before calling this method.
func (r *chunkRepository) UpdateChunk(ctx context.Context, chunk *types.Chunk) error {
	db, err := r.conn(ctx, chunk.TenantID)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Omit("SeqID").Save(chunk).Error
}

func (r *chunkRepository) CreateChunkRevision(ctx context.Context, revision *types.ChunkRevision) error {
	db, err := r.conn(ctx, revision.TenantID)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Create(revision).Error
}

func (r *chunkRepository) SaveChunkRevision(
	ctx context.Context, chunk *types.Chunk, revision *types.ChunkRevision, expectedRevision int,
) error {
	db, err := r.conn(ctx, chunk.TenantID)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		imageText := chunk.ChunkType == types.ChunkTypeImageOCR || chunk.ChunkType == types.ChunkTypeImageCaption
		if imageText {
			if err := syncEditedImageCopies(tx, chunk, expectedRevision); err != nil {
				return err
			}
		}
		fields := map[string]interface{}{
			"content":          common.CleanInvalidUTF8(chunk.Content),
			"source_content":   common.CleanInvalidUTF8(chunk.SourceContent),
			"source_locators":  chunk.SourceLocators,
			"content_revision": chunk.ContentRevision,
			"is_enabled":       chunk.IsEnabled,
			"metadata":         chunk.Metadata,
			"index_status":     chunk.IndexStatus,
			"last_editor_id":   chunk.LastEditorID,
			"updated_at":       chunk.UpdatedAt,
		}
		if imageText {
			fields["image_info"] = chunk.ImageInfo
			fields["content_hash"] = chunk.ContentHash
		}
		result := tx.Model(&types.Chunk{}).
			Where("id = ? AND tenant_id = ? AND content_revision = ?", chunk.ID, chunk.TenantID, expectedRevision).
			Updates(fields)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrChunkRevisionConflict
		}
		return tx.Create(revision).Error
	})
}

func (r *chunkRepository) ListChunkRevisions(
	ctx context.Context, tenantID uint64, chunkID string,
) ([]*types.ChunkRevision, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var revisions []*types.ChunkRevision
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND chunk_id = ?", tenantID, chunkID).
		Order("revision DESC").Find(&revisions).Error
	return revisions, err
}

func (r *chunkRepository) GetChunkRevision(
	ctx context.Context, tenantID uint64, chunkID string, revision int,
) (*types.ChunkRevision, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var item types.ChunkRevision
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND chunk_id = ? AND revision = ?", tenantID, chunkID, revision).
		First(&item).Error
	return &item, err
}

// SaveChunks persists full chunk objects in a single transaction using GORM Save (UPDATE).
func (r *chunkRepository) SaveChunks(ctx context.Context, chunks []*types.Chunk) error {
	db, connErr := r.connForChunks(ctx, chunks)
	if connErr != nil {
		return connErr
	}
	if len(chunks) == 0 {
		return nil
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, chunk := range chunks {
			if err := tx.Omit("SeqID").Save(chunk).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateChunks updates chunks in batch using raw SQL for efficiency.
// Uses raw SQL to bypass GORM's default value handling for boolean fields.
//
// IMPORTANT: This method only updates the following fields:
//   - content
//   - is_enabled
//   - tag_id
//   - flags
//   - status
//   - updated_at
//
// Fields NOT updated by this method (will retain their original values):
//   - metadata
//   - content_hash
//   - embedding-related fields
//   - other fields not listed above
//
// If you need to update metadata or content_hash, use UpdateChunk (single) instead.
//
// On PostgreSQL the rows are joined against a VALUES list, so the statement
// costs O(N) instead of the O(N²) of a CASE-per-column chain. Other dialects
// run one small UPDATE per row inside a single transaction, which is also
// O(N) and keeps the statement well within their bind-parameter limits.
func (r *chunkRepository) UpdateChunks(ctx context.Context, chunks []*types.Chunk) error {
	db, connErr := r.connForChunks(ctx, chunks)
	if connErr != nil {
		return connErr
	}
	if len(chunks) == 0 {
		return nil
	}

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(chunks); start += updateChunksBatchSize {
			end := start + updateChunksBatchSize
			if end > len(chunks) {
				end = len(chunks)
			}
			batch := chunks[start:end]

			var err error
			if dialect.IsPostgres(tx) {
				err = updateChunksPostgres(tx, batch)
			} else {
				err = updateChunksRowByRow(tx, batch)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// updateChunksPostgres issues a single UPDATE ... FROM (VALUES ...) statement.
// Every value is cast explicitly so PostgreSQL can type the VALUES columns
// without inspecting the bind parameters.
func updateChunksPostgres(tx *gorm.DB, chunks []*types.Chunk) error {
	rows := make([]string, 0, len(chunks))
	args := make([]interface{}, 0, len(chunks)*6)
	for _, chunk := range chunks {
		rows = append(rows, "(?::varchar, ?::text, ?::boolean, ?::varchar, ?::integer, ?::integer)")
		args = append(args,
			chunk.ID,
			common.CleanInvalidUTF8(chunk.Content),
			chunk.IsEnabled,
			chunk.TagID,
			int(chunk.Flags),
			chunk.Status,
		)
	}

	sql := fmt.Sprintf(`
		UPDATE chunks AS c SET
			content = v.content,
			is_enabled = v.is_enabled,
			tag_id = v.tag_id,
			flags = v.flags,
			status = v.status,
			updated_at = NOW()
		FROM (VALUES %s) AS v(id, content, is_enabled, tag_id, flags, status)
		WHERE c.id = v.id
	`, strings.Join(rows, ",\n"))

	return tx.Exec(sql, args...).Error
}

// updateChunksRowByRow updates each chunk with its own statement. GORM sets
// updated_at automatically for map-based Updates, which also sidesteps the
// NOW() vs datetime('now') dialect difference.
func updateChunksRowByRow(tx *gorm.DB, chunks []*types.Chunk) error {
	for _, chunk := range chunks {
		err := tx.Unscoped().Model(&types.Chunk{}).
			Where("id = ?", chunk.ID).
			Updates(map[string]interface{}{
				"content":    common.CleanInvalidUTF8(chunk.Content),
				"is_enabled": chunk.IsEnabled,
				"tag_id":     chunk.TagID,
				"flags":      int(chunk.Flags),
				"status":     chunk.Status,
			}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

// UpdateChunkFieldsByIDs sets the same column values on every listed chunk
// with one UPDATE per batch of IDs. Use it for uniform state transitions
// (for example flipping status after indexing) instead of UpdateChunks, which
// has to ship every row's content back to the database.
//
// fields maps column names to values. updated_at is set automatically.
func (r *chunkRepository) UpdateChunkFieldsByIDs(
	ctx context.Context, tenantID uint64, ids []string, fields map[string]interface{},
) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	if len(ids) == 0 || len(fields) == 0 {
		return nil
	}
	updates := make(map[string]interface{}, len(fields)+1)
	for column, value := range fields {
		updates[column] = value
	}
	if _, ok := updates["updated_at"]; !ok {
		updates["updated_at"] = time.Now().UTC()
	}

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(ids); start += updateByIDsBatchSize {
			end := start + updateByIDsBatchSize
			if end > len(ids) {
				end = len(ids)
			}
			err := tx.Model(&types.Chunk{}).
				Where("tenant_id = ? AND id IN ?", tenantID, ids[start:end]).
				Updates(updates).Error
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteChunk deletes a chunk by its ID
func (r *chunkRepository) DeleteChunk(ctx context.Context, tenantID uint64, id string) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	return db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&types.Chunk{}).Error
}

// DeleteChunks deletes chunks by IDs in batch.
// To avoid MySQL Error 1390 (too many placeholders), IDs are split into batches.
func (r *chunkRepository) DeleteChunks(ctx context.Context, tenantID uint64, ids []string) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	if len(ids) == 0 {
		return nil
	}
	const batchSize = 5000
	for i := 0; i < len(ids); i += batchSize {
		end := i + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		if err := db.WithContext(ctx).Where("tenant_id = ? AND id IN ?", tenantID, ids[i:end]).Delete(&types.Chunk{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteChunksByKnowledgeID soft-deletes all active chunks for a knowledge ID.
// The rows remain available for recovery until a later successful replacement
// proves that a newer chunk with the same document position is now active.
func (r *chunkRepository) DeleteChunksByKnowledgeID(ctx context.Context, tenantID uint64, knowledgeID string) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	return db.WithContext(ctx).Where(
		"tenant_id = ? AND knowledge_id = ?", tenantID, knowledgeID,
	).Delete(&types.Chunk{}).Error
}

// PurgeSupersededChunksByKnowledgeID permanently removes only soft-deleted
// chunks that have an active replacement from a later parse at the same
// document position and chunk type. This intentionally does not purge an
// arbitrary soft-deleted row: a user-deleted chunk, or a row from a failed or
// cancelled replacement, remains recoverable until a successful replacement
// supersedes it.
//
// The revision snapshots belong to the obsolete chunk ID and are removed in
// the same transaction. SQLite's chunk_images projection is maintained by its
// existing DELETE trigger; other stores have already removed their indexes
// before this method is called.
func (r *chunkRepository) PurgeSupersededChunksByKnowledgeID(
	ctx context.Context, tenantID uint64, knowledgeID string,
) (int64, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return 0, connErr
	}
	var chunkIDs []string
	var purged int64

	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A replacement must have been created after the previous row was
		// soft-deleted. Comparing against deleted_at avoids treating a manual
		// delete as superseded merely because an older live chunk has the same
		// index. COALESCE keeps legacy NULL chunk_type rows comparable.
		if err := tx.Unscoped().Model(&types.Chunk{}).Where(
			`chunks.tenant_id = ? AND chunks.knowledge_id = ?
				AND chunks.deleted_at IS NOT NULL
				AND EXISTS (
					SELECT 1 FROM chunks AS replacement
					WHERE replacement.tenant_id = chunks.tenant_id
						AND replacement.knowledge_id = chunks.knowledge_id
						AND replacement.deleted_at IS NULL
						AND replacement.chunk_index = chunks.chunk_index
						AND COALESCE(replacement.chunk_type, '') = COALESCE(chunks.chunk_type, '')
						AND replacement.created_at >= chunks.deleted_at
				)`,
			tenantID, knowledgeID,
		).Pluck("chunks.id", &chunkIDs).Error; err != nil {
			return err
		}
		if len(chunkIDs) == 0 {
			return nil
		}

		if err := tx.Where("chunk_id IN ?", chunkIDs).Delete(&types.ChunkRevision{}).Error; err != nil {
			return err
		}
		result := tx.Unscoped().Where("id IN ?", chunkIDs).Delete(&types.Chunk{})
		if result.Error != nil {
			return result.Error
		}
		purged = result.RowsAffected
		return nil
	})
	return purged, err
}

// ListImageInfoByKnowledgeIDs returns non-empty image_info values for the given knowledge IDs.
// No chunk_type filter — collects from text, image_ocr, and image_caption chunks.
func (r *chunkRepository) ListImageInfoByKnowledgeIDs(
	ctx context.Context, tenantID uint64, knowledgeIDs []string,
) ([]interfaces.ChunkImageInfo, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var results []interfaces.ChunkImageInfo
	err := db.WithContext(ctx).
		Model(&types.Chunk{}).
		Select("knowledge_id, image_info").
		Where("tenant_id = ? AND knowledge_id IN ? AND image_info != ''", tenantID, knowledgeIDs).
		Scan(&results).Error
	return results, err
}

// DeleteByKnowledgeList deletes all chunks for a knowledge list
func (r *chunkRepository) DeleteByKnowledgeList(ctx context.Context, tenantID uint64, knowledgeIDs []string) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	return db.WithContext(ctx).Where(
		"tenant_id = ? AND knowledge_id in ?", tenantID, knowledgeIDs,
	).Delete(&types.Chunk{}).Error
}

// MoveChunksByKnowledgeID updates knowledge_base_id for all chunks of a knowledge item
func (r *chunkRepository) MoveChunksByKnowledgeID(ctx context.Context, tenantID uint64, knowledgeID string, targetKBID string) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	return db.WithContext(ctx).Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_id = ?", tenantID, knowledgeID).
		Updates(map[string]any{"knowledge_base_id": targetKBID, "tag_id": ""}).Error
}

// DeleteChunksByTagID deletes all chunks with the specified tag ID
// Returns the IDs of deleted chunks for index cleanup
func (r *chunkRepository) DeleteChunksByTagID(ctx context.Context, tenantID uint64, kbID string, tagID string, excludeIDs []string) ([]string, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	// Build exclude set for O(1) lookup
	excludeSet := make(map[string]struct{}, len(excludeIDs))
	for _, id := range excludeIDs {
		excludeSet[id] = struct{}{}
	}

	// Get all chunk IDs for this tag
	var allIDs []string
	if err := db.WithContext(ctx).Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND tag_id = ?", tenantID, kbID, tagID).
		Pluck("id", &allIDs).Error; err != nil {
		return nil, err
	}

	// Filter out excluded IDs
	toDelete := make([]string, 0, len(allIDs))
	for _, id := range allIDs {
		if _, excluded := excludeSet[id]; !excluded {
			toDelete = append(toDelete, id)
		}
	}

	if len(toDelete) == 0 {
		return nil, nil
	}

	// Delete in batches
	const batchSize = 1000
	for i := 0; i < len(toDelete); i += batchSize {
		end := i + batchSize
		if end > len(toDelete) {
			end = len(toDelete)
		}
		batch := toDelete[i:end]

		if err := db.WithContext(ctx).Where("id IN ?", batch).Delete(&types.Chunk{}).Error; err != nil {
			// Return already planned deletions up to this point for index cleanup
			return toDelete[:i], err
		}
	}

	return toDelete, nil
}

// CountChunksByKnowledgeBaseID counts the number of chunks in a knowledge base
func (r *chunkRepository) CountChunksByKnowledgeBaseID(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) (int64, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return 0, connErr
	}
	var count int64
	err := db.WithContext(ctx).Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Count(&count).Error
	return count, err
}

// DeleteUnindexedChunks by knowledge id and chunk index range
func (r *chunkRepository) DeleteUnindexedChunks(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunks []*types.Chunk
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_id = ? AND status = ?", tenantID, knowledgeID, types.ChunkStatusStored).
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	if len(chunks) > 0 {
		if err := db.WithContext(ctx).
			Where("tenant_id = ? AND knowledge_id = ? AND status = ?", tenantID, knowledgeID, types.ChunkStatusStored).
			Delete(&types.Chunk{}).Error; err != nil {
			return nil, err
		}
	}
	return chunks, nil
}

// ListAllFAQChunksByKnowledgeID lists all FAQ chunks for a knowledge ID (only essential fields for efficiency)
// Uses batch query to handle large datasets
func (r *chunkRepository) ListAllFAQChunksByKnowledgeID(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	const batchSize = 1000 // 每批查询1000条
	var allChunks []*types.Chunk
	offset := 0

	for {
		var batchChunks []*types.Chunk
		if err := db.WithContext(ctx).
			Select("id, content_hash").
			Where("tenant_id = ? AND knowledge_id = ? AND chunk_type = ?", tenantID, knowledgeID, types.ChunkTypeFAQ).
			Offset(offset).
			Limit(batchSize).
			Find(&batchChunks).Error; err != nil {
			return nil, err
		}

		// 如果没有查询到数据，说明已经查询完毕
		if len(batchChunks) == 0 {
			break
		}

		allChunks = append(allChunks, batchChunks...)

		// 如果返回的数据少于批次大小，说明已经是最后一批
		if len(batchChunks) < batchSize {
			break
		}

		offset += batchSize
	}

	return allChunks, nil
}

// ListAllFAQChunksWithMetadataByKnowledgeBaseID lists all FAQ chunks for a knowledge base ID
// Returns ID and Metadata fields for duplicate question checking
// Uses batch query to handle large datasets
func (r *chunkRepository) ListAllFAQChunksWithMetadataByKnowledgeBaseID(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	const batchSize = 1000 // 每批查询1000条
	var allChunks []*types.Chunk
	offset := 0

	for {
		var batchChunks []*types.Chunk
		if err := db.WithContext(ctx).
			Select("id, metadata").
			Where("tenant_id = ? AND knowledge_base_id = ? AND chunk_type = ? AND status = ?",
				tenantID, kbID, types.ChunkTypeFAQ, types.ChunkStatusIndexed).
			Offset(offset).
			Limit(batchSize).
			Find(&batchChunks).Error; err != nil {
			return nil, err
		}

		// 如果没有查询到数据，说明已经查询完毕
		if len(batchChunks) == 0 {
			break
		}

		allChunks = append(allChunks, batchChunks...)

		// 如果返回的数据少于批次大小，说明已经是最后一批
		if len(batchChunks) < batchSize {
			break
		}

		offset += batchSize
	}

	return allChunks, nil
}

// FindFAQChunkWithDuplicateQuestion finds a single FAQ chunk whose standard_question or
// similar_questions overlap with the given question list.
// Uses dialect-specific JSON queries (MySQL / PostgreSQL / SQLite).
func (r *chunkRepository) FindFAQChunkWithDuplicateQuestion(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	excludeChunkID string,
	questions []string,
) (*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if len(questions) == 0 {
		return nil, nil
	}

	// Every non-deleted status counts, including ChunkStatusStored: a chunk that
	// is written but not yet indexed is a sibling create still in flight, and
	// skipping it lets a retried request insert a second row for the same
	// question. Soft-deleted rows are excluded by GORM.
	db = db.WithContext(ctx).
		Select("id, metadata").
		Where("tenant_id = ? AND knowledge_base_id = ? AND chunk_type = ? AND status IN (?) AND id != ?",
			tenantID, kbID, types.ChunkTypeFAQ,
			[]int{
				int(types.ChunkStatusDefault),
				int(types.ChunkStatusStored),
				int(types.ChunkStatusIndexed),
			},
			excludeChunkID)

	if dialect.IsPostgres(db) {
		db = db.Where(
			"(metadata->>'standard_question' IN ? OR EXISTS ("+
				"SELECT 1 FROM jsonb_array_elements_text("+
				"COALESCE(metadata->'similar_questions', '[]'::jsonb)) elem "+
				"WHERE elem.value IN ?))",
			questions, questions)
	} else {
		db = db.Where(
			"(json_extract(metadata, '$.standard_question') IN ? OR EXISTS ("+
				"SELECT 1 FROM json_each("+
				"CASE WHEN json_extract(metadata, '$.similar_questions') IS NOT NULL "+
				"THEN json_extract(metadata, '$.similar_questions') ELSE '[]' END) "+
				"WHERE value IN ?))",
			questions, questions)
	}

	var chunk types.Chunk
	if err := db.Limit(1).Find(&chunk).Error; err != nil {
		return nil, err
	}
	if chunk.ID == "" {
		return nil, nil
	}
	return &chunk, nil
}

// ListAllFAQChunksForExport lists all FAQ chunks for export with full metadata, tag_id, is_enabled, and flags.
// Uses batch query to handle large datasets.
func (r *chunkRepository) ListAllFAQChunksForExport(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	const batchSize = 1000 // 每批查询1000条
	var allChunks []*types.Chunk
	offset := 0

	for {
		var batchChunks []*types.Chunk
		if err := db.WithContext(ctx).
			Select("id, metadata, tag_id, is_enabled, flags").
			Where("tenant_id = ? AND knowledge_id = ? AND chunk_type = ? AND status = ?",
				tenantID, knowledgeID, types.ChunkTypeFAQ, types.ChunkStatusIndexed).
			Order("created_at ASC").
			Offset(offset).
			Limit(batchSize).
			Find(&batchChunks).Error; err != nil {
			return nil, err
		}

		// 如果没有查询到数据，说明已经查询完毕
		if len(batchChunks) == 0 {
			break
		}

		allChunks = append(allChunks, batchChunks...)

		// 如果返回的数据少于批次大小，说明已经是最后一批
		if len(batchChunks) < batchSize {
			break
		}

		offset += batchSize
	}

	return allChunks, nil
}

// UpdateChunkFlagsBatch updates flags for multiple chunks in batch using SQL CASE expressions.
// This is more efficient than updating chunks one by one.
// setFlags: map of chunk ID to flags to set (OR operation)
// clearFlags: map of chunk ID to flags to clear (AND NOT operation)
func (r *chunkRepository) UpdateChunkFlagsBatch(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	setFlags map[string]types.ChunkFlags,
	clearFlags map[string]types.ChunkFlags,
) error {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return connErr
	}
	if len(setFlags) == 0 && len(clearFlags) == 0 {
		return nil
	}

	// Collect all IDs
	allIDs := make([]string, 0, len(setFlags)+len(clearFlags))
	for id := range setFlags {
		allIDs = append(allIDs, id)
	}
	for id := range clearFlags {
		if _, exists := setFlags[id]; !exists {
			allIDs = append(allIDs, id)
		}
	}

	if len(allIDs) == 0 {
		return nil
	}

	// Build CASE expression for flags update
	// flags = (flags | setFlag) & ~clearFlag
	var setCases, clearCases []string
	var args []interface{}

	// Build SET cases: flags | value
	for id, flag := range setFlags {
		setCases = append(setCases, "WHEN id = ? THEN ?")
		args = append(args, id, int(flag))
	}

	// Build CLEAR cases: flags & ~value
	for id, flag := range clearFlags {
		clearCases = append(clearCases, "WHEN id = ? THEN ?")
		args = append(args, id, int(flag))
	}

	setExpr := "0"
	clearExpr := "0"

	if len(setCases) > 0 {
		setExpr = fmt.Sprintf("CASE %s ELSE 0 END", strings.Join(setCases, " "))
	}

	if len(clearCases) > 0 {
		clearExpr = fmt.Sprintf("CASE %s ELSE 0 END", strings.Join(clearCases, " "))
	}

	// Build IN clause placeholders manually for raw SQL
	inPlaceholders := make([]string, len(allIDs))
	for i := range allIDs {
		inPlaceholders[i] = "?"
	}

	nowFunc := "NOW()"
	if dialect.IsSQLite(db) {
		nowFunc = "datetime('now')"
	}
	sql := fmt.Sprintf(`
	UPDATE chunks
    SET flags = (flags | (%s)) & ~(%s),
        updated_at = %s
    WHERE tenant_id = ?
      AND knowledge_base_id = ?
      AND id IN (%s)
`, setExpr, clearExpr, nowFunc, strings.Join(inPlaceholders, ","))

	args = append(args, tenantID, kbID)
	for _, id := range allIDs {
		args = append(args, id)
	}

	return db.WithContext(ctx).Exec(sql, args...).Error
}

// UpdateChunkFieldsByTagID updates fields for all chunks with the specified tag ID.
// Returns the list of affected chunk IDs for syncing with retriever engines.
// newTagID: if not nil, updates tag_id to this value (empty string means uncategorized)
func (r *chunkRepository) UpdateChunkFieldsByTagID(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	tagID string,
	isEnabled *bool,
	setFlags types.ChunkFlags,
	clearFlags types.ChunkFlags,
	newTagID *string,
	excludeIDs []string,
) ([]string, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if isEnabled == nil && setFlags == 0 && clearFlags == 0 && newTagID == nil {
		return nil, nil
	}
	// Return every affected entry, including tag-only and flag-only changes.
	// Callers use these IDs for index synchronization and subsequent patches.
	var affectedIDs []string
	selection := db.WithContext(ctx).Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND chunk_type = ?", tenantID, kbID, types.ChunkTypeFAQ)
	if tagID != "" {
		selection = selection.Where("tag_id = ?", tagID)
	}
	if len(excludeIDs) > 0 {
		selection = selection.Where("id NOT IN ?", excludeIDs)
	}
	if err := selection.Pluck("id", &affectedIDs).Error; err != nil {
		return nil, err
	}

	// Build update query
	updates := map[string]interface{}{
		"updated_at": time.Now().UTC(),
	}

	if isEnabled != nil {
		updates["is_enabled"] = *isEnabled
	}

	// Handle newTagID update
	if newTagID != nil {
		updates["tag_id"] = *newTagID
	}

	query := db.WithContext(ctx).Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND chunk_type = ?",
			tenantID, kbID, types.ChunkTypeFAQ)

	if tagID != "" {
		query = query.Where("tag_id = ?", tagID)
	}

	if len(excludeIDs) > 0 {
		query = query.Where("id NOT IN ?", excludeIDs)
	}

	// Handle flags update
	if setFlags != 0 || clearFlags != 0 {
		flagsExpr := "flags"
		if setFlags != 0 {
			flagsExpr = fmt.Sprintf("(%s | %d)", flagsExpr, int(setFlags))
		}
		if clearFlags != 0 {
			flagsExpr = fmt.Sprintf("(%s & ~%d)", flagsExpr, int(clearFlags))
		}
		updates["flags"] = db.Raw(flagsExpr)
	}

	if err := query.Updates(updates).Error; err != nil {
		return nil, err
	}

	return affectedIDs, nil
}

type chunkIDHash struct {
	ID          string `gorm:"column:id"`
	ContentHash string `gorm:"column:content_hash"`
}

const faqChunkDiffBatchSize = 5000

// listFAQChunkIDHashesByKB loads id/content_hash pairs for all FAQ chunks in a KB.
func (r *chunkRepository) listFAQChunkIDHashesByKB(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) ([]chunkIDHash, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var all []chunkIDHash
	var lastID string

	for {
		var batch []chunkIDHash
		query := db.WithContext(ctx).Model(&types.Chunk{}).
			Select("id, content_hash").
			Where("tenant_id = ? AND knowledge_base_id = ? AND chunk_type = ?",
				tenantID, kbID, types.ChunkTypeFAQ).
			Order("id ASC").
			Limit(faqChunkDiffBatchSize)
		if lastID != "" {
			query = query.Where("id > ?", lastID)
		}
		if err := query.Find(&batch).Error; err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		all = append(all, batch...)
		lastID = batch[len(batch)-1].ID
		if len(batch) < faqChunkDiffBatchSize {
			break
		}
	}
	return all, nil
}

func diffFAQChunkIDsByContentHash(src, dst []chunkIDHash) (
	chunksToAdd, chunksToDelete []string,
	matched []types.FAQChunkSyncPair,
) {
	dstHashes := make(map[string]struct{}, len(dst))
	dstIDByHash := make(map[string]string, len(dst))
	dstIDsByHash := make(map[string][]string, len(dst))
	for _, pair := range dst {
		dstHashes[pair.ContentHash] = struct{}{}
		if _, ok := dstIDByHash[pair.ContentHash]; !ok {
			dstIDByHash[pair.ContentHash] = pair.ID
		}
		dstIDsByHash[pair.ContentHash] = append(dstIDsByHash[pair.ContentHash], pair.ID)
	}
	srcHashes := make(map[string]struct{}, len(src))
	for _, pair := range src {
		srcHashes[pair.ContentHash] = struct{}{}
	}

	for _, pair := range src {
		if _, exists := dstHashes[pair.ContentHash]; !exists {
			chunksToAdd = append(chunksToAdd, pair.ID)
			continue
		}
		if dstID, ok := dstIDByHash[pair.ContentHash]; ok {
			matched = append(matched, types.FAQChunkSyncPair{
				SrcChunkID: pair.ID,
				DstChunkID: dstID,
			})
		}
	}
	for _, pair := range dst {
		if _, exists := srcHashes[pair.ContentHash]; !exists {
			chunksToDelete = append(chunksToDelete, pair.ID)
		}
	}
	for hash, ids := range dstIDsByHash {
		if hash == "" || len(ids) <= 1 {
			continue
		}
		if _, inSrc := srcHashes[hash]; !inSrc {
			continue
		}
		canonical := dstIDByHash[hash]
		for _, id := range ids {
			if id != canonical {
				chunksToDelete = append(chunksToDelete, id)
			}
		}
	}
	return chunksToAdd, chunksToDelete, matched
}

// FAQChunkDiff compares FAQ chunks between two knowledge bases and returns the differences.
// Returns: chunksToAdd (IDs of chunks in src whose content_hash is not in dst),
//
//	chunksToDelete (IDs of chunks in dst whose content_hash is not in src, plus
//	duplicate dst chunks that share a content_hash with another dst chunk when
//	that hash still exists in src)
func (r *chunkRepository) FAQChunkDiff(
	ctx context.Context,
	srcTenantID uint64, srcKBID string,
	dstTenantID uint64, dstKBID string,
) (*types.FAQChunkDiffResult, error) {
	srcPairs, err := r.listFAQChunkIDHashesByKB(ctx, srcTenantID, srcKBID)
	if err != nil {
		return nil, fmt.Errorf("failed to list source FAQ chunks: %w", err)
	}
	dstPairs, err := r.listFAQChunkIDHashesByKB(ctx, dstTenantID, dstKBID)
	if err != nil {
		return nil, fmt.Errorf("failed to list destination FAQ chunks: %w", err)
	}

	add, del, matched := diffFAQChunkIDsByContentHash(srcPairs, dstPairs)
	return &types.FAQChunkDiffResult{
		ChunksToAdd:    add,
		ChunksToDelete: del,
		MatchedPairs:   matched,
	}, nil
}

// ListFAQChunkStatusByIDs loads status fields for FAQ clone sync.
func (r *chunkRepository) ListFAQChunkStatusByIDs(
	ctx context.Context,
	tenantID uint64,
	ids []string,
) (map[string]*types.FAQChunkStatus, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if len(ids) == 0 {
		return map[string]*types.FAQChunkStatus{}, nil
	}
	const batchSize = 5000
	var chunks []*types.Chunk
	for i := 0; i < len(ids); i += batchSize {
		end := i + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		var batch []*types.Chunk
		if err := db.WithContext(ctx).
			Select("id, tag_id, is_enabled, flags, metadata").
			Where("tenant_id = ? AND id IN ?", tenantID, ids[i:end]).
			Find(&batch).Error; err != nil {
			return nil, err
		}
		chunks = append(chunks, batch...)
	}
	out := make(map[string]*types.FAQChunkStatus, len(chunks))
	for _, chunk := range chunks {
		strategy := types.AnswerStrategyAll
		if meta, err := chunk.FAQMetadata(); err == nil && meta != nil {
			strategy = meta.AnswerStrategy
		}
		out[chunk.ID] = &types.FAQChunkStatus{
			ID:             chunk.ID,
			TagID:          chunk.TagID,
			IsEnabled:      chunk.IsEnabled,
			Flags:          chunk.Flags,
			AnswerStrategy: strategy,
			Metadata:       chunk.Metadata,
		}
	}
	return out, nil
}

// ListRecommendedFAQChunks lists FAQ chunks with the recommended flag set.
// Filter by explicitly selected kbIDs, knowledgeIDs, and/or FAQ tagIDs (OR relationship).
// Returns up to `limit` chunks sorted by updated_at descending.
func (r *chunkRepository) ListRecommendedFAQChunks(
	ctx context.Context,
	tenantID uint64,
	kbIDs []string,
	knowledgeIDs []string,
	tagIDs []string,
	limit int,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if limit <= 0 {
		limit = 10
	}
	if len(kbIDs) == 0 && len(knowledgeIDs) == 0 && len(tagIDs) == 0 {
		return nil, nil
	}
	var chunks []*types.Chunk
	query := db.WithContext(ctx).
		Select("id, knowledge_id, knowledge_base_id, chunk_type, metadata, flags, updated_at").
		Where("tenant_id = ? AND chunk_type = ? AND status IN ? AND is_enabled = ? AND flags & ? != 0",
			tenantID, types.ChunkTypeFAQ, []int{int(types.ChunkStatusIndexed), int(types.ChunkStatusDefault)}, true, int(types.ChunkFlagRecommended))
	var scopeClauses []string
	var scopeArgs []interface{}
	if len(kbIDs) > 0 {
		scopeClauses = append(scopeClauses, "knowledge_base_id IN ?")
		scopeArgs = append(scopeArgs, kbIDs)
	}
	if len(knowledgeIDs) > 0 {
		scopeClauses = append(scopeClauses, "knowledge_id IN ?")
		scopeArgs = append(scopeArgs, knowledgeIDs)
	}
	if len(tagIDs) > 0 {
		scopeClauses = append(scopeClauses, "tag_id IN ?")
		scopeArgs = append(scopeArgs, tagIDs)
	}
	query = query.Where("("+strings.Join(scopeClauses, " OR ")+")", scopeArgs...)

	if err := query.
		Order("RANDOM()").
		Limit(limit).
		Find(&chunks).Error; err != nil {
		return nil, err
	}
	return chunks, nil
}

// ListRecentDocumentChunksWithQuestions lists recent document chunks that have generated questions.
// Filter by kbIDs and/or knowledgeIDs (OR relationship). At least one must be non-empty.
// Returns up to `limit` chunks sorted by updated_at descending.
func (r *chunkRepository) ListRecentDocumentChunksWithQuestions(
	ctx context.Context,
	tenantID uint64,
	kbIDs []string,
	knowledgeIDs []string,
	limit int,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	if limit <= 0 {
		limit = 10
	}
	if len(kbIDs) == 0 && len(knowledgeIDs) == 0 {
		return nil, nil
	}
	var chunks []*types.Chunk

	baseQuery := db.WithContext(ctx).
		Select("id, knowledge_id, knowledge_base_id, chunk_type, metadata, updated_at").
		Where("tenant_id = ? AND chunk_type = ? AND status IN ? AND is_enabled = ?",
			tenantID, types.ChunkTypeText, []int{int(types.ChunkStatusIndexed), int(types.ChunkStatusDefault)}, true)

	if len(kbIDs) > 0 && len(knowledgeIDs) > 0 {
		baseQuery = baseQuery.Where("knowledge_base_id IN ? OR knowledge_id IN ?", kbIDs, knowledgeIDs)
	} else if len(knowledgeIDs) > 0 {
		// 指定了具体知识文档，直接按 knowledge_id 过滤（忽略 kbIDs）
		baseQuery = baseQuery.Where("knowledge_id IN ?", knowledgeIDs)
	} else if len(kbIDs) > 0 {
		baseQuery = baseQuery.Where("knowledge_base_id IN ?", kbIDs)
	}

	// Query chunks that have non-empty generated_questions in metadata
	if dialect.IsPostgres(db) {
		if err := baseQuery.
			Where(
				"metadata IS NOT NULL AND metadata::text != '{}' AND " +
					"jsonb_array_length(COALESCE(metadata->'generated_questions', '[]'::jsonb)) > 0",
			).
			Order("RANDOM()").
			Limit(limit).
			Find(&chunks).Error; err != nil {
			return nil, err
		}
	} else {
		if err := baseQuery.
			Where("metadata IS NOT NULL AND json_array_length(json_extract(metadata, '$.generated_questions')) > 0").
			Order("RANDOM()").
			Limit(limit).
			Find(&chunks).Error; err != nil {
			return nil, err
		}
	}

	return chunks, nil
}

func (r *chunkRepository) ListAllChunksByKnowledgeID(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
) ([]*types.Chunk, error) {
	db, connErr := r.conn(ctx, tenantID)
	if connErr != nil {
		return nil, connErr
	}
	var chunks []*types.Chunk
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_id = ?", tenantID, knowledgeID).
		Order("id ASC").
		Find(&chunks).
		Error
	return chunks, err
}
