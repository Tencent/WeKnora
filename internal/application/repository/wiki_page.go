package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/database/dialect"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrWikiPageNotFound is returned when a wiki page is not found
var ErrWikiPageNotFound = errors.New("wiki page not found")

// ErrWikiIssueNotFound means no issue with that ID belongs to the knowledge base.
var ErrWikiIssueNotFound = errors.New("wiki issue not found")

// ErrWikiPageConflict is returned when an optimistic lock conflict is detected
var ErrWikiPageConflict = errors.New("wiki page version conflict")

// wikiPageRepository implements the WikiPageRepository interface
type wikiPageRepository struct {
	db *gorm.DB
}

// NewWikiPageRepository creates a new wiki page repository
func NewWikiPageRepository(db *gorm.DB) interfaces.WikiPageRepository {
	return &wikiPageRepository{db: db}
}

func (r *wikiPageRepository) wikiCategoryRankOrder() string {
	if dialect.IsSQLite(r.db) {
		return "CASE WHEN COALESCE(json_array_length(category_path), 0) > 0 THEN 0 ELSE 1 END ASC"
	}
	return "CASE WHEN COALESCE(jsonb_array_length(category_path), 0) > 0 THEN 0 ELSE 1 END ASC"
}

// wikiPageListSortColumn maps a caller-supplied sort_by to a quoted identifier.
// Each Name is a string literal so user input never enters the ORDER BY text
// (GORM quotes the column; direction is clause.OrderByColumn.Desc, not sprintf).
func wikiPageListSortColumn(sortBy string) clause.Column {
	switch sortBy {
	case "title":
		return clause.Column{Name: "title"}
	case "created_at":
		return clause.Column{Name: "created_at"}
	case "updated_at":
		return clause.Column{Name: "updated_at"}
	case "page_type":
		return clause.Column{Name: "page_type"}
	case "wiki_path":
		return clause.Column{Name: "wiki_path"}
	case "sort_order":
		return clause.Column{Name: "sort_order"}
	case "depth":
		return clause.Column{Name: "depth"}
	default:
		return clause.Column{Name: "updated_at"}
	}
}

func (r *wikiPageRepository) applyWikiPageListOrder(query *gorm.DB, sortBy, sortOrder string) *gorm.DB {
	col := wikiPageListSortColumn(sortBy)
	desc := sortOrder != "asc"
	if col.Name == "wiki_path" {
		return query.Order(r.wikiCategoryRankOrder()).
			Order(clause.OrderByColumn{Column: col, Desc: desc}).
			Order(clause.OrderByColumn{Column: clause.Column{Name: "sort_order"}}).
			Order(clause.OrderByColumn{Column: clause.Column{Name: "title"}})
	}
	return query.Order(clause.OrderByColumn{Column: col, Desc: desc})
}

func (r *wikiPageRepository) wikiEmptyInLinksPredicate() string {
	if dialect.IsSQLite(r.db) {
		return "(in_links IS NULL OR json_array_length(in_links) = 0)"
	}
	// in_links is a json column (gorm:"type:json") and PostgreSQL defines no
	// equality operator for json — only for jsonb. Comparing the column against
	// '[]'::JSONB therefore fails the query with SQLSTATE 42883, so cast the
	// column. jsonb equality also ignores the whitespace an older or
	// hand-written row may carry.
	return "(in_links IS NULL OR in_links::jsonb IN ('[]'::JSONB, 'null'::JSONB))"
}

func normalizeWikiPageTimes(page *types.WikiPage) {
	if page == nil {
		return
	}
	page.CreatedAt = normalizeTimeUTC(page.CreatedAt)
	page.UpdatedAt = normalizeTimeUTC(page.UpdatedAt)
}

// Create inserts a page only while its knowledge base is active.
func (r *wikiPageRepository) Create(ctx context.Context, page *types.WikiPage) error {
	normalizeWikiPageTimes(page)
	if types.WikiPageProgressCommitFromContext(ctx) != nil {
		return r.withWikiPageProgressWrite(ctx, page, true, func(tx *gorm.DB) error {
			return tx.Create(page).Error
		})
	}
	originalSnapshot := page.ProgressSnapshot
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Keep the mainline KB guard and snapshot refresh in the same create transaction.
		// Progress writes already lock and validate their owners before writing receipts.
		if err := assertWikiKnowledgeBaseActive(tx, page); err != nil {
			return err
		}
		if err := tx.Create(page).Error; err != nil {
			return err
		}
		if page.ContributionVersion > 0 {
			// Renaming creates a new page ID. Copy only from the verified
			// old incarnation, never from display fields sent by clients.
			source, ok := types.WikiPageWriteSnapshotFromContext(ctx)
			if !ok || source.ID == page.ID || source.TenantID != page.TenantID ||
				source.KnowledgeBaseID != page.KnowledgeBaseID ||
				source.ContributionVersion != page.ContributionVersion {
				return ErrWikiPageConflict
			}
			if err := checkWikiPageWriteSnapshot(tx, source); err != nil {
				return err
			}
			if err := tx.Exec("INSERT INTO wiki_page_contributions (page_id,knowledge_id,content,chunk_refs) "+
				"SELECT ?,knowledge_id,content,chunk_refs FROM wiki_page_contributions WHERE page_id=?",
				page.ID, source.ID).Error; err != nil {
				return err
			}
		}
		return refreshWikiPageProgressSnapshot(tx, page)
	})
	if err != nil {
		page.ProgressSnapshot = originalSnapshot
	}
	return err
}

// GetOrCreate inserts page, or returns the live page that already owns
// (knowledge_base_id, slug) when a concurrent writer won the race.
//
// Batch ingest resolves "does this slug exist" from a snapshot taken
// before the reduce phase, so two batches — or a retry overlapping a new
// batch — can both decide the slug is missing and then collide on the
// unique index idx_wiki_pages_kb_slug. A bare insert turns that race
// into a permanent REDUCE_FAILED: every retry replays the same losing
// insert and the document never leaves finalizing. Catching the
// unique-key violation and returning the winner's row instead lets the
// caller apply its content through the normal versioned update path.
//
// The refetch runs outside the insert transaction: a failed INSERT
// aborts a PostgreSQL transaction, so the lookup must not run inside
// it. When the winner's row is gone by refetch time (soft-deleted in
// between), the original conflict error is returned and the next retry
// recreates the page.
//
// Deliberately not ON CONFLICT DO NOTHING: that statement is only
// valid where the partial index exists, and AutoMigrate-only schemas
// (several wiki ingest test harnesses) do not have it — the statement
// itself would fail even with no conflicting row.
func (r *wikiPageRepository) GetOrCreate(ctx context.Context, page *types.WikiPage) (*types.WikiPage, bool, error) {
	err := r.Create(ctx, page)
	if err == nil {
		return page, true, nil
	}
	if !isWikiPageUniqueViolation(err) {
		return nil, false, err
	}
	existing, getErr := r.GetBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	if getErr != nil {
		return nil, false, err
	}
	return existing, false, nil
}

// isWikiPageUniqueViolation recognizes a duplicate-key error on both
// dialects, translated or not. Same shape as isCredentialUniqueViolation.
func isWikiPageUniqueViolation(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique constraint")
}

// assertWikiKnowledgeBaseActive verifies the page's knowledge base still
// exists for this tenant. An in-flight Wiki worker may finish after the
// KB cleanup has run, so the check runs inside the write transaction
// with a SHARE lock to serialize against the KB soft-delete.
func assertWikiKnowledgeBaseActive(tx *gorm.DB, page *types.WikiPage) error {
	var kb types.KnowledgeBase
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
		Where("id = ? AND tenant_id = ?", page.KnowledgeBaseID, page.TenantID).
		Take(&kb).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrKnowledgeBaseNotFound
	}
	return err
}

// Update updates an existing wiki page record with optimistic locking.
// Increments version — use only for content changes visible to the user.
// The caller must set page.Version to the expected current version.
//
// The write goes through an explicit column map (not GORM's struct Updates)
// so cleared fields persist: struct Updates skips zero values, which used to
// make "empty the summary" silently not stick while the follow-up UpdateMeta
// map call *did* write empty status — one inconsistent half-update. The map
// covers every column UpdatePage mutates, so no UpdateMeta chaser is needed.
func (r *wikiPageRepository) Update(ctx context.Context, page *types.WikiPage) error {
	return updateWikiPageRow(r.db.WithContext(ctx), page)
}

