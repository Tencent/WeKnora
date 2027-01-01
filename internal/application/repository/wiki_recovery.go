package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Tencent/WeKnora/internal/database/dialect"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// WikiRecoveryRepository reads document results and atomically restores failed
// Wiki operations without modifying source chunks, indexes, or Wiki pages.
type WikiRecoveryRepository interface {
	ListDocuments(context.Context, uint64, string, string, int, int) (*types.WikiDocumentList, error)
	RetryDocuments(context.Context, uint64, string, []string) (int, error)
}

// ErrWikiRecoveryNotReady reports missing or unfinished source artifacts.
var ErrWikiRecoveryNotReady = errors.New("source document is not ready for Wiki recovery")

type wikiRecoveryRepository struct{ db *gorm.DB }

// NewWikiRecoveryRepository constructs the durable Wiki recovery repository.
func NewWikiRecoveryRepository(db *gorm.DB) WikiRecoveryRepository {
	return &wikiRecoveryRepository{db: db}
}

// The archive also contains KB-level asynq failures and retracts. Only a
// current document's ingest operation can be restored through this API.
func wikiRecoveryJSON(db *gorm.DB, field string) string {
	if dialect.IsPostgres(db) {
		return "(payload->>'" + field + "')"
	}
	return "json_extract(payload, '$." + field + "')"
}

func wikiDocumentQuery(db *gorm.DB, tenantID uint64, kbID string) *gorm.DB {
	attempt := "COALESCE(CAST(" + wikiRecoveryJSON(db, "attempt") + " AS INTEGER), 0)"
	return db.Table("knowledges AS k").
		Joins(`LEFT JOIN wiki_ingest_results AS w ON w.knowledge_id=k.id AND w.tenant_id=k.tenant_id
        AND w.knowledge_base_id=k.knowledge_base_id AND w.source_attempt >= COALESCE(
        (SELECT MAX(a.attempt) FROM knowledge_processing_spans AS a WHERE a.knowledge_id=k.id),0)`).
		Joins(`LEFT JOIN task_dead_letters AS d ON d.id = (
			SELECT MAX(d.id) FROM task_dead_letters AS d
			WHERE d.tenant_id = k.tenant_id AND d.scope_id = k.knowledge_base_id
			AND d.scope = ? AND d.task_type = ? AND d.related_id = k.id
			AND `+wikiRecoveryJSON(db, "op")+` = 'ingest'
			AND (d.id=w.dead_letter_id OR (w.knowledge_id IS NULL AND `+attempt+` >= COALESCE((SELECT MAX(a.attempt)
			FROM knowledge_processing_spans AS a WHERE a.knowledge_id = k.id), 0)))
		)`, types.TaskScopeKnowledgeBase, types.TypeWikiIngest).
		Joins(`LEFT JOIN knowledge_processing_spans AS s ON s.id = (
			SELECT MAX(w.id) FROM knowledge_processing_spans AS w
			WHERE w.knowledge_id = k.id AND w.name = 'postprocess.wiki'
			AND w.attempt = COALESCE((SELECT MAX(a.attempt)
			FROM knowledge_processing_spans AS a WHERE a.knowledge_id = k.id), 0)
		)`).
		Where("k.tenant_id = ? AND k.knowledge_base_id = ? AND k.deleted_at IS NULL", tenantID, kbID)
}

const wikiDocumentPending = `EXISTS (SELECT 1 FROM task_pending_ops AS p
	WHERE p.tenant_id = k.tenant_id AND p.scope_id = k.knowledge_base_id
	AND p.scope = 'knowledge_base' AND p.task_type = 'wiki:ingest'
	AND p.dedup_key = k.id AND p.op = 'ingest')`

