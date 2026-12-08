package types

import (
	"strings"

	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
)

// LocalOriginalDocumentID recognizes the exact unwrapped locator produced by
// the local uploader. Its namespace identifies the uploading document.
func LocalOriginalDocumentID(physical string, tenantID uint64) string {
	if !strings.HasPrefix(physical, "local://") || !secutils.IsLocalKnowledgeOriginal(physical, tenantID) {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(physical, "local://"), "/")
	id, err := uuid.Parse(parts[1])
	if err != nil || id.String() != parts[1] {
		return ""
	}
	return parts[1]
}

// WrappedLocalOriginal verifies the canonical syntax only. The caller must
// check the backend and the uploading document against persisted records.
func WrappedLocalOriginal(physical string, tenantID uint64) (backendID, documentID string) {
	backendID, inner, ok := ParseStorageBackendPath(physical)
	if !ok || BuildStorageBackendPath(backendID, inner) != physical {
		return "", ""
	}
	documentID = LocalOriginalDocumentID(inner, tenantID)
	if documentID == "" {
		return "", ""
	}
	return backendID, documentID
}
