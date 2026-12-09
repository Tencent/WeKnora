package externalsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

const maxReferenceManifestBytes = 4 << 20

type referenceEntry struct {
	TenantID           int64     `json:"tenant_id"`
	KnowledgeBaseID    string    `json:"knowledge_base_id"`
	SourceID           string    `json:"source_id"`
	ExternalDocumentID string    `json:"external_document_id"`
	IdentityNamespace  string    `json:"identity_namespace"`
	FileName           string    `json:"file_name"`
	Content            string    `json:"content"`
	SourceRevision     string    `json:"source_revision"`
	ExpiresAt          time.Time `json:"expires_at"`
	Subjects           []struct {
		Type policy.SubjectType `json:"type"`
		ID   string             `json:"id"`
	} `json:"subjects"`
}

// ReferenceDocument carries trusted content and its external binding. Grants
// are resolved separately by ReferenceProvider after the document is bound.
type ReferenceDocument struct {
	ExternalID string
	Namespace  string
	FileName   string
	Content    string
}

// ReferenceDocuments selects the inventory for a persisted data source.
func ReferenceDocuments(path string, tenant int64, kb, source string) ([]ReferenceDocument, error) {
	entries, err := readReferenceManifest(path)
	if err != nil {
		return nil, err
	}
	var documents []ReferenceDocument
	seen := make(map[string]struct{})
	for _, entry := range entries {
		if entry.TenantID != tenant || entry.KnowledgeBaseID != kb || entry.SourceID != source {
			continue
		}
		if _, duplicate := seen[entry.ExternalDocumentID]; duplicate {
			return nil, errors.New("ambiguous reference document")
		}
		extension := strings.ToLower(filepath.Ext(entry.FileName))
		if strings.TrimSpace(entry.ExternalDocumentID) == "" ||
			strings.TrimSpace(entry.ExternalDocumentID) != entry.ExternalDocumentID ||
			strings.TrimSpace(entry.IdentityNamespace) == "" ||
			strings.TrimSpace(entry.IdentityNamespace) != entry.IdentityNamespace ||
			strings.TrimSpace(entry.FileName) != entry.FileName || strings.ContainsAny(entry.FileName, "/\\\x00") ||
			(extension != ".md" && extension != ".txt") || strings.TrimSpace(entry.Content) == "" {
			return nil, errors.New("invalid reference document")
		}
		seen[entry.ExternalDocumentID] = struct{}{}
		documents = append(documents, ReferenceDocument{
			ExternalID: entry.ExternalDocumentID, Namespace: entry.IdentityNamespace,
			FileName: entry.FileName, Content: entry.Content,
		})
	}
	if len(documents) == 0 {
		return nil, errors.New("reference source has no configured documents")
	}
	return documents, nil
}

// ReferenceProvider reads ACLs from a deployment-owned local manifest. Only
// server configuration may supply the path. Refreshes read the current file.
func ReferenceProvider(path string) ProviderFunc {
	return referenceProvider(path, nil)
}

// ReferenceProviderForContent ensures the refreshed policy still describes
// the exact reference content selected by the native sync task.
func ReferenceProviderForContent(path, fileName, content string) ProviderFunc {
	return referenceProvider(path, func(entry referenceEntry) bool {
		return entry.FileName == fileName && entry.Content == content
	})
}

func referenceProvider(path string, matches func(referenceEntry) bool) ProviderFunc {
	return func(ctx context.Context, target store.ExternalTarget) (Result, error) {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		entries, err := readReferenceManifest(path)
		if err != nil {
			return Result{}, err
		}
		var entry *referenceEntry
		for i := range entries {
			candidate := &entries[i]
			if candidate.TenantID != target.TenantID || candidate.KnowledgeBaseID != target.KnowledgeBaseID ||
				candidate.SourceID != target.SourceID || candidate.ExternalDocumentID != target.ExternalDocumentID {
				continue
			}
			if entry != nil {
				return Result{}, errors.New("ambiguous ACL reference entry")
			}
			entry = candidate
		}
		if entry == nil || entry.IdentityNamespace != target.IdentityNamespace {
			return Result{}, errors.New("ACL reference entry does not match source binding")
		}
		if matches != nil && !matches(*entry) {
			return Result{}, errors.New("reference content changed during ACL sync")
		}
		if strings.TrimSpace(entry.SourceRevision) == "" || entry.Subjects == nil ||
			!entry.ExpiresAt.After(time.Now()) {
			return Result{}, errors.New("ACL reference entry lacks current permissions")
		}
		subjects := make([]policy.Subject, 0, len(entry.Subjects))
		for _, subject := range entry.Subjects {
			switch subject.Type {
			case policy.ExternalUser, policy.ExternalGroup, policy.ExternalOrg:
			default:
				return Result{}, errors.New("invalid ACL reference subject type")
			}
			if subject.ID == "" || strings.TrimSpace(subject.ID) != subject.ID {
				return Result{}, errors.New("invalid ACL reference subject ID")
			}
			subjects = append(
				subjects,
				policy.Subject{Type: subject.Type, ID: subject.ID, Namespace: target.IdentityNamespace},
			)
		}
		return Result{Revision: entry.SourceRevision, ExpiresAt: entry.ExpiresAt, Subjects: subjects}, ctx.Err()
	}
}

func readReferenceManifest(path string) ([]referenceEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open ACL reference manifest: %w", err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxReferenceManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read ACL reference manifest: %w", err)
	}
	if len(data) > maxReferenceManifestBytes {
		return nil, errors.New("ACL reference manifest exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var entries []referenceEntry
	if err := decoder.Decode(&entries); err != nil {
		return nil, fmt.Errorf("decode ACL reference manifest: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("unexpected data after ACL reference manifest")
	}
	return entries, nil
}