const wikiDocumentStatus = `CASE WHEN ` + wikiDocumentPending + ` THEN
    CASE WHEN w.status='running' OR
        ((w.status IS NULL OR (w.status='pending' AND w.attempts=0)) AND s.status = 'running')
        THEN 'running' ELSE 'pending' END
 WHEN w.status IN ('completed','partial','failed','skipped') THEN w.status
	WHEN d.id IS NOT NULL THEN 'failed'
	WHEN s.status = 'done' THEN 'completed'
	WHEN s.status = 'running' THEN 'running'
	WHEN s.status = 'skipped' THEN 'skipped'
	ELSE 'not_started' END`

// ListDocuments returns one page of document-level Wiki results.
// Page documents first, then hydrate Wiki state for those ids only. The old
// single nested query ran three times and timed out on large spans tables.
func (r *wikiRecoveryRepository) ListDocuments(
	ctx context.Context, tenantID uint64, kbID, status string, page, pageSize int,
) (*types.WikiDocumentList, error) {
	result := &types.WikiDocumentList{Documents: []*types.WikiDocument{}}
	db := r.db.WithContext(ctx)

	// Status filters still use the original query; see listDocumentsByStatus.
	if status != "" {
		return r.listDocumentsByStatus(ctx, tenantID, kbID, status, page, pageSize)
	}

	type docRow struct {
		ID          string
		Title       string
		ParseStatus string
	}
	var docs []docRow
	if err := db.Table("knowledges").
		Select("id, title, parse_status").
		Where("tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", tenantID, kbID).
		Order("created_at DESC, id ASC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&docs).Error; err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return result, nil
	}

	ids := make([]string, 0, len(docs))
	for _, d := range docs {
		ids = append(ids, d.ID)
	}

	state, err := r.loadWikiState(db, tenantID, kbID, ids)
	if err != nil {
		return nil, err
	}

	for _, d := range docs {
		st := state[d.ID]
		doc := &types.WikiDocument{
			KnowledgeID: d.ID,
			Title:       d.Title,
			ParseStatus: d.ParseStatus,
			WikiStatus:  st.status,
			LastError:   st.lastError,
			FailCount:   st.failCount,
			ModelCalls:  st.modelCalls,
			Tokens:      st.tokens,
			PageRetries: st.pageRetries,
			PagesDone:   st.pagesDone,
			PagesTotal:  st.pagesTotal,
		}
		if !st.updatedAt.IsZero() {
			t := st.updatedAt
			doc.WikiUpdatedAt = &t
		}
		result.Documents = append(result.Documents, doc)
	}

	if err := db.Table("knowledges").
		Where("tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", tenantID, kbID).
		Count(&result.Total).Error; err != nil {
		return nil, err
	}
	if err := db.Raw(`
		SELECT count(*) FROM task_dead_letters d
		WHERE d.tenant_id = ? AND d.scope_id = ? AND d.task_type = ?
		  AND d.scope = ? AND d.related_id <> ''
		  AND NOT EXISTS (
			SELECT 1 FROM task_pending_ops p
			WHERE p.tenant_id = d.tenant_id AND p.scope_id = d.scope_id
			  AND p.task_type = d.task_type AND p.dedup_key = d.related_id
		  )`, tenantID, kbID, types.TypeWikiIngest, types.TaskScopeKnowledgeBase).
		Scan(&result.FailedTotal).Error; err != nil {
		return nil, err
	}
	return result, nil
}

type wikiDocState struct {
	status      string
	lastError   string
	failCount   int
	modelCalls  int64
	tokens      int64
	pageRetries int
	pagesDone   int
	pagesTotal  int
	updatedAt   time.Time
}

