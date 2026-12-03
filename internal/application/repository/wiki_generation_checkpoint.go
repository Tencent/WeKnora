package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var (
	// ErrWikiCheckpointUnavailable means the durable recovery store cannot be used.
	ErrWikiCheckpointUnavailable = errors.New("wiki generation checkpoint unavailable")
	// ErrWikiCheckpointBusy retains an in-flight, uncertain or exhausted generation.
	ErrWikiCheckpointBusy = errors.New(
		"wiki generation outcome is pending or unknown; original work retained",
	)
	// ErrWikiCheckpointConflict rejects mismatched inputs or checkpoint ownership.
	ErrWikiCheckpointConflict = errors.New("wiki generation checkpoint input or ownership conflict")
	// ErrWikiCheckpointAlreadyPersisted means the exact contribution is already committed.
	ErrWikiCheckpointAlreadyPersisted = errors.New(
		"wiki page contribution already persisted with matching postconditions",
	)
)

// WikiCheckpointInput binds a result to its complete source, page and model inputs.
type WikiCheckpointInput struct {
	TenantID               uint64
	KnowledgeBaseID        string
	DocumentIDs            []string
	SourceRevision         string
	SourceContentHash      string
	SourceSetFingerprint   string
	PageSlug               string
	PageID                 string
	PageRevision           int
	PageETag               string
	PageEditSource         string
	ModelID                string
	ModelConfigFingerprint string
	PromptVersion          string
	ContextHash            string
	RequestHash            string
	ApplicationKey         string
}

// WikiCheckpointResult is private generated text, never publication authority.
type WikiCheckpointResult struct {
	Content      string
	FinishReason string
}

type wikiCheckpointRow struct {
	CheckpointKey      string
	ApplicationKey     string
	TenantID           uint64
	KnowledgeBaseID    string
	PageSlug           string
	InputFingerprints  json.RawMessage
	State              string
	OwnerToken         string
	BatchToken         string
	ResultJSON         json.RawMessage `gorm:"column:result_json"`
	ResultSHA256       string          `gorm:"column:result_sha256"`
	PersistedPageID    string
	PersistedPageETag  string `gorm:"column:persisted_page_etag"`
	GenerationAttempts int
	UpdatedAt          time.Time
	LastErrorClass     string
}

// WikiCheckpointHandle carries private ownership of one durable page result.
type WikiCheckpointHandle struct {
	key, owner, batch, resultHash string
	input                         WikiCheckpointInput
	reused                        bool
}

type (
	wikiRecoverySessionKey     struct{}
	wikiRecoveryBatchKey       struct{}
	wikiRecoveryPostprocessKey struct{}
	wikiRecoverySession        struct {
		mu     sync.Mutex
		handle *WikiCheckpointHandle
	}
)

func randomWikiRecoveryToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// WithWikiRecoveryBatch gives one batch a private postprocessing identity.
func WithWikiRecoveryBatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, wikiRecoveryBatchKey{}, randomWikiRecoveryToken())
}

// WithWikiRecoverySession attaches one page-write recovery handle to the context.
func WithWikiRecoverySession(ctx context.Context) context.Context {
	return context.WithValue(ctx, wikiRecoverySessionKey{}, &wikiRecoverySession{})
}

// WithWikiRecoveryPostprocess marks the original guarded postprocessing phase.
func WithWikiRecoveryPostprocess(ctx context.Context) context.Context {
	return context.WithValue(ctx, wikiRecoveryPostprocessKey{}, true)
}

func privateWikiCheckpointDB(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{Logger: logger.Discard})
}

func wikiCheckpointSourceReady(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	input WikiCheckpointInput,
) bool {
	tenant, kb, digest, ok := WikiModelCheckpointScope(ctx)
	if !ok || tenant != input.TenantID || kb != input.KnowledgeBaseID {
		return false
	}
	revision, content, ok := WikiPhysicalSourceFingerprints(ctx, input.DocumentIDs)
	fullRevision, fullContent, fullOK := WikiPhysicalSourceFingerprints(ctx, nil)
	return ok && fullOK && len(input.SourceSetFingerprint) == 64 &&
		wikiDigest([]string{fullRevision, fullContent}) == input.SourceSetFingerprint &&
		revision == input.SourceRevision &&
		content == input.SourceContentHash &&
		WikiModelCheckpointReady(ctx, repo, kb, digest)
}

