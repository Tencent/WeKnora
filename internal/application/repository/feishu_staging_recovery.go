package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
)

type stagingRetainedFailure struct {
	Attempts         int    `json:"attempts,omitempty"`
	SourceVersion    string `json:"source_version,omitempty"`
	SourceResourceID string `json:"source_resource_id"`
	ExternalID       string `json:"external_id"`
	Code             string `json:"code"`
}

func stagingFailureFor(ds *types.DataSource, external string) (*stagingRetainedFailure, string, error) {
	var cursor types.SyncCursor
	if json.Unmarshal(ds.LastSyncCursor, &cursor) != nil {
		return nil, "", legacyFence("staging_failure_unavailable")
	}
	data, err := json.Marshal(cursor.ConnectorCursor["feishu_failed_documents_v1"])
	if err != nil {
		return nil, "", err
	}
	var failures map[string]stagingRetainedFailure
	if json.Unmarshal(data, &failures) != nil || len(failures) > 1000 {
		return nil, "", legacyFence("staging_failure_unavailable")
	}
	var found *stagingRetainedFailure
	for key, entry := range failures {
		identity := types.SyncDocumentDeferral{SourceResourceID: entry.SourceResourceID, ExternalID: entry.ExternalID}
		if entry.ExternalID != external {
			continue
		}
		if found != nil || key != identity.Key() || entry.SourceResourceID == "" || entry.Code == "" ||
			entry.Attempts < 1 {
			return nil, "", legacyFence("staging_failure_ambiguous")
		}
		failure := entry
		found = &failure
	}
	if found == nil {
		return nil, "", legacyFence("staging_failure_unavailable")
	}
	config, err := ds.ParseConfig()
	if err != nil || config == nil || !slices.Contains(config.ResourceIDs, found.SourceResourceID) {
		return nil, "", legacyFence("staging_root_not_selected")
	}
	data, err = json.Marshal(found)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(data)
	return found, hex.EncodeToString(h[:]), nil
}

