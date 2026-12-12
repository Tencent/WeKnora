package repository

import (
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// Publication replaces an ordinary candidate's routing alias, not its inputs.
// Recover that one original alias only from the immutable, exact-content
// dispatch. All other metadata and the live connector authorization stay in
// the source digest. No historical seal or document is modified here.
func wikiOrdinaryPublishedMetadata(
	db *gorm.DB, tenant uint64, kb string, docs []wikiProofDocument,
) (map[string]string, error) {
	result := map[string]string{}
	if db.Name() != "postgres" {
		return result, nil
	}
	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		if doc.Channel == types.ConnectorTypeGitLab || doc.Channel == types.ConnectorTypeConfluence {
			ids = append(ids, doc.ID)
		}
	}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []struct{ ID, Metadata string }
	err := db.Raw(`SELECT k.id,
 jsonb_set(k.metadata, '{external_id}', to_jsonb(p.payload->>'external_id'))::text AS metadata
 FROM knowledges k JOIN task_pending_ops p ON p.tenant_id=k.tenant_id
 AND p.scope=? AND p.scope_id=k.id AND p.task_type=?
 WHERE k.tenant_id=? AND k.knowledge_base_id=? AND k.deleted_at IS NULL AND k.id IN ?
 AND k.metadata->>'sink_protocol'='ordinary-v1'
 AND k.metadata->>'external_id'=k.metadata->>'sink_external_id'
 AND COALESCE(k.metadata->>'sink_external_id','')<>''
 AND p.payload->>'payload_version'='1' AND COALESCE(p.payload->>'attempt_id','')<>''
 AND p.payload->>'source_id'=k.metadata->>'datasource_id'
 AND p.payload->>'external_id'='ordinary-candidate:' || k.id
 AND p.payload->>'revision'=k.file_hash AND k.file_hash<>''
 AND p.payload->'task'->>'tenant_id'=k.tenant_id::text
 AND p.payload->'task'->>'knowledge_base_id'=k.knowledge_base_id
 AND p.payload->'task'->>'knowledge_id'=k.id
 AND p.payload->'task'->>'file_path'=k.file_path
 AND p.payload->'task'->>'dispatch_id'=p.dedup_key`,
		types.KnowledgeDispatchScope, types.TypeDocumentProcess, tenant, kb, ids).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, duplicate := result[row.ID]; duplicate {
			return nil, ErrWikiMCPUnverified
		}
		result[row.ID] = row.Metadata
	}
	return result, nil
}
