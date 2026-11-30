package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// WikiProcessingBlockUnchanged compares live dependency facts with a retained block.
func WikiProcessingBlockUnchanged(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	kb string,
	block *WikiProcessingBlock,
) (bool, error) {
	r, ok := repo.(*wikiPageRepository)
	if !ok || block == nil {
		return false, ErrWikiCheckpointUnavailable
	}
	var anchor struct{ TenantID uint64 }
	if err := r.db.WithContext(ctx).Table("knowledge_bases").Select("tenant_id").Where(
		"id=? AND deleted_at IS NULL",
		kb,
	).Take(&anchor).Error; err != nil {
		return false, err
	}
	fingerprint, err := WikiBlockDependencyFingerprint(ctx, r.db, anchor.TenantID, kb)
	return err == nil && fingerprint == block.DependencyFingerprint, err
}

// WikiLegacyBlockSourcesReady checks whether an old block has independently valid
// sources may have recovered since that old refusal, so allow one validation
// wake instead of permanently parking ready work. This read-only hint does not
// certify old pages or replace the consumer's fresh source/publication fences.
func WikiLegacyBlockSourcesReady(ctx context.Context, db *gorm.DB, tenant uint64, kb string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ready := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var anchor struct{ TenantID uint64 }
		if err := tx.Table("knowledge_bases kb").Select("kb.tenant_id").
			Joins("JOIN tenants t ON t.id=kb.tenant_id AND t.status='active' AND t.deleted_at IS NULL").
			Where("kb.id=? AND kb.tenant_id=? AND kb.type='document' AND kb.is_temporary=false AND "+
				"kb.deleted_at IS NULL", kb, tenant).Take(&anchor).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var proof *wikiGenerationProof
		var err error
		if WikiDocumentSelectionForKB(kb) {
			_, proof, err = selectWikiDocumentInputs(tx, kb, tenant)
		} else {
			proof, err = wikiDependencies(tx, kb)
		}
		if errors.Is(err, ErrWikiMCPUnverified) || errors.Is(err, types.ErrLegacySourceRestricted) ||
			errors.Is(err, types.ErrPrivateKnowledgeBase) ||
			errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		ready = proof != nil && proof.Tenant == tenant && proof.KB == kb && len(proof.Sources) > 0
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return ready, err
}