// UpdateWithRevision snapshots the version being superseded and applies the
// update atomically. Doing both in one transaction is what makes the history
// trustworthy: a failed update can no longer leave behind a snapshot of a
// version that is still current, which would show up twice in the history
// and be un-revertable.
func (r *wikiPageRepository) UpdateWithRevision(
	ctx context.Context, page *types.WikiPage, rev *types.WikiPageRevision,
) error {
	write := func(tx *gorm.DB) error {
		// 进度路径已先锁定回执和页面；在同一事务内再核对本次模型读取的快照。
		// 普通写入仍由外层短事务保护，不能让快照检查与正文保存分离。
		if err := checkWikiPageWriteSnapshot(tx, page); err != nil {
			return err
		}
		if rev != nil {
			rev.EditedAt = normalizeTimeUTC(rev.EditedAt)
			rev.CreatedAt = normalizeTimeUTC(rev.CreatedAt)
			// An already-present (page_id, version) pair means a concurrent
			// writer snapshotted the same version first; its copy is
			// identical, so leaving it alone is correct.
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "page_id"}, {Name: "version"}},
				DoNothing: true,
			}).Create(rev).Error; err != nil {
				return err
			}
		}
		return updateWikiPageRow(tx, page)
	}
	if types.WikiPageProgressCommitFromContext(ctx) != nil {
		return r.withWikiPageProgressWrite(ctx, page, false, write)
	}
	return r.db.WithContext(ctx).Transaction(write)
}

// updateWikiPageRow performs the versioned page write on the given handle
// (plain connection or transaction). On failure page.Version is restored so
// the caller never observes a bumped version for a write that did not land.
func updateWikiPageRow(db *gorm.DB, page *types.WikiPage) error {
	normalizeWikiPageTimes(page)
	if page.UpdatedAt.IsZero() {
		page.UpdatedAt = time.Now().UTC()
	}
	expectedVersion := page.Version
	page.Version = expectedVersion + 1

	result := db.
		Model(page).
		Where("id = ? AND version = ? AND contribution_version = ?",
			page.ID, expectedVersion, page.ContributionVersion).
		Updates(map[string]interface{}{
			"title":            page.Title,
			"content":          page.Content,
			"summary":          page.Summary,
			"page_type":        page.PageType,
			"status":           page.Status,
			"aliases":          page.Aliases,
			"out_links":        page.OutLinks,
			"source_refs":      page.SourceRefs,
			"chunk_refs":       page.ChunkRefs,
			"page_metadata":    page.PageMetadata,
			"parent_slug":      page.ParentSlug,
			"folder_id":        page.FolderID,
			"category_path":    page.CategoryPath,
			"wiki_path":        page.WikiPath,
			"depth":            page.Depth,
			"sort_order":       page.SortOrder,
			"last_edit_source": page.LastEditSource,
			"last_editor_id":   page.LastEditorID,
			"version":          page.Version,
			"updated_at":       page.UpdatedAt,
		})
	if result.Error != nil {
		page.Version = expectedVersion
		return result.Error
	}
	if result.RowsAffected == 0 {
		page.Version = expectedVersion
		// Could be not found or version conflict — check which
		var count int64
		db.Model(&types.WikiPage{}).Where("id = ?", page.ID).Count(&count)
		if count == 0 {
			return ErrWikiPageNotFound
		}
		return ErrWikiPageConflict
	}
	return nil
}

// wikiRevisionListColumns is the projection for revision listings — every
// column except the potentially multi-hundred-KB content body.
const wikiRevisionListColumns = "id, tenant_id, knowledge_base_id, page_id, slug, version, " +
	"title, page_type, status, summary, aliases, edit_source, editor_id, edited_at, created_at"

// ListRevisions returns snapshots for a page newest-first, content omitted.
func (r *wikiPageRepository) ListRevisions(
	ctx context.Context, kbID string, pageID string, limit int, offset int,
) ([]*types.WikiPageRevision, int64, error) {
	base := r.db.WithContext(ctx).Model(&types.WikiPageRevision{}).
		Where("knowledge_base_id = ? AND page_id = ?", kbID, pageID)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var revs []*types.WikiPageRevision
	if err := base.
		Select(wikiRevisionListColumns).
		Order("version DESC").
		Limit(limit).
		Offset(offset).
		Find(&revs).Error; err != nil {
		return nil, 0, err
	}
	return revs, total, nil
}

// GetRevision returns one snapshot with content.
func (r *wikiPageRepository) GetRevision(
	ctx context.Context, kbID string, pageID string, version int,
) (*types.WikiPageRevision, error) {
	var rev types.WikiPageRevision
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND page_id = ? AND version = ?", kbID, pageID, version).
		First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWikiPageNotFound
		}
		return nil, err
	}
	return &rev, nil
}

