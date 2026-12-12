package repository

import (
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// New Wiki generation must not consume a document that its accepted replacement
// will retire immediately after generation. This changes only prompt selection;
// old documents, tasks, seals and their independently authorized reads remain.
func wikiOrdinaryReplacedInputs(db *gorm.DB, tenant uint64, kb string) (map[string]bool, error) {
	result := map[string]bool{}
	if db.Name() != "postgres" {
		return result, nil
	}
	var pairs []struct{ PreviousID, ReplacementID string }
	err := db.Raw(`SELECT old.id AS previous_id,k.id AS replacement_id
 FROM knowledges k JOIN task_pending_ops p ON p.tenant_id=k.tenant_id
 AND p.scope=? AND p.scope_id=k.id AND p.task_type=?
 JOIN task_pending_ops s ON s.tenant_id=k.tenant_id AND s.scope='ordinary_sink'
 AND s.scope_id=k.metadata->>'datasource_id' AND s.task_type='source_accept' AND s.op IN ('accepted','completed')
 AND s.payload->>'tenant_id'=k.tenant_id::text AND s.payload->>'knowledge_base_id'=k.knowledge_base_id
 AND s.payload->>'datasource_id'=s.scope_id AND s.payload->>'knowledge_id'=k.id
 AND s.payload->>'external_id'=k.metadata->>'sink_external_id'
 AND s.payload->>'previous_id'=k.metadata->>'sink_previous_id'
 JOIN knowledges old ON old.id=s.payload->>'previous_id' AND old.tenant_id=k.tenant_id
 AND old.knowledge_base_id=k.knowledge_base_id AND old.deleted_at IS NULL AND old.id<>k.id
 AND old.metadata->>'datasource_id'=s.scope_id AND old.metadata->>'external_id'=s.payload->>'external_id'
 WHERE k.tenant_id=? AND k.knowledge_base_id=? AND k.deleted_at IS NULL
 AND k.channel IN ('gitlab','confluence') AND k.enable_status='enabled'
 AND k.parse_status IN ('completed','finalizing') AND k.metadata->>'sink_protocol'='ordinary-v1'
 AND k.metadata->>'external_id' IN (p.payload->>'external_id',s.payload->>'external_id')
 AND p.payload->>'payload_version'='1' AND COALESCE(p.payload->>'attempt_id','')<>''
 AND p.payload->>'source_id'=s.scope_id AND p.payload->>'external_id'='ordinary-candidate:' || k.id
 AND p.payload->>'revision'=k.file_hash AND k.file_hash<>''
 AND p.payload->'task'->>'tenant_id'=k.tenant_id::text
 AND p.payload->'task'->>'knowledge_base_id'=k.knowledge_base_id
 AND p.payload->'task'->>'knowledge_id'=k.id AND p.payload->'task'->>'file_path'=k.file_path
 AND p.payload->'task'->>'dispatch_id'=p.dedup_key LIMIT 2049`,
		types.KnowledgeDispatchScope, types.TypeDocumentProcess, tenant, kb).Scan(&pairs).Error
	if err != nil {
		return nil, err
	}
	if len(pairs) > 2048 {
		return nil, ErrWikiMCPUnverified
	}
	for _, pair := range pairs {
		// A receipt cannot substitute for current source/content authority.
		// If the candidate cannot be proved, keep the predecessor eligible.
		_, err := wikiDependenciesSelected(db, kb, nil, map[string]bool{pair.ReplacementID: true})
		if err != nil {
			if errors.Is(err, types.ErrLegacySourceRestricted) || errors.Is(err, ErrWikiMCPUnverified) ||
				errors.Is(err, ErrWikiMCPInputsChanged) {
				continue
			}
			return nil, err
		}
		result[pair.PreviousID] = true
	}
	return result, nil
}