// WikiBlockDependencyFingerprint is a change detector, never an authorization
// receipt. PostgreSQL returns only hashes of relevant source fields; no source
// bodies leave the database and no model requests run. A later consumer must
// perform all normal live checks. Mutation epochs alone are deliberately not
// used: a timestamp-only update increments them without changing source inputs.
// Wall-clock passage, worker attempts and Wiki body writes do not change it.
func WikiBlockDependencyFingerprint(
	ctx context.Context,
	db *gorm.DB,
	tenant uint64,
	kb string,
) (string, error) {
	if db.Name() != "postgres" {
		return "", ErrWikiCheckpointUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var facts []any
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		queries := []struct {
			sql  string
			args []any
		}{
			{
				`SELECT kb.id,encode(sha256(convert_to(jsonb_build_array(kb.tenant_id,kb.type,kb.is_temporary,
kb.deleted_at,t.status,t.deleted_at)::text,'UTF8')),'hex') AS digest
FROM knowledge_bases kb JOIN tenants t ON t.id=kb.tenant_id WHERE kb.id=? AND kb.tenant_id=?`,
				[]any{kb, tenant},
			},
			{
				`SELECT k.id,encode(sha256(convert_to(jsonb_build_array(k.tenant_id,k.knowledge_base_id,
k.deleted_at,k.enable_status,CASE WHEN k.parse_status IN ('completed','finalizing') THEN
'input_ready' ELSE k.parse_status END,k.channel,k.type,k.title,k.description,k.source,
k.file_hash,k.file_path,k.file_size,k.metadata,k.custom_metadata)::text,'UTF8')),'hex') AS
digest
FROM knowledges k WHERE k.knowledge_base_id=? ORDER BY k.id LIMIT 65537`,
				[]any{kb},
			},
			{
				`SELECT c.knowledge_id AS id,
encode(sha256(convert_to(string_agg(
 encode(sha256(convert_to((to_jsonb(c)-'created_at'-'updated_at'-'seq_id')::text,'UTF8')),'hex'),
 '' ORDER BY c.id),'UTF8')),'hex') AS digest
FROM chunks c JOIN knowledges k ON k.id=c.knowledge_id WHERE k.knowledge_base_id=? GROUP BY
c.knowledge_id ORDER BY c.knowledge_id LIMIT 65537`,
				[]any{kb},
			},
			{
				`SELECT id,encode(sha256(convert_to(jsonb_build_array(tenant_id,knowledge_base_id,type,status,
legacy_access_state,config,deleted_at)::text,'UTF8')),'hex') AS digest
FROM data_sources WHERE knowledge_base_id=? ORDER BY id LIMIT 65537`,
				[]any{kb},
			},
			{
				`SELECT id,encode(sha256(convert_to(jsonb_build_array(tenant_id,knowledge_base_id,data_source_id,
knowledge_id,generation,state,active_attempt,source_revision)::text,'UTF8')),'hex') AS digest
FROM feishu_legacy_resources WHERE knowledge_base_id=? ORDER BY id LIMIT 65537`,
				[]any{kb},
			},
			{
				`SELECT p.id::text,encode(sha256(convert_to(jsonb_build_array(p.tenant_id,p.scope_id,p.op,
p.payload)::text,'UTF8')),'hex') AS digest
FROM task_pending_ops p JOIN knowledges k ON k.id=p.scope_id WHERE k.knowledge_base_id=? AND
p.scope=? ORDER BY p.id LIMIT 65537`,
				[]any{kb, types.PersonalExactReceiptScope},
			},
			{
				`SELECT r.import_id AS id,encode(sha256(convert_to(jsonb_build_array(to_jsonb(r),a.id,a.revision,
a.status,a.candidate_version_id,a.expected_active_version,a.grant_epoch,a.app_config_version,
a.fence)::text,'UTF8')),'hex') AS digest
FROM feishu_personal_resources r JOIN knowledges k ON k.id=r.logical_knowledge_id LEFT JOIN
feishu_personal_attempts a ON a.id=r.current_attempt_id WHERE k.knowledge_base_id=? ORDER BY
r.import_id LIMIT 65537`,
				[]any{kb},
			},
			{
				`SELECT b.id AS id,
encode(sha256(convert_to(jsonb_build_array(to_jsonb(b)-'created_at'-'updated_at',
to_jsonb(r)-'created_at'-'updated_at')::text,'UTF8')),'hex') AS digest
FROM resource_bindings b JOIN resources r ON r.id=b.resource_id JOIN knowledges k ON
k.id=b.owner_id WHERE b.owner_type='knowledge' AND k.knowledge_base_id=? ORDER BY b.id LIMIT
65537`,
				[]any{kb},
			},
		}
		for _, query := range queries {
			var rows []struct {
				ID     string
				Digest string
			}
			if err := tx.Raw(query.sql, query.args...).Scan(&rows).Error; err != nil {
				return err
			}
			if len(rows) > 65536 {
				return ErrWikiMCPUnverified // never call a truncated probe complete
			}
			facts = append(facts, rows)
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", err
	}
	return wikiDigest([]any{
		"wiki-block-dependencies-v1",
		tenant,
		kb,
		WikiDocumentSelectionForKB(kb),
		facts,
	}), nil
}

// RecordWikiBlockRecoveryWake retains the original blocked operation and its
// validation time. Old blocks acquire a quiet baseline; they are not replayed
// merely because a new binary starts. A successful enqueue records only a wake.
func RecordWikiBlockRecoveryWake(
	ctx context.Context,
	db *gorm.DB,
	tenant uint64,
	kb, lane, fingerprint string,
	baseline bool,
) error {
	if len(fingerprint) != 64 {
		return ErrWikiCheckpointConflict
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row types.TaskPendingOp
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			"tenant_id=? AND scope=? AND scope_id=? AND task_type=? AND op='blocked'",
			tenant,
			wikiStateScope,
			kb,
			"wiki:state",
		).Take(&row).Error; err != nil {
			return err
		}
		var block WikiProcessingBlock
		if err := json.Unmarshal(row.Payload, &block); err != nil {
			return err
		}
		if block.Reason == "" {
			return ErrWikiCheckpointConflict
		}
		if baseline {
			if block.DependencyFingerprint != "" {
				return nil
			}
			block.DependencyFingerprint = fingerprint
			block.SourceProofVersion = "metadata-baseline-v1"
		} else {
			if block.DependencyFingerprint == fingerprint || block.RecoveryLaneFingerprints[lane] == fingerprint {
				return nil
			}
			if block.RecoveryLaneFingerprints == nil {
				block.RecoveryLaneFingerprints = make(map[string]string)
			}
			block.RecoveryLaneFingerprints[lane] = fingerprint
			if block.LastRecoveryFingerprint != fingerprint {
				block.RecoveryGeneration++
			}
			block.LastRecoveryFingerprint = fingerprint
		}
		block.LastProbeAt = time.Now().UTC()
		payload, err := json.Marshal(block)
		if err != nil {
			return err
		}
		res := tx.Model(&types.TaskPendingOp{}).
			Where("id=? AND payload=?", row.ID, string(row.Payload)).
			Update("payload", payload)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("wiki recovery probe concurrently changed")
		}
		return nil
	})
}
