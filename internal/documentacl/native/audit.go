package native

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// AuditFactory creates the native audit service for the transaction supplied by the caller.
type AuditFactory func(*gorm.DB) interfaces.AuditLogService

// NewAuditWriter uses an upstream audit service backed by the same transaction
// as the ACL update. The factory must bind its repository to the supplied tx.
func NewAuditWriter(
	ctx context.Context,
	kbID, actorRole, requestPath, requestMethod string,
	factory AuditFactory,
) store.AuditWriter {
	return func(tx *gorm.DB, change store.Change) error {
		if ctx == nil || tx == nil || factory == nil || kbID == "" || change.KnowledgeBaseID != kbID {
			return errors.New("invalid ACL audit configuration")
		}
		audit := factory(tx)
		if audit == nil {
			return errors.New("native audit service unavailable")
		}
		active := make(map[policy.Subject]struct{}, len(change.Grants))
		for _, subject := range change.Grants {
			active[subject] = struct{}{}
		}
		revoked := make([]map[string]string, 0)
		for _, subject := range change.PreviousGrants {
			if _, ok := active[subject]; !ok {
				revoked = append(
					revoked,
					map[string]string{"type": string(subject.Type), "id": subject.ID, "namespace": subject.Namespace},
				)
			}
		}
		details, err := json.Marshal(
			map[string]any{
				"previous_mode":    change.PreviousMode,
				"mode":             change.Mode,
				"version":          change.Version,
				"grant_count":      len(change.Grants),
				"revoked_subjects": revoked,
			},
		)
		if err != nil {
			return err
		}
		actions := []types.AuditAction{"document_acl.updated"}
		if change.PreviousMode != change.Mode {
			actions = append(actions, "document_acl.mode_changed")
		}
		if len(revoked) > 0 {
			actions = append(actions, "document_acl.revoked")
		}
		for _, action := range actions {
			entry := &types.AuditLog{
				TenantID:      uint64(change.TenantID),
				ActorUserID:   change.Actor,
				ActorRole:     actorRole,
				Action:        action,
				ScopeType:     "knowledge_base",
				ScopeID:       kbID,
				TargetType:    "knowledge",
				TargetID:      change.KnowledgeID,
				RequestPath:   requestPath,
				RequestMethod: requestMethod,
				Outcome:       types.AuditOutcomeSuccess,
				Details:       types.JSON(details),
			}
			if err := audit.Log(ctx, entry); err != nil {
				return err
			}
		}
		return nil
	}
}

// NewExternalAuditWriter records connector outcomes in the same transaction
// as the external policy and its normal update/revocation audit events.
func NewExternalAuditWriter(
	ctx context.Context,
	kbID, actorRole, requestPath, requestMethod string,
	factory AuditFactory,
) store.ExternalAuditWriter {
	return func(tx *gorm.DB, change store.ExternalChange) error {
		if ctx == nil || tx == nil {
			return errors.New("invalid external ACL audit configuration")
		}
		// Use the transaction context so failure auditing can finish after a fetch timeout.
		writeCtx := tx.Statement.Context
		base := NewAuditWriter(writeCtx, kbID, actorRole, requestPath, requestMethod, factory)
		if err := base(tx, change.Change); err != nil {
			return err
		}
		if change.Status == policy.Pending {
			return nil
		}
		if factory == nil || tx == nil {
			return errors.New("native audit service unavailable")
		}
		audit := factory(tx)
		if audit == nil {
			return errors.New("native audit service unavailable")
		}
		details, err := json.Marshal(
			map[string]any{
				"source_id":            change.SourceID,
				"external_document_id": change.ExternalDocumentID,
				"identity_namespace":   change.IdentityNamespace,
				"source_revision":      change.SourceRevision,
				"status":               change.Status,
				"version":              change.Version,
			},
		)
		if err != nil {
			return err
		}
		action := types.AuditAction("document_acl.external_synced")
		outcome := types.AuditOutcomeSuccess
		if change.Status == policy.Status("error") {
			action = types.AuditAction("document_acl.sync_failed")
			outcome = types.AuditOutcomeFailed
		}
		return audit.Log(
			writeCtx,
			&types.AuditLog{
				TenantID:      uint64(change.TenantID),
				ActorUserID:   change.Actor,
				ActorRole:     actorRole,
				Action:        action,
				ScopeType:     "knowledge_base",
				ScopeID:       kbID,
				TargetType:    "knowledge",
				TargetID:      change.KnowledgeID,
				RequestPath:   requestPath,
				RequestMethod: requestMethod,
				Outcome:       outcome,
				Details:       types.JSON(details),
			},
		)
	}
}
