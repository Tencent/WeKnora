package store

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ExternalUpdate is accepted only from a server-trusted connector. Its source,
// external ID and namespace must be resolved from the connector's trusted
// configuration, never from user-editable document metadata.
type ExternalUpdate struct {
	TenantID                                                                             int64
	KnowledgeBaseID, KnowledgeID, SourceID, ExternalDocumentID, IdentityNamespace, Actor string
	ExpectedVersion                                                                      int64
	Status                                                                               policy.Status
	SourceRevision                                                                       string
	ExpiresAt                                                                            *time.Time
	Grants                                                                               []policy.Subject
}

// ExternalChange carries the source binding and status recorded with a policy change.
type ExternalChange struct {
	Change
	Status                                                          policy.Status
	SourceID, ExternalDocumentID, IdentityNamespace, SourceRevision string
}

// ExternalAuditWriter records an external policy change in the caller's transaction.
type ExternalAuditWriter func(*gorm.DB, ExternalChange) error

// ExternalTarget is the server-owned source association and current version.
// It must never be reconstructed from editable document metadata.
type ExternalTarget struct {
	TenantID                                                                      int64
	KnowledgeBaseID, KnowledgeID, SourceID, ExternalDocumentID, IdentityNamespace string
	Version                                                                       int64
}

// ExternalTargetsForSource snapshots the versions of live policies for one
// source before the connector reads its inventory. Later failures may only
// invalidate the versions observed here.
func (s *Store) ExternalTargetsForSource(
	ctx context.Context,
	tenant int64,
	kb, source string,
) ([]ExternalTarget, error) {
	if s == nil || s.db == nil || ctx == nil || !validDocument(tenant, kb) || !cleanExternal(source) {
		return nil, ErrInvalid
	}
	var targets []ExternalTarget
	err := s.db.WithContext(ctx).Table("acl_external_bindings AS b").
		Select(
			"b.tenant_id, b.knowledge_base_id,"+
				" b.knowledge_id, b.source_id, b.external_document_id, b.identity_namespace, p.version",
		).
		Joins(
			"JOIN knowledges k ON "+
				"k.tenant_id = b.tenant_id AND k.id = b.knowledge_id AND k.knowledge_base_id = b.knowledge_base_id",
		).
		Joins(
			"JOIN acl_document_policies "+
				"p ON p.tenant_id = b.tenant_id AND p.knowledge_id = b.knowledge_id AND p.source_id = b.source_id",
		).
		Where("b.tenant_id = ? AND b.knowledge_base_id = ? AND b.source_id = ?", tenant, kb, source).
		Where("k.deleted_at IS NULL AND k.acl_protected AND p.mode = ? AND p.status <> ?", policy.External, "error").
		Order("b.knowledge_id").Find(&targets).Error
	return targets, err
}

// ExternalTarget reads an existing, validated external policy and its binding.
// A later update still checks the captured version and all binding fields.
func (s *Store) ExternalTarget(ctx context.Context, tenant int64, kb, knowledge string) (ExternalTarget, error) {
	if s == nil || s.db == nil || ctx == nil {
		return ExternalTarget{}, ErrInvalid
	}
	state, err := s.LookupInKnowledgeBase(ctx, tenant, knowledge, kb)
	if err != nil {
		return ExternalTarget{}, err
	}
	if state.Policy == nil || state.Policy.Mode != policy.External || !state.Protected {
		return ExternalTarget{}, ErrExternalManaged
	}
	var binding externalBinding
	if err := s.db.WithContext(ctx).Table("acl_external_bindings").Where(
		"tenant_id=? AND knowledge_id=? AND knowledge_base_id=?",
		tenant,
		knowledge,
		kb,
	).Take(&binding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ExternalTarget{}, ErrPolicyInconsistent
		}
		return ExternalTarget{}, err
	}
	if binding.SourceID != state.Policy.SourceID || !cleanExternal(binding.SourceID) ||
		!cleanExternal(binding.ExternalDocumentID) ||
		!cleanExternal(binding.IdentityNamespace) {
		return ExternalTarget{}, ErrPolicyInconsistent
	}
	return ExternalTarget{
		TenantID:           tenant,
		KnowledgeBaseID:    kb,
		KnowledgeID:        knowledge,
		SourceID:           binding.SourceID,
		ExternalDocumentID: binding.ExternalDocumentID,
		IdentityNamespace:  binding.IdentityNamespace,
		Version:            state.Version,
	}, nil
}

