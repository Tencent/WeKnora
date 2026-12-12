package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"gorm.io/gorm"
)

// DocumentState is an ACL snapshot for one native knowledge record.
type DocumentState struct {
	KnowledgeID string
	FolderPath  string
	State
}

type scopeKnowledgeRow struct {
	ID           string
	FolderPath   string
	ACLProtected bool `gorm:"column:acl_protected"`
}

// ListForKnowledgeBase reads all document ACL states from a single snapshot.
// The caller must independently check native knowledge-base permission.
func (s *Store) ListForKnowledgeBase(
	ctx context.Context,
	tenant int64,
	knowledgeBaseID string,
) ([]DocumentState, error) {
	return s.listForKnowledgeBase(ctx, tenant, knowledgeBaseID, nil, false)
}

// ListForReadScope excludes documents with unusable external bindings while
// keeping other documents in the same snapshot available to the caller.
func (s *Store) ListForReadScope(ctx context.Context, tenant int64, knowledgeBaseID string) ([]DocumentState, error) {
	return s.listForKnowledgeBase(ctx, tenant, knowledgeBaseID, nil, true)
}

// ListByKnowledgeIDs reads a fresh snapshot restricted to the recalled
// documents. Missing, moved, or invalid external documents are omitted.
func (s *Store) ListByKnowledgeIDs(
	ctx context.Context,
	tenant int64,
	knowledgeBaseID string,
	ids []string,
) ([]DocumentState, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	for _, id := range ids {
		if !validDocument(tenant, id) {
			return nil, ErrInvalid
		}
	}
	return s.listForKnowledgeBase(ctx, tenant, knowledgeBaseID, ids, true)
}

func (s *Store) listForKnowledgeBase(
	ctx context.Context,
	tenant int64,
	knowledgeBaseID string,
	ids []string,
	readScope bool,
) ([]DocumentState, error) {
	if !validDocument(tenant, knowledgeBaseID) || strings.TrimSpace(knowledgeBaseID) == "" {
		return nil, ErrInvalid
	}
	var documents []DocumentState
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		withinScope := func(query *gorm.DB) *gorm.DB {
			query = query.Where(
				"k.tenant_id = ? AND k.knowledge_base_id = ? AND k.deleted_at IS NULL",
				tenant,
				knowledgeBaseID,
			)
			if len(ids) > 0 {
				query = query.Where("k.id IN ?", ids)
			}
			return query
		}
		var ks []scopeKnowledgeRow
		columns := "k.id, k.folder_path, k.acl_protected"
		if IsNativeSQLite(s.db) {
			columns = "k.id, k.folder_path"
		}
		if err := withinScope(tx.Table("knowledges AS k").Select(columns)).Order("k.id").Find(&ks).Error; err != nil {
			return err
		}
		documents = make([]DocumentState, len(ks))
		byID := make(map[string]int, len(ks))
		for i, k := range ks {
			documents[i] = DocumentState{
				KnowledgeID: k.ID,
				FolderPath:  k.FolderPath,
				State:       State{Protected: k.ACLProtected},
			}
			byID[k.ID] = i
		}
		if IsNativeSQLite(s.db) {
			return nil
		}
		var policies []policyRow
		if err := withinScope(tx.Table("acl_document_policies AS p").Select("p.*").Joins(
			"JOIN knowledges AS k ON k.tenant_id = p.tenant_id AND k.id = p.knowledge_id",
		)).Find(&policies).Error; err != nil {
			return err
		}
		for _, p := range policies {
			i, ok := byID[p.KnowledgeID]
			if !ok {
				return ErrInvalid
			}
			documents[i].Version = p.Version
			documents[i].Policy = &policy.Policy{
				Mode:           p.Mode,
				Status:         p.Status,
				SourceID:       p.SourceID,
				SourceRevision: p.SourceRevision,
				ExpiresAt:      p.ExpiresAt,
			}
		}
		var grants []grantRow
		if err := withinScope(tx.Table("acl_document_grants AS g").Select("g.*").Joins(
			"JOIN knowledges AS k ON k.tenant_id = g.tenant_id AND k.id = g.knowledge_id",
		)).Find(&grants).Error; err != nil {
			return err
		}
		for _, grant := range grants {
			i, ok := byID[grant.KnowledgeID]
			if !ok || documents[i].Policy == nil {
				return ErrInvalid
			}
			documents[i].Policy.Grants = append(
				documents[i].Policy.Grants,
				policy.Subject{Type: grant.SubjectType, ID: grant.SubjectID, Namespace: grant.IdentityNamespace},
			)
		}
		var bindings []externalBinding
		if err := withinScope(tx.Table("acl_external_bindings AS b").Select("b.*").Joins(
			"JOIN knowledges AS k ON k.tenant_id=b.tenant_id AND k.id=b.knowledge_id",
		)).Find(&bindings).Error; err != nil {
			return err
		}
		byBinding := make(map[string]externalBinding, len(bindings))
		for _, binding := range bindings {
			byBinding[binding.KnowledgeID] = binding
		}
		byGrant := make(map[string][]grantRow)
		for _, grant := range grants {
			byGrant[grant.KnowledgeID] = append(byGrant[grant.KnowledgeID], grant)
		}
		var unusable map[string]bool
		for _, p := range policies {
			if p.Mode != policy.External {
				continue
			}
			binding := byBinding[p.KnowledgeID]
			if err := validateExternalState(knowledgeBaseID, p, byGrant[p.KnowledgeID], &binding); err != nil {
				if !readScope {
					return err
				}
				if unusable == nil {
					unusable = make(map[string]bool)
				}
				unusable[p.KnowledgeID] = true
			}
		}
		if len(unusable) != 0 {
			documents = slices.DeleteFunc(documents, func(doc DocumentState) bool {
				return unusable[doc.KnowledgeID]
			})
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return documents, nil
}