// PruneRevisions applies the two-tier retention described by req: the soft
// cap only touches snapshots whose author is listed as prunable, the hard cap
// applies to everything.
func (r *wikiPageRepository) PruneRevisions(ctx context.Context, req types.WikiRevisionPruneRequest) error {
	if req.PageID == "" {
		return nil
	}
	db := r.db.WithContext(ctx)
	if req.KeepFromVersion > 0 && len(req.PrunableSources) > 0 {
		if err := db.
			Where("page_id = ? AND version < ? AND edit_source IN ?",
				req.PageID, req.KeepFromVersion, req.PrunableSources).
			Delete(&types.WikiPageRevision{}).Error; err != nil {
			return err
		}
	}
	if req.HardKeepFromVersion > 0 {
		if err := db.
			Where("page_id = ? AND version < ?", req.PageID, req.HardKeepFromVersion).
			Delete(&types.WikiPageRevision{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteRevisionsByPage hard-deletes a page's whole snapshot history. Pages
// themselves are soft-deleted, but a soft-deleted page is unreachable through
// every read path, so its snapshots would be dead weight — and they are the
// bulkiest rows the wiki stores.
func (r *wikiPageRepository) DeleteRevisionsByPage(ctx context.Context, pageID string) error {
	if pageID == "" {
		return nil
	}
	return r.db.WithContext(ctx).
		Where("page_id = ?", pageID).
		Delete(&types.WikiPageRevision{}).Error
}

// UpdateAutoLinkedContent persists content changes produced by the automatic
// link decorators (cross-link injection, dead-link cleanup) without bumping
// `version`. These passes rewrite the same revision with wiki-link markup
// added or removed; treating them as real edits would make newly-ingested
// pages appear as v2 on first view and confuse users who expect `version` to
// correspond to the number of intentional revisions.
func (r *wikiPageRepository) UpdateAutoLinkedContent(ctx context.Context, page *types.WikiPage) error {
	result := r.db.WithContext(ctx).
		Model(page).
		Where("id = ?", page.ID).
		Updates(map[string]interface{}{
			"content":    page.Content,
			"out_links":  page.OutLinks,
			"updated_at": page.UpdatedAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrWikiPageNotFound
	}
	return nil
}

// UpdateMeta 保存来源、状态和目录等元数据，不修改反链或版本。
func (r *wikiPageRepository) UpdateMeta(ctx context.Context, page *types.WikiPage) error {
	write := func(tx *gorm.DB) error {
		if err := checkWikiPageWriteSnapshot(tx, page); err != nil {
			return err
		}
		return updateWikiPageMetaRow(tx, page)
	}
	if types.WikiPageProgressCommitFromContext(ctx) != nil {
		// 只复用持久进度的事务，不另起事务或改变回执、页面的锁顺序。
		return r.withWikiPageProgressWrite(ctx, page, false, write)
	}
	if _, guarded := types.WikiPageWriteSnapshotFromContext(ctx); guarded {
		return r.db.WithContext(ctx).Transaction(write)
	}
	return updateWikiPageMetaRow(r.db.WithContext(ctx), page)
}

// PublishDraftPage 只发布身份仍匹配的草稿，不能把调用方的旧元数据快照写回。
// 已发布或归档的存活页不再更新；回执版本过期时跳过，删除、替换或范围不符时返回未找到。
func (r *wikiPageRepository) PublishDraftPage(
	ctx context.Context, tenantID uint64, kbID, pageID, slug string,
) error {
	publication, guarded := types.WikiPagePublicationFromContext(ctx)
	if guarded && (publication.TenantID != tenantID || publication.KnowledgeBaseID != kbID ||
		publication.PageID != pageID || publication.Slug != slug || publication.PageVersion <= 0) {
		return errors.New("invalid wiki page publication: identity or receipt version does not match")
	}
	write := func(db *gorm.DB) error {
		identity := "tenant_id = ? AND knowledge_base_id = ? AND id = ? AND slug = ?"
		query := db.Model(&types.WikiPage{}).
			Where(identity, tenantID, kbID, pageID, slug).
			Where("status = ?", types.WikiPageStatusDraft)
		if guarded {
			// 版本由已提交回执授权；必须与状态在同一条 SQL 中比较，不能发布读取后保存的新草稿。
			query = query.Where("version = ?", publication.PageVersion)
		}
		result := query.Updates(map[string]interface{}{
			"status":     types.WikiPageStatusPublished,
			"updated_at": time.Now().UTC(),
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			return nil
		}
		// 保留相同身份和软删除条件，避免把已删除的旧页或同路径新页当作发布成功。
		var count int64
		if err := db.Model(&types.WikiPage{}).
			Where(identity, tenantID, kbID, pageID, slug).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return ErrWikiPageNotFound
		}
		return nil
	}
	db := r.db.WithContext(ctx)
	if guarded && publication.Claim != (types.WikiProgressClaim{}) {
		return db.Transaction(func(tx *gorm.DB) error {
			if err := lockWikiPublication(tx, publication); err != nil {
				return err
			}
			return write(tx)
		})
	}
	return write(db)
}

// updateWikiPageMetaRow 保持原有元数据写入语义，同时允许与持久进度共用一个事务。
func updateWikiPageMetaRow(db *gorm.DB, page *types.WikiPage) error {
	// 反链由专用原子操作维护，避免这份元数据快照覆盖并发添加的链接。
	fields := map[string]interface{}{
		"out_links":     page.OutLinks,
		"aliases":       page.Aliases,
		"status":        page.Status,
		"source_refs":   page.SourceRefs,
		"chunk_refs":    page.ChunkRefs,
		"page_metadata": page.PageMetadata,
		"parent_slug":   page.ParentSlug,
		"folder_id":     page.FolderID,
		"category_path": page.CategoryPath,
		"wiki_path":     page.WikiPath,
		"depth":         page.Depth,
		"sort_order":    page.SortOrder,
		"updated_at":    page.UpdatedAt,
	}
	expected := page.ContributionVersion
	commit := types.WikiPageProgressCommitFromContext(db.Statement.Context)
	if commit != nil && len(commit.Contributions) > 0 {
		fields["contribution_version"] = page.ContributionVersion
		expected--
	}
	result := db.Model(page).Where("id = ? AND contribution_version = ?", page.ID, expected).Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := db.Model(&types.WikiPage{}).Where("id=?", page.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrWikiPageConflict
		}
		return ErrWikiPageNotFound
	}
	return nil
}

// GetByID retrieves a wiki page by its unique ID
func (r *wikiPageRepository) GetByID(ctx context.Context, id string) (*types.WikiPage, error) {
	var page types.WikiPage
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&page).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWikiPageNotFound
		}
		return nil, err
	}
	snapshot, err := types.WikiPageProgressSnapshot(&page)
	if err != nil {
		return nil, err
	}
	page.ProgressSnapshot = snapshot
	return &page, nil
}

// GetBySlug retrieves a wiki page by slug within a knowledge base
func (r *wikiPageRepository) GetBySlug(ctx context.Context, kbID string, slug string) (*types.WikiPage, error) {
	var page types.WikiPage
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND slug = ?", kbID, slug).
		First(&page).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWikiPageNotFound
		}
		return nil, err
	}
	snapshot, err := types.WikiPageProgressSnapshot(&page)
	if err != nil {
		return nil, err
	}
	page.ProgressSnapshot = snapshot
	return &page, nil
}

// List retrieves wiki pages with filtering and pagination
func (r *wikiPageRepository) List(ctx context.Context, req *types.WikiPageListRequest) ([]*types.WikiPage, int64, error) {
	query := r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Where("knowledge_base_id = ?", req.KnowledgeBaseID)

	if req.SourceRef != "" {
		predicate, args, err := r.wikiSourceRefsMatchPredicate([]string{req.SourceRef})
		if err != nil {
			return nil, 0, err
		}
		query = query.Where(predicate, args...)
	}
	if pageTypes := types.SplitWikiPageTypes(req.PageType); len(pageTypes) == 1 {
		query = query.Where("page_type = ?", pageTypes[0])
	} else if len(pageTypes) > 1 {
		query = query.Where("page_type IN ?", pageTypes)
	}
	if req.Status != "" {
		query = query.Where("status = ?", req.Status)
	}
	if terms := strings.Fields(req.Query); len(terms) > 0 {
		// Match each whitespace-separated keyword as a case-insensitive
		// substring across title, content, and aliases on both PostgreSQL and
		// SQLite. Splitting terms preserves PostgreSQL's prior multi-word
		// cross-field plainto_tsquery matching while restoring Chinese
		// substring search that 'simple' tsvector could not segment.
		for _, term := range terms {
			pattern := "%" + escapeLikeKeyword(term) + "%"
			query = query.Where(
				"(LOWER(title) LIKE LOWER(?) ESCAPE ? OR "+
					"LOWER(content) LIKE LOWER(?) ESCAPE ? OR "+
					"LOWER(CAST(aliases AS TEXT)) LIKE LOWER(?) ESCAPE ?)",
				pattern, likeEscapeChar, pattern, likeEscapeChar, pattern, likeEscapeChar,
			)
		}
	}
	// Directory filters are pushed to SQL so the DB does the counting and
	// pagination instead of loading every page of the type into memory. `depth`
	// is a cached column (= len(category_path)); `category_path` is a JSON column
	// whose stored text is json.Marshal of the folder path segments, so we
	// compare against the same encoding (literal segments, since the filter is a
	// folder path and folder names are authoritative). Postgres needs an explicit
	// jsonb cast for array equality; SQLite stores JSON as TEXT and compares
	// directly.
	if req.FolderID != nil {
		query = query.Where("folder_id = ?", *req.FolderID)
	}
	if req.CategoryDepth != nil {
		query = query.Where("depth = ?", *req.CategoryDepth)
	}
	if wantPath := types.TrimWikiFolderSegments(req.CategoryPath); len(wantPath) > 0 {
		if encoded, err := json.Marshal([]string(wantPath)); err == nil {
			switch dialect.Name(r.db) {
			case dialect.Postgres:
				query = query.Where("category_path::jsonb = ?::jsonb", string(encoded))
			case dialect.SQLite:
				// StringArray.Value yields []byte, which SQLite stores as a BLOB;
				// a BLOB never compares equal to a TEXT bind, so compare the
				// text form instead.
				query = query.Where("CAST(category_path AS TEXT) = ?", string(encoded))
			default:
				query = query.Where("category_path = ?", string(encoded))
			}
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query = r.applyWikiPageListOrder(query, req.SortBy, req.SortOrder)

	page := req.Page
	if page < 1 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	// Pagination
	query = query.Offset(offset).Limit(pageSize)

	var pages []*types.WikiPage
	if err := query.Find(&pages).Error; err != nil {
		return nil, 0, err
	}
	return pages, total, nil
}

// ListByType retrieves all wiki pages of a given type within a knowledge base
func (r *wikiPageRepository) ListByType(ctx context.Context, kbID string, pageType string) ([]*types.WikiPage, error) {
	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND page_type = ?", kbID, pageType).
		Order("updated_at DESC").
		Find(&pages).Error; err != nil {
		return nil, err
	}
	return pages, nil
}

// ListByTypeLight projects only the columns needed to render an index
// directory entry (slug, title, summary) and paginates by title ASC.
// This keeps the GET /wiki/index response cheap on KBs with tens of
// thousands of pages — the old path loaded every row including its TEXT
// content just to throw the content away on the way out.
//
// Archived pages are excluded. `limit` clamps to [1, 200]; `offset` is
// honored as-is. Returns the total non-archived count for the type
// alongside the page so the caller can render "showing N of M".
func (r *wikiPageRepository) ListByTypeLight(
	ctx context.Context,
	kbID string,
	pageType string,
	limit int,
	offset int,
) ([]types.WikiIndexEntry, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	base := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND page_type = ? AND status <> ?",
			kbID, pageType, types.WikiPageStatusArchived)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return nil, 0, nil
	}

	var entries []types.WikiIndexEntry
	if err := base.
		Select("slug", "title", "summary", "parent_slug", "category_path", "wiki_path", "depth", "sort_order").
		Order(r.wikiCategoryRankOrder()).
		Order("wiki_path ASC").
		Order("sort_order ASC").
		Order("title ASC").
		Limit(limit).
		Offset(offset).
		Scan(&entries).Error; err != nil {
		return nil, 0, err
	}
	return entries, total, nil
}

