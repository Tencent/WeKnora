package repository

import (
	"encoding/json"
	"fmt"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"gorm.io/gorm"
)

func denyUncertainWikiReplay(tx *gorm.DB, m physicalcall.Metadata) error {
	if m.ReplayKey == "" || m.KnowledgeBaseID == "" ||
		len(m.SourceContentHash) != 64 || len(m.ContextHash) != 64 || len(m.PromptHash) != 64 ||
		len(m.ModelConfigFingerprint) != 64 || len(m.PromptVersion) != 64 {
		return nil
	}
	lockScope := m
	lockScope.DocumentIDs = nil
	lock := fmt.Sprintf("physical-uncertain:%d:%s", m.TenantID, physicalcall.UncertainReplayKey(lockScope))
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?,0))", lock).Error; err != nil {
		return err
	}
	documents, err := json.Marshal(m.DocumentIDs)
	if err != nil {
		return err
	}
	uncertain := "(outcome<>'http_success' OR body_complete=false OR response_received_at IS NULL)"
	if m.GenerationID != "" {
		// A complete HTTP body is still an unresolved application result if
		// the durable generation receipt never saved it before a crash.
		uncertain = "(" + uncertain + ` OR EXISTS(SELECT 1 FROM wiki_generation_checkpoints c
 WHERE c.checkpoint_key=physical_model_calls.metadata->>'generation_id'
 AND c.tenant_id=physical_model_calls.tenant_id AND c.state='generating'))`
	}
	var prior struct{ PhysicalCallID, ProviderRequestID, Outcome string }
	result := tx.Raw(
		`SELECT physical_call_id,COALESCE(provider_request_id,'') AS provider_request_id,outcome
 FROM physical_model_calls WHERE tenant_id=? AND model_id=?
 AND (metadata->>'knowledge_base_id'=? OR metadata->>'knowledge_base_id'='' OR
 metadata->>'knowledge_base_id' IS NULL) AND
 (metadata->'document_ids'=CAST(? AS jsonb) OR ? OR
 jsonb_typeof(metadata->'document_ids') IS DISTINCT FROM 'array' OR metadata->'document_ids'='[]'::jsonb)
 AND COALESCE(metadata->>'wiki_page_slug','')=? AND metadata->>'source_content_hash'=?
 AND metadata->>'context_hash'=? AND metadata->>'prompt_hash'=?
 AND metadata->>'model_config_fingerprint'=? AND metadata->>'prompt_version'=?
 AND NOT (`+physicalRetrySafeSQL+`) AND `+uncertain+`
 ORDER BY request_started_at LIMIT 1`,
		m.TenantID,
		m.ModelID,
		m.KnowledgeBaseID,
		string(documents),
		len(m.DocumentIDs) == 0,
		m.WikiPageSlug,
		m.SourceContentHash,
		m.ContextHash,
		m.PromptHash,
		m.ModelConfigFingerprint,
		m.PromptVersion,
	).Scan(&prior)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return &physicalcall.ReplayBlockedError{
			PhysicalCallID:    prior.PhysicalCallID,
			ProviderRequestID: prior.ProviderRequestID,
			Outcome:           prior.Outcome,
		}
	}
	return nil
}
