package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// WikiInputReceipt is the actual server-observed transitive closure, never a
// citation-derived set. Fresh authority and generation fences still apply.
type WikiInputReceipt struct {
	Tenant   uint64            `json:"tenant"`
	KB       string            `json:"kb"`
	Sources  map[string]string `json:"sources"`
	Checksum string            `json:"checksum"`
}

type wikiSourceMapCheckpoint struct {
	Base        string           `json:"base"`
	Receipt     WikiInputReceipt `json:"receipt"`
	Payload     json.RawMessage  `json:"payload"`
	PayloadHash string           `json:"payload_hash"`
}

// WikiSourceMapStorageAvailable keeps ordinary durable resumption limited to
// the PostgreSQL implementation. It grants no input or publication authority.
func WikiSourceMapStorageAvailable(repo interfaces.WikiPageRepository) bool {
	r, ok := repo.(*wikiPageRepository)
	return ok && r != nil && r.db != nil && r.db.Name() == "postgres"
}

func canonicalMapPayload(data []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	return wikiDigest(value), nil
}

func captureWikiInputReceipt(ctx context.Context) (*WikiInputReceipt, error) {
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	trace, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	if p == nil || trace == nil || trace.proof != p {
		return nil, ErrWikiMCPUnverified
	}
	receipt := &WikiInputReceipt{Tenant: p.Tenant, KB: p.KB, Sources: map[string]string{}}
	for id, version := range tracedWikiSources(ctx, p) {
		receipt.Sources[id] = version
	}
	if len(receipt.Sources) == 0 || len(receipt.Sources) > 2048 {
		return nil, ErrWikiMCPUnverified
	}
	receipt.Checksum = wikiDigest([]any{receipt.Tenant, receipt.KB, receipt.Sources})
	return receipt, nil
}