const (
	// sqliteSourceRefsArrayExpr normalizes source_refs to a valid JSON array
	// string for json_each(). StringArray.Value stores []byte as a SQLite BLOB
	// (and nil slices as "null"), while SQL defaults store TEXT, so casting to
	// TEXT keeps JSON1 parsing consistent across both storage classes.
	sqliteSourceRefsArrayExpr = "CASE " +
		"WHEN source_refs IS NULL OR NOT json_valid(CAST(source_refs AS TEXT)) THEN '[]' " +
		"WHEN json_type(CAST(source_refs AS TEXT)) = 'array' THEN CAST(source_refs AS TEXT) " +
		"ELSE '[]' END"

	// sqliteSourceRefKIDExpr extracts the trimmed knowledge ID from a
	// source_refs entry ("kid" or "kid|title"), matching
	// types.WikiSourceKnowledgeID.
	sqliteSourceRefKIDExpr = "trim(CASE " +
		"WHEN instr(ref.value, '|') > 0 THEN substr(ref.value, 1, instr(ref.value, '|') - 1) " +
		"ELSE ref.value END, ' ' || char(9) || char(10) || char(13))"
)

// wikiSourceRefsMatchPredicate builds a dialect-aware WHERE predicate matching
// rows whose source_refs JSON array references any ID in kids, in either bare
// ("kid") or titled ("kid|title") form. Empty IDs are skipped; when no valid
// ID remains it returns an empty predicate so callers can short-circuit.
func (r *wikiPageRepository) wikiSourceRefsMatchPredicate(kids []string) (string, []interface{}, error) {
	unique := make([]string, 0, len(kids))
	seen := make(map[string]struct{}, len(kids))
	for _, kid := range kids {
		kid = strings.TrimSpace(kid)
		if kid == "" {
			continue
		}
		if _, ok := seen[kid]; ok {
			continue
		}
		seen[kid] = struct{}{}
		unique = append(unique, kid)
	}
	if len(unique) == 0 {
		return "", nil, nil
	}

	if dialect.IsSQLite(r.db) {
		if len(unique) == 1 {
			predicate := "EXISTS (SELECT 1 FROM json_each(" + sqliteSourceRefsArrayExpr + ") AS ref " +
				"WHERE ref.type = 'text' AND (" + sqliteSourceRefKIDExpr + ") = ?)"
			return predicate, []interface{}{unique[0]}, nil
		}
		predicate := "EXISTS (SELECT 1 FROM json_each(" + sqliteSourceRefsArrayExpr + ") AS ref " +
			"WHERE ref.type = 'text' AND (" + sqliteSourceRefKIDExpr + ") IN ?)"
		return predicate, []interface{}{unique}, nil
	}

	clauses := make([]string, 0, len(unique)*2)
	args := make([]interface{}, 0, len(unique)*3)
	for _, kid := range unique {
		// Build the JSON needle safely so arbitrary IDs cannot break out of
		// the quoted string (e.g. IDs containing quotes or backslashes).
		needle, err := json.Marshal([]string{kid})
		if err != nil {
			return "", nil, fmt.Errorf("marshal source ref needle: %w", err)
		}
		clauses = append(clauses, "source_refs @> ?::jsonb")
		args = append(args, string(needle))

		// For the "knowledgeID|title" prefix form, match against the
		// JSON-encoded value: json.Marshal escapes special chars, and stripping
		// the trailing quote lets LIKE continue into the title portion.
		prefix, err := json.Marshal(kid + "|")
		if err != nil {
			return "", nil, fmt.Errorf("marshal source ref prefix: %w", err)
		}
		prefixStr := string(prefix)
		if len(prefixStr) >= 2 && prefixStr[len(prefixStr)-1] == '"' {
			prefixStr = prefixStr[:len(prefixStr)-1]
		}
		clauses = append(clauses, "source_refs::text LIKE ? ESCAPE ?")
		args = append(args, "%"+escapeLikePattern(prefixStr)+"%", likeEscapeChar)
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args, nil
}

// ListBySourceRef retrieves all wiki pages that reference a given source knowledge ID.
// Handles both old format ("knowledgeID") and new format ("knowledgeID|title") in source_refs JSON array.
func (r *wikiPageRepository) ListBySourceRef(
	ctx context.Context, kbID string, sourceKnowledgeID string,
) ([]*types.WikiPage, error) {
	predicate, args, err := r.wikiSourceRefsMatchPredicate([]string{sourceKnowledgeID})
	if err != nil {
		return nil, err
	}
	if predicate == "" {
		return nil, nil
	}

	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID).
		Where(predicate, args...).
		Find(&pages).Error; err != nil {
		return nil, err
	}
	return pages, nil
}

// ListSlugsBySourceRef returns just the slugs of pages that reference the
// given knowledge id. Same predicate as ListBySourceRef (both forms
// "knowledgeID" and "knowledgeID|title"), but projected down to a single
// column so the wiki ingest pipeline doesn't have to load full rows when
// it only needs a "before" set of slugs.
//
// On PostgreSQL, the containment branch uses idx_wiki_pages_source_refs (GIN
// jsonb_path_ops, included by migration 000041). The legacy text-LIKE branch
// is a substring match, so migration 000143 drops the tsvector index that
// could never serve it. On SQLite, matches array elements via json_each().
func (r *wikiPageRepository) ListSlugsBySourceRef(
	ctx context.Context, kbID string, sourceKnowledgeID string,
) ([]string, error) {
	predicate, args, err := r.wikiSourceRefsMatchPredicate([]string{sourceKnowledgeID})
	if err != nil {
		return nil, err
	}
	if predicate == "" {
		return nil, nil
	}

	var slugs []string
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Where("knowledge_base_id = ?", kbID).
		Where(predicate, args...).
		Pluck("slug", &slugs).Error; err != nil {
		return nil, err
	}
	return slugs, nil
}

// ListBySlugs returns lightweight projections (slug, title, page_type,
// status, aliases, out_links) for the given slugs in one IN query.
// Used by wiki ingest's lazy fetcher path to resolve slug -> title /
// out-links during Map/Reduce without paying for a full ListAll scan.
//
// Empty input returns nil, nil. Slugs not present in the KB are silently
// dropped from the returned map (caller treats absent slugs as "no
// such page" — the same shape ListAll had via missing keys).
func (r *wikiPageRepository) ListBySlugs(
	ctx context.Context,
	kbID string,
	slugs []string,
) (map[string]*types.WikiPageLite, error) {
	if len(slugs) == 0 {
		return nil, nil
	}
	var rows []types.WikiPageLite
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("slug", "title", "page_type", "status", "aliases", "out_links").
		Where("knowledge_base_id = ? AND slug IN ?", kbID, slugs).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]*types.WikiPageLite, len(rows))
	for i := range rows {
		r := rows[i]
		out[r.Slug] = &r
	}
	return out, nil
}