// BeginWikiCheckpoint is safe only with the original fresh source proof. It does
// not infer authority from a saved result or silently steal a generating row.
func BeginWikiCheckpoint(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	input WikiCheckpointInput,
) (*WikiCheckpointHandle, *WikiCheckpointResult, error) {
	r, ok := repo.(*wikiPageRepository)
	batch, _ := ctx.Value(wikiRecoveryBatchKey{}).(string)
	_, hasSession := ctx.Value(wikiRecoverySessionKey{}).(*wikiRecoverySession)
	if !ok || r.db.Name() != "postgres" || batch == "" || !hasSession || len(input.ApplicationKey) != 64 ||
		len(input.RequestHash) != 64 ||
		len(input.ModelConfigFingerprint) != 64 ||
		!wikiCheckpointSourceReady(ctx, repo, input) {
		return nil, nil, ErrWikiCheckpointConflict
	}
	key := wikiDigest(input)
	owner := randomWikiRecoveryToken()
	if owner == "" {
		return nil, nil, ErrWikiCheckpointUnavailable
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return nil, nil, ErrWikiCheckpointUnavailable
	}
	var row wikiCheckpointRow
	err = privateWikiCheckpointDB(r.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO wiki_generation_checkpoints(checkpoint_key,application_key,tenant_id,
knowledge_base_id,page_slug,input_fingerprints,state,owner_token,batch_token)
 VALUES(?,?,?,?,?,CAST(? AS jsonb),'pending',?,?) ON CONFLICT(checkpoint_key) DO NOTHING`,
			key, input.ApplicationKey, input.TenantID, input.KnowledgeBaseID,
			input.PageSlug, string(encoded), owner, batch).Error; err != nil {
			return ErrWikiCheckpointUnavailable
		}
		if err := tx.Table("wiki_generation_checkpoints").Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			"checkpoint_key=?",
			key,
		).Take(&row).Error; err != nil {
			return ErrWikiCheckpointUnavailable
		}
		if row.TenantID != input.TenantID || row.KnowledgeBaseID != input.KnowledgeBaseID ||
			row.ApplicationKey != input.ApplicationKey {
			return ErrWikiCheckpointConflict
		}
		switch row.State {
		case "generated", "persistence_pending":
			if err := tx.Table("wiki_generation_checkpoints").Where(
				"checkpoint_key=?",
				key,
			).Updates(map[string]any{
				"batch_token":    batch,
				"reuse_attempts": gorm.Expr("reuse_attempts+1"),
				"last_reused_at": gorm.Expr("now()"),
				"updated_at":     gorm.Expr("now()"),
			}).Error; err != nil {
				return ErrWikiCheckpointUnavailable
			}
			row.BatchToken = batch
			return nil
		case "persisted":
			if row.PersistedPageID == input.PageID && row.PersistedPageETag == input.PageETag {
				return ErrWikiCheckpointAlreadyPersisted
			}
			return ErrWikiCheckpointConflict
		case "generating":
			// Recover abandoned admission only when NO paid/unknown attempt
			// exists. The new owner fences the previous worker at HTTP admission.
			if row.LastErrorClass == "generation_result_unresolved" || time.Since(row.UpdatedAt) < 15*time.Minute {
				return ErrWikiCheckpointBusy
			}
			safe, proofErr := wikiGenerationRetrySafe(tx, input.TenantID, key)
			if proofErr != nil {
				return ErrWikiCheckpointUnavailable
			}
			if !safe {
				return ErrWikiCheckpointBusy
			}
			fallthrough
		case "pending", "failed":
			if row.GenerationAttempts >= 5 {
				return ErrWikiCheckpointBusy
			}
			if err := tx.Table("wiki_generation_checkpoints").Where(
				"checkpoint_key=?",
				key,
			).Updates(map[string]any{
				"state":               "generating",
				"owner_token":         owner,
				"batch_token":         batch,
				"generation_attempts": row.GenerationAttempts + 1,
				"updated_at":          gorm.Expr("now()"),
			}).Error; err != nil {
				return ErrWikiCheckpointUnavailable
			}
			row.State, row.OwnerToken, row.BatchToken = "generating", owner, batch
			return nil
		default:
			return ErrWikiCheckpointConflict
		}
	})
	if err != nil {
		return nil, nil, err
	}
	handle := &WikiCheckpointHandle{
		key:        key,
		owner:      row.OwnerToken,
		batch:      row.BatchToken,
		input:      input,
		resultHash: row.ResultSHA256,
		reused:     row.State != "generating",
	}
	if row.State == "generating" {
		return handle, nil, nil
	}
	var result WikiCheckpointResult
	if json.Unmarshal(row.ResultJSON, &result) != nil || wikiDigest(result) != row.ResultSHA256 ||
		result.Content == "" {
		return nil, nil, ErrWikiCheckpointConflict
	}
	attachWikiRecoveryHandle(ctx, handle)
	return handle, &result, nil
}

// WikiCheckpointKey returns the private generation identity for physical-call correlation.
func WikiCheckpointKey(handle *WikiCheckpointHandle) string {
	if handle == nil {
		return ""
	}
	return handle.key
}

// WikiCheckpointAlreadyPersisted acknowledges a committed contribution without returning or
// republish old model text. Source/config/context binding and the committed
// page's complete body etag must both still match.
func WikiCheckpointAlreadyPersisted(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	input WikiCheckpointInput,
) (bool, error) {
	r, ok := repo.(*wikiPageRepository)
	if !ok || r.db.Name() != "postgres" || !wikiCheckpointSourceReady(ctx, repo, input) {
		return false, ErrWikiCheckpointConflict
	}
	var rows []wikiCheckpointRow
	if err := privateWikiCheckpointDB(r.db.WithContext(ctx)).Table("wiki_generation_checkpoints").
		Select("checkpoint_key,state,persisted_page_id,persisted_page_etag,input_fingerprints").Where(
		"tenant_id=? AND knowledge_base_id=? AND application_key=?",
		input.TenantID,
		input.KnowledgeBaseID,
		input.ApplicationKey,
	).Order("updated_at DESC").Limit(16).Find(&rows).Error; err != nil {
		return false, ErrWikiCheckpointUnavailable
	}
	for _, row := range rows {
		if row.State == "persisted" && row.PersistedPageID == input.PageID && row.PersistedPageETag == input.PageETag {
			res := privateWikiCheckpointDB(
				r.db.WithContext(ctx),
			).Table("wiki_generation_checkpoints").
				Where(
					"checkpoint_key=? AND state='persisted' AND persisted_page_etag=?",
					row.CheckpointKey,
					input.PageETag,
				).
				UpdateColumn("completed_acknowledgements", gorm.Expr("completed_acknowledgements+1"))
			if res.Error != nil {
				return false, ErrWikiCheckpointUnavailable
			}
			if res.RowsAffected != 1 {
				return false, ErrWikiCheckpointConflict
			}
			return true, nil
		}
	}
	if input.PageEditSource == types.WikiEditSourceUser || input.PageEditSource == types.WikiEditSourceRevert {
		var retained int64
		// A human can change title/aliases as well as body. Those changes can
		// produce a different application key, so guard the original source
		// contribution independently of that key before dispatching a model.
		err := privateWikiCheckpointDB(
			r.db.WithContext(ctx),
		).Table("wiki_generation_checkpoints").
			Where("tenant_id=? AND knowledge_base_id=? AND page_slug=? AND "+
				"input_fingerprints->>'SourceRevision'=? AND input_fingerprints->>'SourceContentHash'=?",
				input.TenantID, input.KnowledgeBaseID, input.PageSlug, input.SourceRevision, input.SourceContentHash).
			Limit(1).
			Count(&retained).
			Error
		if err != nil {
			return false, ErrWikiCheckpointUnavailable
		}
		if retained > 0 {
			return false, ErrWikiPageConflict
		}
	}
	return false, nil
}

func attachWikiRecoveryHandle(ctx context.Context, handle *WikiCheckpointHandle) {
	if session, ok := ctx.Value(wikiRecoverySessionKey{}).(*wikiRecoverySession); ok {
		session.mu.Lock()
		session.handle = handle
		session.mu.Unlock()
	}
}

// SaveWikiCheckpointResult persists validated output before attempting a Wiki page write.
// Keeping a private result is not publication and grants no source permissions.
func SaveWikiCheckpointResult(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	handle *WikiCheckpointHandle,
	result WikiCheckpointResult,
) error {
	r, ok := repo.(*wikiPageRepository)
	if !ok || handle == nil || result.Content == "" {
		return ErrWikiCheckpointConflict
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return ErrWikiCheckpointUnavailable
	}
	hash := wikiDigest(result)
	err = privateWikiCheckpointDB(r.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("wiki_generation_checkpoints").
			Where("checkpoint_key=? AND owner_token=? AND state='generating'", handle.key, handle.owner).
			Updates(map[string]any{
				"state": "generated",
				"result_json": gorm.Expr(
					"CAST(? AS jsonb)",
					string(raw),
				),
				"result_sha256":           hash,
				"generation_completed_at": gorm.Expr("now()"),
				"updated_at":              gorm.Expr("now()"),
			})
		if res.Error != nil {
			return ErrWikiCheckpointUnavailable
		}
		if res.RowsAffected != 1 {
			// A commit acknowledgement can be lost. Repeating the same private
			// result write is safe; never request a replacement model result.
			var existing wikiCheckpointRow
			if err := tx.Table("wiki_generation_checkpoints").Where(
				"checkpoint_key=? AND owner_token=?", handle.key, handle.owner,
			).Take(&existing).Error; err == nil && existing.ResultSHA256 == hash {
				switch existing.State {
				case "generated", "persistence_pending", "persisted":
					return nil
				}
			}
			return ErrWikiCheckpointConflict
		}
		return tx.Exec(
			`UPDATE physical_model_calls SET persistence_status='generated' WHERE tenant_id=? AND
metadata->>'generation_id'=? AND outcome='http_success' AND body_complete=true`,
			handle.input.TenantID,
			handle.key,
		).Error
	})
	if err != nil {
		return err
	}
	handle.resultHash = hash
	attachWikiRecoveryHandle(ctx, handle)
	return nil
}

// FailWikiCheckpoint marks a known failed generation without stealing another owner.
func FailWikiCheckpoint(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	handle *WikiCheckpointHandle,
	causes ...error,
) error {
	r, ok := repo.(*wikiPageRepository)
	if !ok || handle == nil {
		return ErrWikiCheckpointUnavailable
	}
	var unresolved bool
	err := privateWikiCheckpointDB(r.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var row wikiCheckpointRow
		if err := tx.Table("wiki_generation_checkpoints").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("checkpoint_key=? AND owner_token=? AND state='generating'", handle.key, handle.owner).
			Take(&row).Error; err != nil {
			return ErrWikiCheckpointConflict
		}
		safe, err := wikiGenerationRetrySafe(tx, handle.input.TenantID, handle.key)
		if err != nil {
			return ErrWikiCheckpointUnavailable
		}
		// A physical-only stage may have recorded the original attempt before
		// this page checkpoint existed. Admission carries that retained result.
		if len(causes) > 0 && errors.Is(causes[0], physicalcall.ErrOutcomeUnknown) {
			safe = false
		}
		state, reason := "failed", "generation_failed_before_paid_call"
		if !safe {
			unresolved = true
			state, reason = "generating", "generation_result_unresolved"
		}
		return tx.Table("wiki_generation_checkpoints").
			Where("checkpoint_key=? AND owner_token=?", handle.key, handle.owner).
			Updates(map[string]any{"state": state, "last_error_class": reason, "updated_at": gorm.Expr("now()")}).Error
	})
	if err == nil && unresolved {
		return physicalcall.ErrOutcomeUnknown
	}
	return err
}

// WikiCheckpointOwner fences a worker that resumes after safe stale reclamation.
func WikiCheckpointOwner(handle *WikiCheckpointHandle) string { return handle.owner }

// This hook runs after the original source/epoch fence and page seal, inside
// the SAME transaction as the page write. A failed page write leaves generated
// output recoverable; a crash after commit cannot turn a saved page into a miss.
func sealWikiRecoveryPage(ctx context.Context, tx *gorm.DB, page *types.WikiPage) error {
	session, ok := ctx.Value(wikiRecoverySessionKey{}).(*wikiRecoverySession)
	if !ok {
		return nil
	}
	session.mu.Lock()
	handle := session.handle
	session.mu.Unlock()
	if handle == nil {
		return nil
	}
	if page.TenantID != handle.input.TenantID || page.KnowledgeBaseID != handle.input.KnowledgeBaseID ||
		page.Slug != handle.input.PageSlug {
		return ErrWikiCheckpointConflict
	}
	res := privateWikiCheckpointDB(
		tx,
	).Table("wiki_generation_checkpoints").
		Where(
			"checkpoint_key=? AND owner_token=? AND batch_token=? AND result_sha256=? AND state IN ?",
			handle.key,
			handle.owner,
			handle.batch,
			handle.resultHash,
			[]string{
				"generated",
				"persistence_pending",
			},
		).
		Updates(map[string]any{
			"state":               "persisted",
			"persisted_page_id":   page.ID,
			"persisted_page_etag": page.BodyDependencyETag(),
			"restored":            handle.reused,
			"persisted_at":        gorm.Expr("now()"),
			"updated_at":          gorm.Expr("now()"),
		})
	if res.Error != nil {
		return ErrWikiCheckpointUnavailable
	}
	if res.RowsAffected != 1 {
		return ErrWikiCheckpointConflict
	}
	return privateWikiCheckpointDB(
		tx,
	).Exec(`UPDATE physical_model_calls SET persistence_status='persisted' WHERE tenant_id=? AND
metadata->>'generation_id'=? AND outcome='http_success' AND body_complete=true`, page.TenantID, handle.key).
		Error
}

func wikiRecoveryPostprocessActive(ctx context.Context) bool {
	active, _ := ctx.Value(wikiRecoveryPostprocessKey{}).(bool)
	batch, _ := ctx.Value(wikiRecoveryBatchKey{}).(string)
	return active && batch != ""
}

// Only the same batch's explicit postprocessing phase may advance the saved
// postcondition. A human edit or another task cannot bless a different page.
func advanceWikiRecoveryPostprocess(ctx context.Context, tx *gorm.DB, before, after *types.WikiPage) error {
	if !wikiRecoveryPostprocessActive(ctx) || before == nil {
		return nil
	}
	batch, _ := ctx.Value(wikiRecoveryBatchKey{}).(string)
	return privateWikiCheckpointDB(
		tx,
	).Table("wiki_generation_checkpoints").
		Where("tenant_id=? AND knowledge_base_id=? AND persisted_page_id=? AND batch_token=? AND "+
			"state='persisted' AND persisted_page_etag=?",
			after.TenantID, after.KnowledgeBaseID, after.ID, batch, before.BodyDependencyETag()).
		Updates(map[string]any{
			"persisted_page_etag": after.BodyDependencyETag(),
			"updated_at":          gorm.Expr("now()"),
		}).
		Error
}

func noteWikiRecoveryPersistenceFailure(ctx context.Context, db *gorm.DB, cause error) {
	session, ok := ctx.Value(wikiRecoverySessionKey{}).(*wikiRecoverySession)
	if !ok {
		return
	}
	session.mu.Lock()
	handle := session.handle
	session.mu.Unlock()
	if handle == nil {
		return
	}
	class := "page_storage_failed"
	switch {
	case errors.Is(cause, tableguard.ErrChanged), errors.Is(cause, tableguard.ErrUnsupported):
		class = "strict_table_review_required"
	case errors.Is(cause, ErrWikiPageConflict), errors.Is(cause, ErrWikiMCPInputsChanged):
		class = "input_conflict"
	case errors.Is(cause, ErrWikiMCPUnverified),
		errors.Is(cause, types.ErrLegacySourceRestricted),
		errors.Is(cause, types.ErrPrivateKnowledgeBase):
		class = "source_policy_refused"
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = privateWikiCheckpointDB(db.WithContext(bounded)).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("wiki_generation_checkpoints").
			Where(
				"checkpoint_key=? AND owner_token=? AND batch_token=? AND state IN ?",
				handle.key,
				handle.owner,
				handle.batch,
				[]string{
					"generated",
					"persistence_pending",
				},
			).
			Updates(map[string]any{
				"state":            "persistence_pending",
				"last_error_class": class,
				"updated_at":       gorm.Expr("now()"),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		return tx.Exec(
			`UPDATE physical_model_calls SET persistence_status='persistence_pending' WHERE tenant_id=? AND
metadata->>'generation_id'=? AND outcome='http_success' AND body_complete=true`,
			handle.input.TenantID,
			handle.key,
		).Error
	})
}