type externalBinding struct {
	TenantID                                                                      int64
	KnowledgeID, KnowledgeBaseID, SourceID, ExternalDocumentID, IdentityNamespace string
}

func cleanExternal(s string) bool { return s != "" && strings.TrimSpace(s) == s }

// UpdateExternal atomically binds a trusted source and changes the policy,
// grants, protection marker and audit record. expectedVersion is captured when
// a sync job is scheduled, preventing a late job from overwriting a newer one.
func (s *Store) UpdateExternal(ctx context.Context, req ExternalUpdate, audit ExternalAuditWriter) (int64, error) {
	if s == nil || s.db == nil || ctx == nil || audit == nil || !validDocument(req.TenantID, req.KnowledgeID) ||
		!validDocument(req.TenantID, req.KnowledgeBaseID) || req.ExpectedVersion < 0 ||
		!cleanExternal(req.SourceID) || !cleanExternal(req.ExternalDocumentID) ||
		!cleanExternal(req.IdentityNamespace) || !cleanExternal(req.Actor) ||
		len(req.Grants) > 1000 || !validGrants(req.Grants) {
		return 0, ErrInvalid
	}
	switch req.Status {
	case policy.Pending, policy.Status("error"):
		if len(req.Grants) > 0 || req.ExpiresAt != nil {
			return 0, ErrInvalid
		}
	case policy.Active:
		if !cleanExternal(req.SourceRevision) || req.ExpiresAt == nil || !req.ExpiresAt.After(time.Now()) {
			return 0, ErrInvalid
		}
	default:
		return 0, ErrInvalid
	}
	for _, g := range req.Grants {
		if (g.Type != policy.ExternalUser && g.Type != policy.ExternalGroup && g.Type != policy.ExternalOrg) ||
			g.Namespace != req.IdentityNamespace {
			return 0, ErrInvalid
		}
	}
	var version int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var doc knowledgeRow
		err := tx.Table("knowledges").Select("acl_protected").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(
				"tenant_id=? AND id=? AND knowledge_base_id=? AND deleted_at IS NULL",
				req.TenantID,
				req.KnowledgeID,
				req.KnowledgeBaseID,
			).
			Take(&doc).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := guardPolicyWriteDuringCopy(tx, req.TenantID, req.KnowledgeBaseID); err != nil {
			return err
		}
		var current policyRow
		err = tx.Table("acl_document_policies").
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id=? AND knowledge_id=?", req.TenantID, req.KnowledgeID).
			Take(&current).
			Error
		missing := errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && !missing {
			return err
		}
		if missing && doc.ACLProtected {
			return ErrPolicyMissing
		}
		if !missing &&
			((current.Mode == policy.Inherit && doc.ACLProtected) ||
				(current.Mode != policy.Inherit && !doc.ACLProtected)) {
			return ErrPolicyInconsistent
		}
		if (missing && req.ExpectedVersion != 0) || (!missing && current.Version != req.ExpectedVersion) ||
			(!missing && current.Version == math.MaxInt64) {
			return ErrConflict
		}
		if !missing && current.Mode != policy.Inherit && current.Mode != policy.External {
			return ErrExternalManaged
		}
		var binding externalBinding
		err = tx.Table("acl_external_bindings").
			Where("tenant_id=? AND knowledge_id=?", req.TenantID, req.KnowledgeID).
			Take(&binding).
			Error
		unbound := errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && !unbound {
			return err
		}
		if unbound {
			if (!missing && current.Mode == policy.External) || req.Status != policy.Pending {
				return ErrExternalManaged
			}
			row := map[string]any{
				"tenant_id":            req.TenantID,
				"knowledge_id":         req.KnowledgeID,
				"knowledge_base_id":    req.KnowledgeBaseID,
				"source_id":            req.SourceID,
				"external_document_id": req.ExternalDocumentID,
				"identity_namespace":   req.IdentityNamespace,
			}
			if err := tx.Table("acl_external_bindings").Create(row).Error; err != nil {
				return err
			}
		} else if binding.KnowledgeBaseID != req.KnowledgeBaseID || binding.SourceID != req.SourceID ||
			binding.ExternalDocumentID != req.ExternalDocumentID ||
			binding.IdentityNamespace != req.IdentityNamespace ||
			missing || current.Mode != policy.External || current.SourceID != req.SourceID {
			return ErrExternalManaged
		}
		var old []grantRow
		if !missing {
			if err := tx.Table("acl_document_grants").
				Where("tenant_id=? AND knowledge_id=?", req.TenantID, req.KnowledgeID).Find(&old).Error; err != nil {
				return err
			}
		}
		version = 1
		previous := policy.Inherit
		if !missing {
			version = current.Version + 1
			previous = current.Mode
		}
		values := map[string]any{
			"tenant_id":       req.TenantID,
			"knowledge_id":    req.KnowledgeID,
			"mode":            policy.External,
			"status":          req.Status,
			"source_id":       req.SourceID,
			"source_revision": req.SourceRevision,
			"version":         version,
			"synced_at":       time.Now(),
			"expires_at":      req.ExpiresAt,
			"updated_at":      time.Now(),
		}
		if missing {
			if err := tx.Table("acl_document_policies").Create(values).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Table(
				"acl_document_policies",
			).Where("tenant_id=? AND knowledge_id=?", req.TenantID, req.KnowledgeID).Updates(values).Error; err != nil {
				return err
			}
			if err := tx.Where("tenant_id=? AND knowledge_id=?", req.TenantID, req.KnowledgeID).
				Delete(&grantRow{}).Error; err != nil {
				return err
			}
		}
		for _, g := range req.Grants {
			if err := tx.Table("acl_document_grants").Create(map[string]any{
				"tenant_id":          req.TenantID,
				"knowledge_id":       req.KnowledgeID,
				"subject_type":       g.Type,
				"subject_id":         g.ID,
				"identity_namespace": g.Namespace,
				"created_by":         req.Actor,
			}).Error; err != nil {
				return err
			}
		}
		prior := make([]policy.Subject, 0, len(old))
		for _, g := range old {
			prior = append(prior, policy.Subject{Type: g.SubjectType, ID: g.SubjectID, Namespace: g.IdentityNamespace})
		}
		return audit(
			tx,
			ExternalChange{
				Change: Change{
					TenantID:        req.TenantID,
					KnowledgeBaseID: req.KnowledgeBaseID,
					KnowledgeID:     req.KnowledgeID,
					Actor:           req.Actor,
					PreviousMode:    previous,
					Mode:            policy.External,
					Version:         version,
					PreviousGrants:  prior,
					Grants:          append([]policy.Subject(nil), req.Grants...),
				},
				Status:             req.Status,
				SourceID:           req.SourceID,
				ExternalDocumentID: req.ExternalDocumentID,
				IdentityNamespace:  req.IdentityNamespace,
				SourceRevision:     req.SourceRevision,
			},
		)
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

// validateExternalState rejects broken source bindings before permission
// evaluation, including mismatched namespaces in persisted grants.
func validateExternalState(kb string, p policyRow, grants []grantRow, binding *externalBinding) error {
	if p.Mode != policy.External {
		return nil
	}
	if binding == nil || binding.TenantID != p.TenantID || binding.KnowledgeID != p.KnowledgeID ||
		binding.KnowledgeBaseID != kb || binding.SourceID != p.SourceID ||
		!cleanExternal(
			binding.SourceID,
		) || !cleanExternal(binding.ExternalDocumentID) || !cleanExternal(binding.IdentityNamespace) {
		return ErrPolicyInconsistent
	}
	for _, g := range grants {
		if (g.SubjectType != policy.ExternalUser && g.SubjectType != policy.ExternalGroup &&
			g.SubjectType != policy.ExternalOrg) ||
			g.IdentityNamespace != binding.IdentityNamespace ||
			!cleanExternal(g.SubjectID) {
			return ErrPolicyInconsistent
		}
	}
	return nil
}