// ListDistinctCategoryPaths returns the materialized paths of existing wiki
// folders (split into segments), ordered by path and capped at maxPaths. Used
// by the batch taxonomy planner as the candidate pool of folders to reuse
// (similarity preprocessing then narrows it per batch). The folder tree is the
// single source of truth, so this no longer scans page rows.
func (r *wikiPageRepository) ListDistinctCategoryPaths(
	ctx context.Context,
	kbID string,
	maxPaths int,
) ([][]string, error) {
	if maxPaths <= 0 {
		maxPaths = 150
	}
	var paths []string
	if err := r.db.WithContext(ctx).
		Model(&types.WikiFolder{}).
		Where("knowledge_base_id = ? AND path <> ?", kbID, "").
		Order("path ASC").
		Limit(maxPaths).
		Pluck("path", &paths).Error; err != nil {
		return nil, err
	}
	out := make([][]string, 0, len(paths))
	for _, p := range paths {
		if seg := types.CleanWikiCategoryPath(strings.Split(p, "/")); len(seg) > 0 {
			out = append(out, seg)
		}
	}
	return out, nil
}

// --- Folder tree (wiki_folders) ---

// ErrWikiFolderNotFound is returned when a wiki folder is not found.
var ErrWikiFolderNotFound = errors.New("wiki folder not found")

// ErrWikiFolderConflict is returned when a sibling folder with the same name
// already exists under the same parent.
var ErrWikiFolderConflict = errors.New("wiki folder name conflict")

// ErrWikiFolderNotEmpty is returned when a folder still has a live page or
// child folder at the instant an atomic delete is attempted.
var ErrWikiFolderNotEmpty = errors.New("wiki folder is not empty")

func (r *wikiPageRepository) CreateFolder(ctx context.Context, folder *types.WikiFolder) error {
	return r.db.WithContext(ctx).Create(folder).Error
}

func (r *wikiPageRepository) GetFolderByID(ctx context.Context, kbID string, id string) (*types.WikiFolder, error) {
	var folder types.WikiFolder
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND id = ?", kbID, id).
		First(&folder).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWikiFolderNotFound
		}
		return nil, err
	}
	return &folder, nil
}

func (r *wikiPageRepository) GetChildFolderByName(
	ctx context.Context, kbID string, parentID string, name string,
) (*types.WikiFolder, error) {
	var folder types.WikiFolder
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND parent_id = ? AND name = ?", kbID, parentID, name).
		First(&folder).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWikiFolderNotFound
		}
		return nil, err
	}
	return &folder, nil
}

func (r *wikiPageRepository) ListChildFolders(
	ctx context.Context, kbID string, parentID string,
) ([]*types.WikiFolder, error) {
	var folders []*types.WikiFolder
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND parent_id = ?", kbID, parentID).
		Order("sort_order ASC").
		Order("name ASC").
		Find(&folders).Error; err != nil {
		return nil, err
	}
	return folders, nil
}

func (r *wikiPageRepository) ListAllFolders(ctx context.Context, kbID string) ([]*types.WikiFolder, error) {
	var folders []*types.WikiFolder
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID).
		Order("depth ASC").
		Order("path ASC").
		Find(&folders).Error; err != nil {
		return nil, err
	}
	return folders, nil
}

func (r *wikiPageRepository) UpdateFolder(ctx context.Context, folder *types.WikiFolder) error {
	result := r.db.WithContext(ctx).
		Model(&types.WikiFolder{}).
		Where("id = ?", folder.ID).
		Updates(map[string]interface{}{
			"parent_id":  folder.ParentID,
			"name":       folder.Name,
			"path":       folder.Path,
			"depth":      folder.Depth,
			"sort_order": folder.SortOrder,
			"updated_at": folder.UpdatedAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrWikiFolderNotFound
	}
	return nil
}

func (r *wikiPageRepository) UpdateFolders(ctx context.Context, folders []*types.WikiFolder) error {
	if len(folders) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, folder := range folders {
			result := tx.Model(&types.WikiFolder{}).
				Where("id = ?", folder.ID).
				Updates(map[string]interface{}{
					"parent_id":  folder.ParentID,
					"name":       folder.Name,
					"path":       folder.Path,
					"depth":      folder.Depth,
					"sort_order": folder.SortOrder,
					"updated_at": folder.UpdatedAt,
				})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return ErrWikiFolderNotFound
			}
		}
		return nil
	})
}

func (r *wikiPageRepository) DeleteFolder(ctx context.Context, kbID string, id string) error {
	// Keep the emptiness test in the same SQL statement as the soft delete.
	// A page move or child-folder create can race the service's earlier checks;
	// a check-then-delete sequence would otherwise leave a dangling folder_id.
	result := r.db.WithContext(ctx).Exec(`
UPDATE wiki_folders
SET deleted_at = ?
WHERE knowledge_base_id = ? AND id = ? AND deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM wiki_pages
    WHERE knowledge_base_id = ? AND folder_id = ? AND deleted_at IS NULL
  )
  AND NOT EXISTS (
    SELECT 1 FROM wiki_folders AS child
    WHERE child.knowledge_base_id = ? AND child.parent_id = ? AND child.deleted_at IS NULL
  )`, time.Now().UTC(), kbID, id, kbID, id, kbID, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := r.db.WithContext(ctx).Model(&types.WikiFolder{}).
			Where("knowledge_base_id = ? AND id = ?", kbID, id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return ErrWikiFolderNotFound
		}
		return ErrWikiFolderNotEmpty
	}
	return nil
}

func (r *wikiPageRepository) CountPagesInFolder(ctx context.Context, kbID string, folderID string) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND folder_id = ? AND status <> ?",
			kbID, folderID, types.WikiPageStatusArchived).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *wikiPageRepository) CountPagesByFolder(
	ctx context.Context, kbID string, pageTypes []string,
) (map[string]int64, error) {
	type folderCount struct {
		FolderID string
		Cnt      int64
	}
	var rows []folderCount
	q := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("folder_id, COUNT(*) as cnt").
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived)
	if len(pageTypes) > 0 {
		q = q.Where("page_type IN ?", pageTypes)
	}
	if err := q.Group("folder_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, row := range rows {
		out[row.FolderID] = row.Cnt
	}
	return out, nil
}

func (r *wikiPageRepository) ListPagesByFolderIDs(
	ctx context.Context, kbID string, folderIDs []string,
) ([]*types.WikiPage, error) {
	if len(folderIDs) == 0 {
		return nil, nil
	}
	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND folder_id IN ?", kbID, folderIDs).
		Find(&pages).Error; err != nil {
		return nil, err
	}
	return pages, nil
}

// ListSummariesByKnowledgeIDs returns summary-page content keyed by the
// knowledge id that authored it. The page_type filter is applied first
// (only summary pages have content suitable for retract framing); within
// that subset we look at source_refs for either the bare knowledge id
// or the "knowledgeID|title" legacy form.
//
// Empty kids returns nil, nil. A knowledge id with no surviving summary
// page is silently absent from the result map.
//
// Used by reduceSlugUpdates' retract branch so it can frame "what did
// the now-departed sibling document contribute?" for the WikiPageModify
// LLM call without needing to keep the whole batchCtx.SummaryContent
// map in memory ahead of time.
func (r *wikiPageRepository) ListSummariesByKnowledgeIDs(
	ctx context.Context,
	kbID string,
	kids []string,
) (map[string]string, error) {
	predicate, args, err := r.wikiSourceRefsMatchPredicate(kids)
	if err != nil {
		return nil, err
	}
	if predicate == "" {
		return nil, nil
	}

	type row struct {
		Content    string            `gorm:"column:content"`
		SourceRefs types.StringArray `gorm:"column:source_refs"`
	}

	var rows []row
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("content", "source_refs").
		Where("knowledge_base_id = ? AND page_type = ? AND status <> ?",
			kbID, types.WikiPageTypeSummary, types.WikiPageStatusArchived).
		Where(predicate, args...).
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	// Map each row's content to every kid in its source_refs (a single
	// summary may carry multiple sources after a previous merge / re-
	// ingest). Caller looks up by kid, so duplicates resolve to the
	// same content string.
	kidSet := make(map[string]struct{}, len(kids))
	for _, kid := range kids {
		if kid = strings.TrimSpace(kid); kid != "" {
			kidSet[kid] = struct{}{}
		}
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		for _, ref := range r.SourceRefs {
			refKID := types.WikiSourceKnowledgeID(ref)
			if _, want := kidSet[refKID]; !want {
				continue
			}
			if _, exists := out[refKID]; !exists {
				out[refKID] = r.Content
			}
		}
	}
	return out, nil
}