func (r *wikiRecoveryRepository) loadWikiState(
	db *gorm.DB, tenantID uint64, kbID string, ids []string,
) (map[string]*wikiDocState, error) {
	out := make(map[string]*wikiDocState, len(ids))
	for _, id := range ids {
		out[id] = &wikiDocState{status: "not_started"}
	}

	type attRow struct {
		KnowledgeID string
		MaxAttempt  int
	}
	var atts []attRow
	if err := db.Table("knowledge_processing_spans").
		Select("knowledge_id, MAX(attempt) AS max_attempt").
		Where("knowledge_id IN ?", ids).
		Group("knowledge_id").Scan(&atts).Error; err != nil {
		return nil, err
	}
	maxAtt := make(map[string]int, len(atts))
	for _, a := range atts {
		maxAtt[a.KnowledgeID] = a.MaxAttempt
	}

	type resRow struct {
		KnowledgeID   string
		Status        string
		LastError     string
		Attempts      int
		ModelCalls    int64
		ReportedCalls int64
		Tokens        int64
		PageRetries   int
		PagesDone     int
		PagesTotal    int
		PendingOpID   string
		SourceAttempt int
		UpdatedAt     time.Time
	}
	var results []resRow
	if err := db.Table("wiki_ingest_results").
		Select("knowledge_id, status, last_error, attempts, model_calls, reported_calls, tokens, page_retries, pages_done, pages_total, pending_op_id, source_attempt, updated_at").
		Where("tenant_id = ? AND knowledge_base_id = ? AND knowledge_id IN ?", tenantID, kbID, ids).
		Scan(&results).Error; err != nil {
		return nil, err
	}
	resByDoc := make(map[string]*resRow, len(results))
	for i := range results {
		rr := &results[i]
		if rr.SourceAttempt < maxAtt[rr.KnowledgeID] {
			continue
		}
		if prev, ok := resByDoc[rr.KnowledgeID]; !ok || rr.UpdatedAt.After(prev.UpdatedAt) {
			resByDoc[rr.KnowledgeID] = rr
		}
	}

	type dlRow struct {
		RelatedID string
		FailCount int
		LastError string
	}
	var dls []dlRow
	if err := db.Table("task_dead_letters").
		Select("related_id, fail_count, last_error").
		Where("tenant_id = ? AND scope_id = ? AND task_type = ? AND scope = ? AND related_id IN ?",
			tenantID, kbID, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, ids).
		Scan(&dls).Error; err != nil {
		return nil, err
	}
	dlByDoc := make(map[string]*dlRow, len(dls))
	for i := range dls {
		dlByDoc[dls[i].RelatedID] = &dls[i]
	}

	var pendingIDs []string
	if err := db.Table("task_pending_ops").
		Select("dedup_key").
		Where("tenant_id = ? AND scope_id = ? AND task_type = ? AND scope = ? AND op = ? AND dedup_key IN ?",
			tenantID, kbID, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, "ingest", ids).
		Scan(&pendingIDs).Error; err != nil {
		return nil, err
	}
	pending := make(map[string]bool, len(pendingIDs))
	for _, id := range pendingIDs {
		pending[id] = true
	}

	type spanRow struct {
		KnowledgeID string
		Status      string
		Attempt     int
	}
	var spans []spanRow
	if err := db.Table("knowledge_processing_spans").
		Select("knowledge_id, status, attempt").
		Where("knowledge_id IN ? AND name = ?", ids, "postprocess.wiki").
		Order("attempt DESC, id DESC").Scan(&spans).Error; err != nil {
		return nil, err
	}
	spanStatus := make(map[string]string, len(spans))
	for _, sp := range spans {
		if _, ok := spanStatus[sp.KnowledgeID]; ok {
			continue
		}
		spanStatus[sp.KnowledgeID] = sp.Status
	}

	for _, id := range ids {
		st := out[id]
		w := resByDoc[id]
		dl := dlByDoc[id]
		isPending := pending[id]
		sStatus := spanStatus[id]

		switch {
		case isPending:
			running := (w != nil && w.Status == "running") ||
				((w == nil || (w.Status == "pending" && w.Attempts == 0)) && sStatus == "running")
			if running {
				st.status = "running"
			} else {
				st.status = "pending"
			}
		case w != nil && (w.Status == "completed" || w.Status == "partial" || w.Status == "failed" || w.Status == "skipped"):
			st.status = w.Status
		case dl != nil:
			st.status = "failed"
		case sStatus == "done":
			st.status = "completed"
		case sStatus == "running":
			st.status = "running"
		case sStatus == "skipped":
			st.status = "skipped"
		default:
			st.status = "not_started"
		}

		if w != nil && w.LastError != "" {
			st.lastError = w.LastError
		} else if dl != nil {
			st.lastError = "Previous Wiki build failed. Check the model settings and server logs"
		}

		if w != nil {
			st.failCount = w.Attempts
			st.modelCalls = w.ModelCalls
			st.tokens = w.Tokens
			st.pageRetries = w.PageRetries
			st.pagesDone = w.PagesDone
			st.pagesTotal = w.PagesTotal
			st.updatedAt = w.UpdatedAt
		} else if dl != nil {
			st.failCount = dl.FailCount
		}
	}
	return out, nil
}