// SourceStagingRecoveryTarget reads identity metadata only. A first failure may
// have no file-type or root in its manifest; only its retained cursor binds root.
func (s *FeishuLegacyStore) SourceStagingRecoveryTarget(
	ctx context.Context,
	ds *types.DataSource,
	resource string,
) (*types.FeishuDocumentReparse, error) {
	var row struct {
		ID, KnowledgeID, ExternalID, State, ActiveAttempt, CurrentAttempt, SourceRevision string
		Generation                                                                        int64
		DeletedByUser, OrdinaryDocumentExists, LeaseLive                                  bool
		AttemptStatus, AttemptRevision, SourceHash                                        string
	}
	result := s.db.WithContext(ctx).
		Table("feishu_legacy_resources r").
		Select(`r.id,r.knowledge_id,r.external_id,r.state,r.active_attempt,r.current_attempt,
 r.source_revision,r.generation,
 COALESCE((r.quarantine_snapshot->>'deleted_by_user')::boolean,false) AS deleted_by_user,
 EXISTS(SELECT 1 FROM knowledges k WHERE k.id=r.knowledge_id AND k.tenant_id=r.tenant_id) AS ordinary_document_exists,
 a.status AS attempt_status,a.revision AS attempt_revision,a.source_hash,
 (a.lease_until>clock_timestamp()) AS lease_live`).
		Joins("JOIN feishu_legacy_attempts a ON a.id=r.current_attempt"+
			" AND a.resource_id=r.id AND a.generation=r.generation").
		Where("r.id=? AND r.tenant_id=? AND r.knowledge_base_id=? AND r.data_source_id=?",
			resource, ds.TenantID, ds.KnowledgeBaseID, ds.ID).
		Scan(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 || row.KnowledgeID == "" || row.ExternalID == "" || row.State != "active" ||
		row.DeletedByUser ||
		row.OrdinaryDocumentExists ||
		row.ActiveAttempt != "" ||
		row.LeaseLive ||
		(row.AttemptStatus != "staging" && row.AttemptStatus != "ready") ||
		row.CurrentAttempt == "" ||
		row.SourceRevision == "" ||
		row.SourceRevision != row.AttemptRevision ||
		row.SourceHash == "" {
		return nil, legacyFence("first_staging_recovery_unavailable")
	}
	failure, hash, err := stagingFailureFor(ds, row.ExternalID)
	if err != nil {
		return nil, err
	}
	return &types.FeishuDocumentReparse{
		KnowledgeID: row.KnowledgeID, DataSourceID: ds.ID, KnowledgeBaseID: ds.KnowledgeBaseID, TenantID: ds.TenantID,
		RootID:              failure.SourceResourceID,
		ExternalID:          row.ExternalID,
		ConfigHash:          LegacySourceReparseConfigHash(ds),
		PreviousProcessHash: sourceProcessConfigHash(nil),
		StagingRecovery: &types.FeishuStagingRecoveryBinding{
			ResourceID:      row.ID,
			AttemptID:       row.CurrentAttempt,
			Generation:      row.Generation,
			SourceRevision:  row.SourceRevision,
			SourceHash:      row.SourceHash,
			FailureSHA256:   hash,
			FailureCode:     failure.Code,
			FailureAttempts: failure.Attempts,
		},
	}, nil
}

// SourceStagingRecoveryDigest binds a preview to source, KB/model settings and
// the retained failed version. It contains no body, token, title or URL.
func SourceStagingRecoveryDigest(request *types.FeishuDocumentReparse) string {
	data, _ := json.Marshal(
		[]any{
			request.TenantID,
			request.KnowledgeBaseID,
			request.DataSourceID,
			request.KnowledgeID,
			request.RootID,
			request.ExternalID,
			request.ConfigHash,
			request.KBConfigHash,
			request.StagingRecovery,
			request.StagingModelStamps,
		},
	)
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// CheckStagingRecoveryInputs is called before outbound fetching and again by
// publication claims. New private progress may supersede the old attempt, but
// the original observation and finite request budgets stay in the audit row.
func (s *FeishuLegacyStore) CheckStagingRecoveryInputs(
	ctx context.Context,
	ds *types.DataSource,
	request *types.FeishuDocumentReparse,
) error {
	if request.StagingRecovery == nil {
		return nil
	}
	// Match SourceManagement's established authorization: active application
	// source managers, exact personal/private ownership, no platform-admin
	// shortcut. Publication holds these live rows through the final commit.
	config, err := ds.ParseConfig()
	if err != nil {
		return err
	}
	ref, err := types.ParseFeishuSourceReference(config)
	if err != nil {
		return err
	}
	actor := request.Initiator.UserID
	if actor == "" || types.IsSyntheticUserID(actor) || (ref != nil && ref.OwnerUserID != actor) {
		return legacyFence("staging_recovery_authority_changed")
	}
	var management struct{ CreatorID, Role string }
	personal := ref != nil
	checked := s.db.WithContext(ctx).Raw(`SELECT k.creator_id,m.role FROM knowledge_bases k
 JOIN tenants t ON t.id=k.tenant_id AND t.status='active' AND t.deleted_at IS NULL
 JOIN tenant_members m ON m.tenant_id=t.id AND m.user_id=? AND m.status='active' AND m.deleted_at IS NULL
 JOIN users u ON u.id=m.user_id AND u.is_active=true AND u.deleted_at IS NULL
 LEFT JOIN feishu_private_kbs p ON p.kb_id=k.id
 WHERE k.id=? AND k.tenant_id=? AND k.deleted_at IS NULL AND (COALESCE(p.owner_id,'')='' OR p.owner_id=?)
 AND (m.role IN ('owner','admin') OR (m.role='contributor' AND (k.creator_id=? OR ?)))
 FOR SHARE OF k,m,u,t`, actor, ds.KnowledgeBaseID, ds.TenantID, actor, actor, personal).Scan(&management)
	if checked.Error != nil {
		return checked.Error
	}
	if checked.RowsAffected != 1 {
		return legacyFence("staging_recovery_authority_changed")
	}
	if err := s.lockStagingPrivateOwner(ctx, ds.KnowledgeBaseID, actor); err != nil {
		return err
	}
	b := request.StagingRecovery
	var count int64
	err = s.db.WithContext(ctx).Table("feishu_legacy_resources r").
		Joins("JOIN feishu_legacy_attempts a ON a.id=? AND a.resource_id=r.id", b.AttemptID).
		Where("r.id=? AND r.data_source_id=? AND r.tenant_id=? AND r.knowledge_base_id=?"+
			" AND r.knowledge_id=? AND r.external_id=? AND r.state='active' AND r.active_attempt=''",
			b.ResourceID, ds.ID, ds.TenantID, ds.KnowledgeBaseID, request.KnowledgeID, request.ExternalID).
		Where("a.generation=? AND a.revision=? AND a.source_hash=?", b.Generation, b.SourceRevision, b.SourceHash).
		Where("NOT EXISTS(SELECT 1 FROM knowledges k WHERE k.id=r.knowledge_id AND k.tenant_id=r.tenant_id)").
		Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return legacyFence("staging_recovery_binding_changed")
	}
	_, hash, err := stagingFailureFor(ds, request.ExternalID)
	if err != nil {
		return err
	}
	if hash != b.FailureSHA256 {
		return legacyFence("staging_recovery_failure_changed")
	}
	if len(request.StagingModelStamps) == 0 {
		return legacyFence("staging_model_binding_missing")
	}
	for id, expected := range request.StagingModelStamps {
		var actual string
		err := s.db.WithContext(ctx).
			Raw("SELECT md5(row_to_json(m)::text) FROM models m"+
				" WHERE id=? AND deleted_at IS NULL FOR SHARE", id).Scan(&actual).Error
		if err != nil {
			return err
		}
		if actual != expected {
			return legacyFence("staging_model_configuration_changed")
		}
	}
	return nil
}

// Lock the exact positive private-owner fact through the publication commit.
// The nullable side of the management JOIN cannot carry FOR SHARE. An owner
// update that raced that JOIN is re-read here, rather than accepted from it.
// An absent marker follows the existing API's new-KB-only creation contract;
// this does not claim to serialize arbitrary direct SQL insertion of markers.
func (s *FeishuLegacyStore) lockStagingPrivateOwner(ctx context.Context, kb, actor string) error {
	var rows []struct{ OwnerID string }
	err := s.db.WithContext(ctx).
		Raw("SELECT owner_id FROM feishu_private_kbs WHERE kb_id=? FOR SHARE", kb).Scan(&rows).Error
	if err != nil {
		return err
	}
	if len(rows) > 1 || len(rows) == 1 && rows[0].OwnerID != "" && rows[0].OwnerID != actor {
		return legacyFence("staging_private_owner_changed")
	}
	return nil
}

// SourceStagingRecoveryStatus remains readable after publication, when the
// resource is no longer eligible for a first-staging recovery preview.
func (s *FeishuLegacyStore) SourceStagingRecoveryStatus(
	ctx context.Context,
	ds *types.DataSource,
	resource string,
) (*types.FeishuDocumentReparseStatus, error) {
	var op types.TaskPendingOp
	err := s.db.WithContext(ctx).
		Where("task_type=? AND scope=? AND scope_id=? AND tenant_id=?",
			sourceDocumentReparseTask, sourceDocumentReparseScope, ds.ID, ds.TenantID).
		Where("payload->'staging_recovery'->>'resource_id'=?", resource).
		Order("id DESC").
		First(&op).
		Error
	if err != nil {
		return nil, err
	}
	var request types.FeishuDocumentReparse
	if err := json.Unmarshal(op.Payload, &request); err != nil {
		return nil, err
	}
	return reparseStatus(&op, &request), nil
}