// ExistsSlugs reports which of the given slugs are live (non-archived,
// non-deleted) in the KB. Used by cleanDeadLinks to validate out-link
// targets without loading the referenced pages' content. Slugs not
// present in the KB at all map to false; archived slugs also map to
// false so dead-link cleanup treats them as gone.
//
// Empty input returns nil, nil so callers can branch cheaply.
func (r *wikiPageRepository) ExistsSlugs(
	ctx context.Context,
	kbID string,
	slugs []string,
) (map[string]bool, error) {
	if len(slugs) == 0 {
		return nil, nil
	}
	var live []string
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND slug IN ? AND status <> ?",
			kbID, slugs, types.WikiPageStatusArchived).
		Pluck("slug", &live).Error; err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(slugs))
	for _, s := range slugs {
		out[s] = false
	}
	for _, s := range live {
		out[s] = true
	}
	return out, nil
}

// ListAllSlugs returns every non-archived page slug in the KB. Used by
// the lint pipeline to compute the "live slug set" for broken-link
// detection without paying for ListAll's full row materialization.
func (r *wikiPageRepository) ListAllSlugs(
	ctx context.Context,
	kbID string,
) ([]string, error) {
	var slugs []string
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived).
		Pluck("slug", &slugs).Error; err != nil {
		return nil, err
	}
	return slugs, nil
}

// ListPagesCursor returns up to `limit` pages for the KB ordered by
// (knowledge_base_id, id) ascending, paginated by an opaque numeric
// cursor. The cursor is the stringified id of the last row from the
// previous page; "" starts from the beginning. Empty nextCursor =
// end-of-stream.
//
// Used by lint to walk the entire KB without ever holding the full
// page set in memory. `limit` is clamped to [1, 500].
func (r *wikiPageRepository) ListPagesCursor(
	ctx context.Context,
	kbID string,
	cursor string,
	limit int,
) ([]*types.WikiPage, string, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived).
		Order("id ASC").
		Limit(limit)
	if cursor != "" {
		q = q.Where("id > ?", cursor)
	}
	var pages []*types.WikiPage
	if err := q.Find(&pages).Error; err != nil {
		return nil, "", err
	}
	nextCursor := ""
	if len(pages) == limit {
		nextCursor = pages[len(pages)-1].ID
	}
	return pages, nextCursor, nil
}

// ListByTypeRecent returns up to `limit` summary-typed pages ordered
// by updated_at DESC, projected to slug/title/summary. Used by the
// rebuildIndexPage first-time generation path — historically that
// loaded EVERY summary page and concatenated them into the prompt,
// which broke the LLM context window once a KB grew past a few
// thousand documents. The recent-N projection caps the prompt size
// at the cost of intro framing for very old documents (which are
// unlikely to be the most-relevant index introductions anyway).
//
// `limit` is clamped to [1, 1000]; 0 falls back to 200.
func (r *wikiPageRepository) ListByTypeRecent(
	ctx context.Context,
	kbID string,
	pageType string,
	limit int,
) ([]types.WikiIndexEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	var entries []types.WikiIndexEntry
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("slug", "title", "summary").
		Where("knowledge_base_id = ? AND page_type = ? AND status <> ?",
			kbID, pageType, types.WikiPageStatusArchived).
		Order("updated_at DESC").
		Limit(limit).
		Scan(&entries).Error; err != nil {
		return nil, err
	}
	return entries, nil
}

// FindSimilarPages returns the top-k entity/concept pages whose lowercase
// title is most similar to the given query. PostgreSQL uses pg_trgm backed by
// idx_wiki_pages_title_trgm (GIN gin_trgm_ops, migration 000041). SQLite does
// not implement pg_trgm, so Lite loads the filtered title projection and ranks
// it with a compatible padded-trigram Jaccard fallback in Go.
//
// types is an optional page_type allow-list; empty means entity+concept.
// limit is clamped to [1, 50].
func (r *wikiPageRepository) FindSimilarPages(
	ctx context.Context,
	kbID string,
	query string,
	pageTypes []string,
	limit int,
) ([]*types.WikiPageLite, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if len(pageTypes) == 0 {
		pageTypes = []string{types.WikiPageTypeEntity, types.WikiPageTypeConcept}
	}

	q := strings.ToLower(strings.TrimSpace(query))
	if dialect.IsSQLite(r.db) {
		return r.findSimilarPagesSQLite(ctx, kbID, q, pageTypes, limit)
	}

	var rows []types.WikiPageLite
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("slug, title, page_type, status, aliases, out_links, similarity(lower(title), ?) AS sim", q).
		Where("knowledge_base_id = ? AND page_type IN ? AND status <> ? AND lower(title) % ?",
			kbID, pageTypes, types.WikiPageStatusArchived, q).
		Order("sim DESC").
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	return wikiPageLitePointers(rows), nil
}