func (r *wikiRecoveryRepository) listDocumentsByStatus(
	ctx context.Context, tenantID uint64, kbID, status string, page, pageSize int,
) (*types.WikiDocumentList, error) {
	result := &types.WikiDocumentList{Documents: []*types.WikiDocument{}}
	query := func() *gorm.DB { return wikiDocumentQuery(r.db.WithContext(ctx), tenantID, kbID) }
	if err := query().Where("d.id IS NOT NULL AND NOT " + wikiDocumentPending).
		Count(&result.FailedTotal).Error; err != nil {
		return nil, err
	}
	filtered := func() *gorm.DB {
		return query().Where("(" + wikiDocumentStatus + ") = ?", status)
	}
	if err := filtered().Count(&result.Total).Error; err != nil {
		return nil, err
	}
	err := filtered().Select(`k.id AS knowledge_id, k.title, k.parse_status,
		` + wikiDocumentStatus + ` AS wiki_status,
		CASE WHEN w.knowledge_id IS NOT NULL THEN w.last_error
        WHEN d.id IS NOT NULL THEN 'Previous Wiki build failed. Check the model settings and server logs'
        ELSE '' END AS last_error,
        COALESCE(w.attempts,d.fail_count,0) AS fail_count, w.updated_at AS wiki_updated_at,
        COALESCE(w.model_calls,0) AS model_calls, COALESCE(w.reported_calls,0) AS reported_calls,
        COALESCE(w.tokens,0) AS tokens,
        COALESCE(w.page_retries,0) AS page_retries,
        COALESCE(w.pages_done,0) AS pages_done,
        COALESCE(w.pages_total,0) AS pages_total`).
		Order("k.created_at DESC, k.id ASC").Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&result.Documents).Error
	return result, err
}