func restoreWikiInputReceipt(ctx context.Context, repo interfaces.WikiPageRepository, receipt WikiInputReceipt) bool {
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	trace, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	if p == nil || trace == nil || trace.proof != p || receipt.Tenant != p.Tenant || receipt.KB != p.KB ||
		len(receipt.Sources) == 0 || len(receipt.Sources) > 2048 ||
		receipt.Checksum != wikiDigest([]any{receipt.Tenant, receipt.KB, receipt.Sources}) {
		return false
	}
	for id, version := range receipt.Sources {
		if version == "" || p.Sources[id] != version {
			return false
		}
	}
	if !WikiModelCheckpointReady(ctx, repo, p.KB, p.DependencySHA256) {
		return false
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	for id := range receipt.Sources {
		trace.ids[id] = true
	}
	return true
}

// WikiSourceManualIntent binds user/agent/revert edits, including revisions
// retained after later pipeline maintenance. Pipeline output alone does not
// invalidate an in-flight source's stable Map plan after partial page writes.
func WikiSourceManualIntent(ctx context.Context, repo interfaces.WikiPageRepository) (string, error) {
	r, ok := repo.(*wikiPageRepository)
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || p == nil || r.db.Name() != "postgres" {
		return "", ErrWikiMCPUnverified
	}
	var current []map[string]interface{}
	// Internal invalidation metadata must include manual edits even when their
	// historical bodies cannot enter the producer's verified prompt scope.
	// The explicit aliases select only identifiers, versions and one-way hashes;
	// this never exposes an old body or changes the generation/read proof fence.
	if err := r.db.WithContext(ctx).Table("wiki_pages AS manual_intent_inputs").
		Select("id,md5(slug) AS slug_hash,md5(title) AS title_hash,version,last_edit_source,md5(content) AS "+
			"body_hash,md5(COALESCE(aliases::text,'')) AS aliases_hash").
		Where("tenant_id=? AND knowledge_base_id=? AND deleted_at IS NULL AND "+
			"last_edit_source IN ('user','agent','revert')", p.Tenant, p.KB).
		Order("id").Limit(wikiMCPMaxPages + 1).Find(&current).Error; err != nil {
		return "", err
	}
	var revisions []map[string]interface{}
	if err := r.db.WithContext(ctx).Table("wiki_page_revisions AS manual_revision_intent_inputs").
		Select("id,page_id,version,edit_source").
		Where("tenant_id=? AND knowledge_base_id=? AND edit_source IN ('user','agent','revert')", p.Tenant, p.KB).
		Order("id").Limit(wikiMCPMaxPages + 1).Find(&revisions).Error; err != nil {
		return "", err
	}
	if len(current) > wikiMCPMaxPages || len(revisions) > wikiMCPMaxPages {
		return "", ErrWikiMCPUnverified
	}
	return wikiDigest([]any{current, revisions}), nil
}

// LoadWikiSourceMapCheckpoint restores a plan only with its complete current inputs.
func LoadWikiSourceMapCheckpoint(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	base string,
) (json.RawMessage, bool, error) {
	r, ok := repo.(*wikiPageRepository)
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || p == nil || len(base) != 64 {
		return nil, false, ErrWikiCheckpointUnavailable
	}
	var rows []types.TaskPendingOp
	versions, err := json.Marshal(p.Sources)
	if err != nil {
		return nil, false, err
	}
	if err := r.db.WithContext(ctx).Where("tenant_id=? AND scope='wiki_source_map_checkpoint' AND scope_id=? AND "+
		"task_type='wiki:map_checkpoint' AND op='cached' AND dedup_key LIKE ?",
		p.Tenant, p.KB, base+"%").Where(`NOT EXISTS(
 SELECT 1 FROM jsonb_each_text(payload->'receipt'->'sources') dependency
 WHERE CAST(? AS jsonb)->>dependency.key IS DISTINCT FROM dependency.value)`, string(versions)).
		Order("id DESC").Limit(8).Find(&rows).Error; err != nil {
		return nil, false, err
	}
	for _, row := range rows {
		if len(row.Payload) > 4<<20 {
			return nil, false, ErrWikiCheckpointConflict
		}
		var saved wikiSourceMapCheckpoint
		if json.Unmarshal(row.Payload, &saved) != nil || saved.Base != base {
			return nil, false, ErrWikiCheckpointConflict
		}
		hash, err := canonicalMapPayload(saved.Payload)
		if err != nil || hash != saved.PayloadHash {
			return nil, false, ErrWikiCheckpointConflict
		}
		if !restoreWikiInputReceipt(ctx, repo, saved.Receipt) {
			continue
		}
		return saved.Payload, true, nil
	}
	return nil, false, nil
}

// SaveWikiSourceMapCheckpoint persists a complete plan before page reduction.
func SaveWikiSourceMapCheckpoint(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	base string,
	payload json.RawMessage,
) error {
	r, ok := repo.(*wikiPageRepository)
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || p == nil || len(base) != 64 || len(payload) > 3<<20 {
		return ErrWikiCheckpointUnavailable
	}
	receipt, err := captureWikiInputReceipt(ctx)
	if err != nil {
		return err
	}
	hash, err := canonicalMapPayload(payload)
	if err != nil {
		return err
	}
	saved := wikiSourceMapCheckpoint{Base: base, Receipt: *receipt, Payload: payload, PayloadHash: hash}
	raw, err := json.Marshal(saved)
	if err != nil || len(raw) > 4<<20 {
		return ErrWikiCheckpointUnavailable
	}
	if !WikiModelCheckpointReady(ctx, repo, p.KB, p.DependencySHA256) {
		return ErrWikiMCPInputsChanged
	}
	key := base + receipt.Checksum // existing dedup_key is varchar(128)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?,0))",
			"wiki-source-map:"+key).Error; err != nil {
			return err
		}
		var prior types.TaskPendingOp
		err := tx.Where("tenant_id=? AND scope='wiki_source_map_checkpoint' AND scope_id=? AND "+
			"task_type='wiki:map_checkpoint' AND dedup_key=?", p.Tenant, p.KB, key).
			Take(&prior).
			Error
		if err == nil {
			var original wikiSourceMapCheckpoint
			if json.Unmarshal(prior.Payload, &original) != nil || original.PayloadHash != hash {
				return ErrWikiCheckpointConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(
			&types.TaskPendingOp{
				TenantID:   p.Tenant,
				Scope:      "wiki_source_map_checkpoint",
				ScopeID:    p.KB,
				TaskType:   "wiki:map_checkpoint",
				Op:         "cached",
				DedupKey:   key,
				Payload:    raw,
				EnqueuedAt: time.Now().UTC(),
			},
		).Error
	})
}