// findSimilarPagesSQLite is the Lite equivalent of the PostgreSQL pg_trgm
// query above. SQLite has no pg_trgm extension or compatible similarity
// operator, so it fetches only the dedup projection and ranks padded rune
// trigrams in-process. The corpus is already scoped to one knowledge base and
// the entity/concept page types before any rows enter Go.
func (r *wikiPageRepository) findSimilarPagesSQLite(
	ctx context.Context,
	kbID, query string,
	pageTypes []string,
	limit int,
) ([]*types.WikiPageLite, error) {
	var rows []types.WikiPageLite
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("slug, title, page_type, status, aliases, out_links").
		Where("knowledge_base_id = ? AND page_type IN ? AND status <> ?",
			kbID, pageTypes, types.WikiPageStatusArchived).
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	queryGrams := wikiTitleTrigrams(query)
	scored := make([]scoredWikiPageLite, 0, len(rows))
	for _, row := range rows {
		score := wikiTrigramJaccard(queryGrams, wikiTitleTrigrams(row.Title))
		if score >= wikiSQLiteTrigramScoreFloor {
			scored = append(scored, scoredWikiPageLite{page: row, score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].page.Slug < scored[j].page.Slug
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}

	out := make([]*types.WikiPageLite, len(scored))
	for i := range scored {
		page := scored[i].page
		out[i] = &page
	}
	return out, nil
}

// wikiSQLiteTrigramScoreFloor uses pg_trgm's default similarity threshold.
// It keeps a coincidental shared trigram from entering the dedup prompt on Lite.
// PostgreSQL deployments may still configure pg_trgm with a different threshold.
const wikiSQLiteTrigramScoreFloor = 0.3

type scoredWikiPageLite struct {
	page  types.WikiPageLite
	score float64
}

func wikiPageLitePointers(rows []types.WikiPageLite) []*types.WikiPageLite {
	out := make([]*types.WikiPageLite, len(rows))
	for i := range rows {
		row := rows[i]
		out[i] = &row
	}
	return out
}

// wikiTitleTrigrams follows pg_trgm's word boundaries: non-alphanumeric
// characters separate words, and each word receives two leading spaces and
// one trailing space before its rune trigrams are added to the shared set.
func wikiTitleTrigrams(value string) map[string]struct{} {
	words := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	if len(words) == 0 {
		return nil
	}
	grams := make(map[string]struct{})
	for _, word := range words {
		runes := append([]rune{' ', ' '}, []rune(word)...)
		runes = append(runes, ' ')
		for i := 0; i+3 <= len(runes); i++ {
			grams[string(runes[i:i+3])] = struct{}{}
		}
	}
	return grams
}

func wikiTrigramJaccard(left, right map[string]struct{}) float64 {
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	if len(left) > len(right) {
		left, right = right, left
	}
	intersection := 0
	for gram := range left {
		if _, ok := right[gram]; ok {
			intersection++
		}
	}
	if intersection == 0 {
		return 0
	}
	return float64(intersection) / float64(len(left)+len(right)-intersection)
}

func wikiNormalizedTitleSQL(db *gorm.DB) string {
	if dialect.IsSQLite(db) {
		// SQLite has no POSIX [[:space:]]. Strip the common separators that
		// model formatting drift actually produces; callers still re-check
		// with the Go identity fold so extras cannot leak through.
		return "lower(replace(replace(replace(replace(replace(replace(title, ' ', ''), char(9), ''), char(10), ''), char(13), ''), char(160), ''), char(12288), ''))"
	}
	return "regexp_replace(lower(title), '[[:space:]]+', '', 'g')"
}

const (
	wikiNormalizedTitleQueryChunk = 100
	wikiNormalizedTitleRowCap     = 500
)

func wikiNormalizedTitleLookupLimit(n int) int {
	if n <= 0 {
		return 0
	}
	limit := n * 8
	if limit < 50 {
		limit = 50
	}
	if limit > wikiNormalizedTitleRowCap {
		limit = wikiNormalizedTitleRowCap
	}
	return limit
}

func uniqNormalizedTitleIdentities(identities []string) []string {
	if len(identities) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(identities))
	out := make([]string, 0, len(identities))
	for _, identity := range identities {
		identity = strings.TrimSpace(identity)
		if identity == "" {
			continue
		}
		if _, ok := seen[identity]; ok {
			continue
		}
		seen[identity] = struct{}{}
		out = append(out, identity)
	}
	return out
}

// FindPagesByNormalizedTitle returns non-archived pages of pageType whose
// whitespace-stripped, lowercased title equals identity.
func (r *wikiPageRepository) FindPagesByNormalizedTitle(
	ctx context.Context,
	kbID, pageType, identity string,
) ([]*types.WikiPageLite, error) {
	return r.FindPagesByNormalizedTitles(ctx, kbID, pageType, []string{identity})
}

// FindPagesByNormalizedTitles returns non-archived pages of pageType whose
// whitespace-stripped, lowercased title is in identities.
func (r *wikiPageRepository) FindPagesByNormalizedTitles(
	ctx context.Context,
	kbID, pageType string,
	identities []string,
) ([]*types.WikiPageLite, error) {
	identities = uniqNormalizedTitleIdentities(identities)
	if kbID == "" || pageType == "" || len(identities) == 0 {
		return nil, nil
	}

	normSQL := wikiNormalizedTitleSQL(r.db)
	out := make([]*types.WikiPageLite, 0, len(identities))
	for start := 0; start < len(identities); start += wikiNormalizedTitleQueryChunk {
		end := start + wikiNormalizedTitleQueryChunk
		if end > len(identities) {
			end = len(identities)
		}
		chunk := identities[start:end]
		var rows []types.WikiPageLite
		if err := r.db.WithContext(ctx).
			Model(&types.WikiPage{}).
			Select("slug, title, page_type, status, aliases, out_links").
			Where("knowledge_base_id = ? AND page_type = ? AND status <> ? AND "+normSQL+" IN ?",
				kbID, pageType, types.WikiPageStatusArchived, chunk).
			Order("slug ASC").
			Limit(wikiNormalizedTitleLookupLimit(len(chunk))).
			Scan(&rows).Error; err != nil {
			return nil, err
		}
		for i := range rows {
			row := rows[i]
			out = append(out, &row)
		}
	}
	return out, nil
}

// ListAll retrieves all non-archived wiki pages in a knowledge base.
func (r *wikiPageRepository) ListAll(ctx context.Context, kbID string) ([]*types.WikiPage, error) {
	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived).
		Order("page_type ASC, title ASC").
		Find(&pages).Error; err != nil {
		return nil, err
	}
	return pages, nil
}

// ListRecentForSuggestions returns recent user-visible wiki pages across the given
// knowledge bases, used as a fallback source for agent suggested questions when
// the KB has no FAQ entries or AI-generated document questions (typical for
// Wiki-only KBs). Excludes the index page and archived pages.
func (r *wikiPageRepository) ListRecentForSuggestions(
	ctx context.Context,
	tenantID uint64,
	kbIDs []string,
	limit int,
) ([]*types.WikiPage, error) {
	if len(kbIDs) == 0 || limit <= 0 {
		return nil, nil
	}
	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Where("knowledge_base_id IN ?", kbIDs).
		Where("page_type <> ?", types.WikiPageTypeIndex).
		Where("status = ?", types.WikiPageStatusPublished).
		Where("title <> ''").
		Order("updated_at DESC").
		Limit(limit).
		Find(&pages).Error; err != nil {
		return nil, err
	}
	return pages, nil
}

type wikiSourceRemovalKey struct{}

// WithWikiSourceRemoval scopes link preservation to last-source cleanup.
// Explicit page deletes and renames keep their normal behavior.
func WithWikiSourceRemoval(ctx context.Context, page *types.WikiPage) context.Context {
	return context.WithValue(types.WithWikiPageWriteSnapshot(ctx, page), wikiSourceRemovalKey{}, true)
}