func (r *wikiRecoveryRepository) RetryDocuments(
	ctx context.Context, tenantID uint64, kbID string, knowledgeIDs []string,
) (int, error) {
	// Consistent lock order also covers overlapping batch requests on Postgres.
	ids := append([]string(nil), knowledgeIDs...)
	sort.Strings(ids)
	requeued := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A write acquires the KB lock on both SQLite and Postgres and serializes
		// retries with deletion and other retry requests before reading state.
		locked := tx.Model(&types.KnowledgeBase{}).
			Where("tenant_id = ? AND id = ?", tenantID, kbID).
			UpdateColumn("updated_at", gorm.Expr("updated_at"))
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected == 0 {
			return errors.New("wiki knowledge base is unavailable")
		}
		active, err := tenantActiveWithinTx(tx, tenantID)
		if err != nil {
			return err
		}
		if !active {
			return errors.New("wiki workspace is unavailable")
		}
		for i, id := range ids {
			if i > 0 && id == ids[i-1] {
				continue
			}
			added, err := retryWikiDocument(tx, tenantID, kbID, id)
			if err != nil {
				return fmt.Errorf("retry Wiki for %s: %w", id, err)
			}
			if added {
				requeued++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return requeued, nil
}

func retryWikiDocument(tx *gorm.DB, tenantID uint64, kbID, id string) (bool, error) {
	// Lock the source row before checking its parse state and current attempt.
	locked := tx.Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", tenantID, kbID, id).
		UpdateColumn("updated_at", gorm.Expr("updated_at"))
	if locked.Error != nil {
		return false, locked.Error
	}
	if locked.RowsAffected == 0 {
		return false, ErrKnowledgeNotFound
	}
	var kn types.Knowledge
	if err := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Take(&kn).Error; err != nil {
		return false, err
	}
	if kn.ParseStatus != types.ParseStatusCompleted && kn.ParseStatus != types.ParseStatusFinalizing {
		return false, fmt.Errorf("%w: source ingestion must finish before retrying Wiki", ErrWikiRecoveryNotReady)
	}
	var pending int64
	if err := tx.Model(&types.TaskPendingOp{}).Where(
		"tenant_id = ? AND task_type = ? AND scope = ? AND scope_id = ? AND dedup_key = ?",
		tenantID, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, kbID, id,
	).Count(&pending).Error; err != nil {
		return false, err
	}
	if pending > 0 {
		return false, nil
	}
	var dl types.TaskDeadLetter
	err := wikiDocumentQuery(tx, tenantID, kbID).Where("k.id = ? AND d.id IS NOT NULL", id).
		Select("d.*").Take(&dl).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var op struct {
		Op          string `json:"op"`
		KnowledgeID string `json:"knowledge_id"`
		Attempt     int    `json:"attempt"`
	}
	if err := json.Unmarshal(dl.Payload, &op); err != nil {
		return false, err
	}
	if op.Op != "ingest" || op.KnowledgeID != id {
		return false, errors.New("invalid archived Wiki operation")
	}
	var chunks int64
	if err := tx.Model(&types.Chunk{}).Where(
		"tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ? AND chunk_type IN ? AND content <> ''",
		tenantID, kbID, id, []types.ChunkType{types.ChunkTypeText, types.ChunkTypeImageOCR},
	).Count(&chunks).Error; err != nil {
		return false, err
	}
	if chunks == 0 {
		return false, fmt.Errorf("%w: source text chunks are missing; rebuild the document first",
			ErrWikiRecoveryNotReady)
	}
	var unfinished int64
	if err := tx.Model(&types.Chunk{}).Where(
		"tenant_id = ? AND knowledge_id = ? AND index_status <> 'ready'", tenantID, id,
	).Count(&unfinished).Error; err != nil {
		return false, err
	}
	if unfinished > 0 {
		return false, fmt.Errorf("%w: source chunk indexes must finish before retrying Wiki", ErrWikiRecoveryNotReady)
	}
	// The stored payload retains its language and attempt. Existing pages are
	// reconciled by the ordinary ingest worker; source chunks are reused.
	row := &types.TaskPendingOp{
		TenantID: tenantID, TaskType: types.TypeWikiIngest, Scope: types.TaskScopeKnowledgeBase,
		ScopeID: kbID, Op: "ingest", DedupKey: id, Payload: dl.Payload,
	}
	if err := tx.Create(row).Error; err != nil {
		return false, err
	}
	if err := resumeWikiCheckpoint(tx, row, dl.ID, op.Attempt); err != nil {
		return false, err
	}
	if err := tx.Model(&kn).Updates(map[string]interface{}{
		"parse_status":           types.ParseStatusFinalizing,
		"pending_subtasks_count": gorm.Expr("pending_subtasks_count + 1"),
	}).Error; err != nil {
		return false, err
	}
	// Consume all historical failures of this document up to this snapshot,
	// atomically with enqueue. Repeated requests cannot restore them twice.
	if err := tx.Where("tenant_id = ? AND task_type = ? AND scope = ? AND scope_id = ? "+
		"AND related_id = ? AND id <= ? AND "+wikiRecoveryJSON(tx, "op")+" = 'ingest'",
		tenantID, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, kbID, id, dl.ID,
	).Delete(&types.TaskDeadLetter{}).Error; err != nil {
		return false, err
	}
	return true, nil
}
