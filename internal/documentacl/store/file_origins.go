package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// FileDocument is a live document explicitly linked to a stored object.
type FileDocument struct {
	ID              string `gorm:"column:id"`
	KnowledgeBaseID string `gorm:"column:knowledge_base_id"`
}

// RecordedOrigins describes observed links, not proof that historical links
// were fully recorded. A caller must also establish provenance completeness
// before granting file access. Unresolved indicates a known gap or mismatch.
type RecordedOrigins struct {
	Documents  []FileDocument
	Unresolved bool
}

type fileResource struct {
	ID           string
	Handle       string
	TenantID     int64
	PhysicalPath string
	State        string
	DeletedAt    gorm.DeletedAt
}
type fileBinding struct {
	ResourceID string
	TenantID   int64
	OwnerType  string
	OwnerID    string
}

// WithLocalFileRoot configures the root used to recognize historical local
// paths. Backend-qualified file paths keep their explicit backend identity.
func (s *Store) WithLocalFileRoot(root string) *Store {
	if root == "" {
		return s
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return s
	}
	return &Store{
		db: s.db, localFileRoot: absoluteRoot, localPrefix: strings.Trim(filepath.Clean(root), "/") + "/",
	}
}

func (s *Store) filePathAliases(tenant int64, value string) ([]string, bool) {
	paths := []string{value}
	if !filepath.IsAbs(s.localFileRoot) || strings.ContainsAny(value, "\\\x00") {
		return paths, false
	}
	root := filepath.Clean(s.localFileRoot)
	var relative string
	switch {
	case strings.HasPrefix(value, "local:"):
		relative = strings.TrimLeft(strings.TrimPrefix(value, "local:"), "/")
	case filepath.IsAbs(value):
		var err error
		relative, err = filepath.Rel(root, value)
		if err != nil || filepath.Join(root, relative) != value {
			return paths, false
		}
	case !strings.Contains(value, ":"):
		relative = strings.TrimPrefix(value, s.localPrefix)
	default:
		return paths, false
	}
	if relative != filepath.Clean(relative) {
		return paths, false
	}
	owner, _, hasObject := strings.Cut(relative, "/")
	if !hasObject {
		return paths, false
	}
	ownerTenant, err := strconv.ParseInt(owner, 10, 64)
	if err != nil || ownerTenant <= 0 {
		return paths, false
	}
	if ownerTenant != tenant {
		return paths, true
	}
	return append(paths, filepath.Join(root, relative), s.localPrefix+relative, relative,
		"local://"+relative, "local:/"+relative), false
}

// RecordedFileOrigins resolves explicit document file paths and resource
// bindings in one database snapshot. An unrecognized binding, stale owner,
// other-tenant binding, inactive resource, or absent origin is unresolved.
// Older resources may lack bindings; this method alone cannot certify that
// the observed documents are the complete set of origins.
func (s *Store) RecordedFileOrigins(ctx context.Context, tenant int64, path string) (RecordedOrigins, error) {
	if s == nil || s.db == nil || ctx == nil || tenant <= 0 || strings.TrimSpace(path) == "" ||
		strings.TrimSpace(path) != path {
		return RecordedOrigins{}, ErrInvalid
	}
	out := RecordedOrigins{Documents: []FileDocument{}}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		paths, wrongTenant := s.filePathAliases(tenant, path)
		out.Unresolved = wrongTenant
		var resources []fileResource
		query := tx.Unscoped().Table("resources")
		if strings.HasPrefix(path, "resource://") {
			handle := strings.TrimPrefix(path, "resource://")
			if handle == "" || strings.Contains(handle, "/") {
				return ErrInvalid
			}
			query = query.Where("handle = ?", handle)
		} else {
			query = query.Where("physical_path IN ?", paths)
		}
		if err := query.Find(&resources).Error; err != nil {
			return err
		}
		if strings.HasPrefix(path, "resource://") && len(resources) == 0 {
			out.Unresolved = true
		}
		resourceIDs := make([]string, 0, len(resources))
		for _, r := range resources {
			if r.TenantID != tenant || r.State != "active" || r.DeletedAt.Valid || r.ID == "" || r.Handle == "" ||
				r.PhysicalPath == "" {
				out.Unresolved = true
				continue
			}
			aliases, wrongTenant := s.filePathAliases(tenant, r.PhysicalPath)
			if wrongTenant {
				out.Unresolved = true
				continue
			}
			resourceIDs = append(resourceIDs, r.ID)
			paths = append(paths, "resource://"+r.Handle)
			paths = append(paths, aliases...)
		}
		// Resource handles can refer to the same physical bytes. Resolve every
		// same-tenant catalog entry sharing those bytes before checking owners.
		if len(resourceIDs) > 0 {
			var related []fileResource
			if err := tx.Unscoped().Table("resources").Where("physical_path IN ?", paths).
				Find(&related).Error; err != nil {
				return err
			}
			seen := make(map[string]bool, len(resourceIDs))
			for _, id := range resourceIDs {
				seen[id] = true
			}
			for _, r := range related {
				if r.TenantID != tenant || r.State != "active" || r.DeletedAt.Valid || r.ID == "" || r.Handle == "" {
					out.Unresolved = true
					continue
				}
				if !seen[r.ID] {
					seen[r.ID] = true
					resourceIDs = append(resourceIDs, r.ID)
					paths = append(paths, "resource://"+r.Handle)
				}
			}
		}
		byID := make(map[string]FileDocument)
		var direct []FileDocument
		if err := liveFileDocuments(tx, tenant).Where("k.file_path IN ?", paths).Find(&direct).Error; err != nil {
			return err
		}
		for _, doc := range direct {
			byID[doc.ID] = doc
		}
		if len(resourceIDs) != 0 {
			var bindings []fileBinding
			if err := tx.Table("resource_bindings").Where("resource_id IN ?", resourceIDs).
				Find(&bindings).Error; err != nil {
				return err
			}
			bound := make(map[string]bool, len(resourceIDs))
			owners := make(map[string]bool)
			for _, b := range bindings {
				bound[b.ResourceID] = true
				if b.TenantID != tenant || b.OwnerType != "knowledge" || b.OwnerID == "" {
					out.Unresolved = true
					continue
				}
				owners[b.OwnerID] = true
			}
			if len(owners) > 0 {
				ids := make([]string, 0, len(owners))
				for id := range owners {
					ids = append(ids, id)
				}
				var docs []FileDocument
				if err := liveFileDocuments(tx, tenant).Where("k.id IN ?", ids).Find(&docs).Error; err != nil {
					return err
				}
				for _, doc := range docs {
					byID[doc.ID] = doc
					delete(owners, doc.ID)
				}
				if len(owners) != 0 {
					out.Unresolved = true
				}
			}
			for _, id := range resourceIDs {
				if !bound[id] {
					out.Unresolved = true
				}
			}
		}
		for _, doc := range byID {
			out.Documents = append(out.Documents, doc)
		}
		sort.Slice(out.Documents, func(i, j int) bool { return out.Documents[i].ID < out.Documents[j].ID })
		if len(out.Documents) == 0 {
			out.Unresolved = true
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return RecordedOrigins{}, err
	}
	return out, nil
}

func liveFileDocuments(tx *gorm.DB, tenant int64) *gorm.DB {
	return tx.Table("knowledges AS k").Select("k.id, k.knowledge_base_id").
		Joins(
			"JOIN knowledge_bases "+
				"AS kb ON kb.id = k.knowledge_base_id AND kb.tenant_id = k.tenant_id AND kb.deleted_at IS NULL",
		).
		Where("k.tenant_id = ? AND k.deleted_at IS NULL", tenant)
}