// Delete soft-deletes a wiki page by knowledge base ID and slug
func (r *wikiPageRepository) Delete(ctx context.Context, kbID string, slug string) error {
	remove := func(tx *gorm.DB) error {
		result := tx.Where("knowledge_base_id = ? AND slug = ?", kbID, slug).Delete(&types.WikiPage{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrWikiPageNotFound
		}
		return nil
	}
	db := r.db.WithContext(ctx)
	if snapshot, guarded := types.WikiPageWriteSnapshotFromContext(ctx); guarded {
		if snapshot.KnowledgeBaseID != kbID || snapshot.Slug != slug {
			return ErrWikiPageConflict
		}
		return db.Transaction(func(tx *gorm.DB) error {
			if err := checkWikiPageWriteSnapshot(tx, snapshot); err != nil {
				return err
			}
			if ctx.Value(wikiSourceRemovalKey{}) != true {
				return remove(tx)
			}
			// The snapshot check locks the row but deliberately ignores inbound
			// links. Use the current links, including changes made since listing.
			var live types.WikiPage
			if err := tx.Select("in_links").Where("id = ?", snapshot.ID).Take(&live).Error; err != nil {
				return err
			}
			if err := remove(tx); err != nil {
				return err
			}
			if len(live.InLinks) == 0 {
				return nil
			}
			// A new ID keeps old revisions, contributions and synced chunks
			// unreachable. Insert in this transaction so the slug never goes dark.
			return tx.Create(&types.WikiPage{
				ID: uuid.NewString(), TenantID: snapshot.TenantID, KnowledgeBaseID: kbID,
				Slug: slug, Title: slug, PageType: snapshot.PageType, Status: snapshot.Status,
				WikiPath: snapshot.PageType + "/" + slug, InLinks: live.InLinks,
				Content: "The source for this page is no longer available in this knowledge base.",
			}).Error
		})
	}
	return remove(db)
}

// DeleteByID soft-deletes a wiki page by ID
func (r *wikiPageRepository) DeleteByID(ctx context.Context, id string) error {
	result := r.db.WithContext(ctx).
		Where("id = ?", id).
		Delete(&types.WikiPage{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrWikiPageNotFound
	}
	return nil
}

// deleteByTenantAndKnowledgeBase deletes model rows for one tenant+KB.
// The empty-kbID guard prevents a missing predicate from matching every row.
func (r *wikiPageRepository) deleteByTenantAndKnowledgeBase(
	ctx context.Context, tenantID uint64, kbID string, model any,
) error {
	if kbID == "" {
		return nil
	}
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Delete(model).Error
}

// DeleteByKnowledgeBaseID soft-deletes all wiki pages in a knowledge base.
// GORM's Delete on a model with DeletedAt sets deleted_at and subsequent
// queries auto-filter deleted_at IS NULL, so this is a one-shot UPDATE.
func (r *wikiPageRepository) DeleteByKnowledgeBaseID(
	ctx context.Context, tenantID uint64, kbID string,
) error {
	return r.deleteByTenantAndKnowledgeBase(ctx, tenantID, kbID, &types.WikiPage{})
}

// DeleteFoldersByKnowledgeBaseID soft-deletes all wiki folders in a knowledge
// base, bypassing the emptiness guard that DeleteFolder enforces. The whole
// KB is being torn down, so non-empty folders must go.
func (r *wikiPageRepository) DeleteFoldersByKnowledgeBaseID(
	ctx context.Context, tenantID uint64, kbID string,
) error {
	return r.deleteByTenantAndKnowledgeBase(ctx, tenantID, kbID, &types.WikiFolder{})
}

// DeleteRevisionsByKnowledgeBaseID hard-deletes all wiki page revisions in a
// knowledge base. wiki_page_revisions has no deleted_at column — it stores
// immutable snapshots, not soft-deletable rows — so GORM's Delete falls back
// to a physical DELETE, same as DeleteRevisionsByPage but scoped to the KB
// via the indexed knowledge_base_id column.
func (r *wikiPageRepository) DeleteRevisionsByKnowledgeBaseID(
	ctx context.Context, tenantID uint64, kbID string,
) error {
	return r.deleteByTenantAndKnowledgeBase(ctx, tenantID, kbID, &types.WikiPageRevision{})
}

// DeleteIssuesByKnowledgeBaseID soft-deletes all wiki page issues in a
// knowledge base. Issues carry DeletedAt, so GORM sets deleted_at and
// subsequent queries auto-filter them out.
func (r *wikiPageRepository) DeleteIssuesByKnowledgeBaseID(
	ctx context.Context, tenantID uint64, kbID string,
) error {
	return r.deleteByTenantAndKnowledgeBase(ctx, tenantID, kbID, &types.WikiPageIssue{})
}

// escapeLikePattern escapes LIKE / ILIKE metacharacters so the returned string
// can be safely concatenated with % wildcards without unintended matches.
// It is a thin alias for escapeLikeKeyword, which owns the (order-sensitive)
// escaping rules; both must stay paired with an explicit ESCAPE clause.
func escapeLikePattern(s string) string {
	return escapeLikeKeyword(s)
}

// Search performs full-text search on wiki pages within a knowledge base.
// PostgreSQL interprets the query as a case-insensitive POSIX regex (~*);
// SQLite / Lite matches a literal substring with LIKE (wildcards escaped).
//
// Results are ranked by where the query hit, highest-relevance first:
//
//	title    hit → rank 4 (most obvious intent: user typed what the page is called)
//	slug     hit → rank 3 (url-like identifiers, direct jump)
//	summary  hit → rank 2 (short authored abstract)
//	content  hit → rank 1 (body mention — often surfaces unrelated pages whose
//	                       prose merely mentions the query as trivia)
//
// Without this ranking, a user searching for "王新" on a 4万-page wiki will
// see pages like "华为" or "Index" ahead of the actual 王新 page just
// because they mention 王新 in their body and were updated more recently.
// updated_at stays as the tiebreaker so same-rank ties stay deterministic.
func (r *wikiPageRepository) Search(
	ctx context.Context, kbID string, query string, limit int,
) ([]*types.WikiPage, error) {
	return r.SearchAcross(ctx, []string{kbID}, query, limit)
}

// SearchLiteral preserves literal text across PostgreSQL regex and SQLite LIKE.
func (r *wikiPageRepository) SearchLiteral(
	ctx context.Context, kbID, query string, limit int,
) ([]*types.WikiPage, error) {
	if !dialect.IsSQLite(r.db) {
		query = regexp.QuoteMeta(query)
	}
	return r.Search(ctx, kbID, query, limit)
}

func wikiSearchPredicate(column, op string, withEscape bool) string {
	if withEscape {
		return column + " " + op + " ? ESCAPE ?"
	}
	return column + " " + op + " ?"
}

func wikiSearchMatchArgs(pattern, escape string, withEscape bool, copies int) []interface{} {
	n := copies
	if withEscape {
		n *= 2
	}
	args := make([]interface{}, 0, n)
	for i := 0; i < copies; i++ {
		args = append(args, pattern)
		if withEscape {
			args = append(args, escape)
		}
	}
	return args
}

func (r *wikiPageRepository) wikiSearchMatchOp() (op string, withEscape bool) {
	// SQLite / Lite (desktop single-binary) has no POSIX ~*; LIKE matches
	// a literal substring. Postgres production keeps ~*.
	if dialect.IsSQLite(r.db) {
		return "LIKE", true
	}
	return "~*", false
}

// SearchAcross searches wiki pages in the given knowledge bases with the
// same field-priority rank as the single-KB Search path, then truncates
// to a global top-N. SQLite / Lite uses LIKE with an explicit ESCAPE;
// Postgres uses POSIX ~*.
func (r *wikiPageRepository) SearchAcross(
	ctx context.Context, kbIDs []string, query string, limit int,
) ([]*types.WikiPage, error) {
	if len(kbIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	op, withEscape := r.wikiSearchMatchOp()
	pattern := query
	if withEscape {
		pattern = "%" + escapeLikePattern(query) + "%"
	}
	pred := func(column string) string {
		return wikiSearchPredicate(column, op, withEscape)
	}
	rankExpr := "CASE " +
		"WHEN " + pred("title") + " THEN 4 " +
		"WHEN " + pred("slug") + " THEN 3 " +
		"WHEN " + pred("summary") + " THEN 2 " +
		"WHEN " + pred("content") + " THEN 1 " +
		"ELSE 0 END AS match_rank"
	matchClause := "(" + pred("title") + " OR " + pred("content") +
		" OR " + pred("summary") + " OR " + pred("slug") + ")"
	matchArgs := wikiSearchMatchArgs(pattern, likeEscapeChar, withEscape, 4)
	whereArgs := make([]interface{}, 0, 1+len(matchArgs))
	whereArgs = append(whereArgs, kbIDs)
	whereArgs = append(whereArgs, matchArgs...)

	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).
		Select("*, "+rankExpr, matchArgs...).
		Where("knowledge_base_id IN ? AND "+matchClause, whereArgs...).
		Where("status != ?", "archived").
		Order("match_rank DESC, updated_at DESC").
		Limit(limit).
		Find(&pages).Error; err != nil {
		return nil, err
	}
	return pages, nil
}

// CountByType returns page counts grouped by type for a knowledge base
func (r *wikiPageRepository) CountByType(ctx context.Context, kbID string) (map[string]int64, error) {
	type result struct {
		PageType string
		Count    int64
	}
	var results []result
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Select("page_type, count(*) as count").
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived).
		Group("page_type").
		Scan(&results).Error; err != nil {
		return nil, err
	}

	counts := make(map[string]int64)
	for _, r := range results {
		counts[r.PageType] = r.Count
	}
	return counts, nil
}

// CountOrphans returns the number of pages with no inbound links
func (r *wikiPageRepository) CountOrphans(ctx context.Context, kbID string) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived).
		Where(r.wikiEmptyInLinksPredicate()).
		// Exclude the index page because it is naturally a root page.
		Where("page_type <> ?", types.WikiPageTypeIndex).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *wikiPageRepository) CreateIssue(ctx context.Context, issue *types.WikiPageIssue) error {
	return r.db.WithContext(ctx).Create(issue).Error
}

func (r *wikiPageRepository) ListIssues(ctx context.Context, kbID string, slug string, status string) ([]*types.WikiPageIssue, error) {
	query := r.db.WithContext(ctx).Where("knowledge_base_id = ?", kbID)
	if slug != "" {
		query = query.Where("slug = ?", slug)
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}

	var issues []*types.WikiPageIssue
	if err := query.Order("created_at DESC").Find(&issues).Error; err != nil {
		return nil, err
	}
	return issues, nil
}

func (r *wikiPageRepository) UpdateIssueStatus(ctx context.Context, kbID string, issueID string, status string) error {
	// Scoped to the knowledge base the caller was authorized for: issue IDs are
	// listed to readers, so an ID alone must not reach another KB's issue.
	result := r.db.WithContext(ctx).Model(&types.WikiPageIssue{}).
		Where("id = ? AND knowledge_base_id = ?", issueID, kbID).
		Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrWikiIssueNotFound
	}
	return nil
}
