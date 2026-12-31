package utils

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// presignPath is the URL path for presigned file access.
	presignPath = "/api/v1/files/presigned"
	// presignDefaultTTL is the default validity period for presigned URLs.
	// Kept short because the HMAC key alone authorizes cross-tenant access —
	// a leaked URL should expire before it can be widely abused. IM clients
	// typically fetch and cache images within seconds of receipt.
	presignDefaultTTL = 2 * time.Hour
)

// SystemHMACKey returns the deployment-wide HMAC key derived from
// SYSTEM_SIGNING_KEY (falling back to SYSTEM_AES_KEY for existing deployments),
// or nil when unset, too short, or a known example value.
// Callers must treat nil as "this deployment cannot sign", not as an empty key.
func SystemHMACKey() []byte {
	key := os.Getenv("SYSTEM_SIGNING_KEY")
	if key == "" {
		key = os.Getenv("SYSTEM_AES_KEY")
	}
	if len(key) < 16 || key == "weknora-system-aes-key-32bytes!!" || key == "your-32-byte-long-encryption-key!" {
		return nil
	}
	return []byte(key)
}

// getPresignKey returns the HMAC key derived from SYSTEM_AES_KEY.
// Returns nil if the key is not configured or invalid.
func getPresignKey() []byte {
	return SystemHMACKey()
}

// signPayload computes HMAC-SHA256 over the canonical payload string.
func signPayload(key []byte, filePath string, tenantID uint64, expires int64) string {
	payload := fmt.Sprintf("file_path=%s&tenant_id=%d&expires=%d", filePath, tenantID, expires)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignFileURL generates a presigned HTTP URL for accessing a storage file.
// baseURL is the external URL of the WeKnora instance (e.g. "https://weknora.example.com").
// filePath is the provider:// storage path (e.g. "local://1/abc/img.png").
// tenantID identifies the tenant that owns the file.
// ttl is how long the URL remains valid (0 uses the default presignDefaultTTL).
//
// Returns ("", error) if the signing key is not configured.
func SignFileURL(baseURL, filePath string, tenantID uint64, ttl time.Duration) (string, error) {
	key := getPresignKey()
	if key == nil {
		return "", fmt.Errorf("presign: SYSTEM_AES_KEY not configured")
	}
	if !ValidSignedStoragePath(filePath, tenantID) {
		return "", fmt.Errorf("presign: invalid storage path or owner")
	}
	if ttl <= 0 {
		ttl = presignDefaultTTL
	}
	expires := time.Now().Add(ttl).Unix()
	sig := signPayload(key, filePath, tenantID, expires)

	u, err := url.Parse(strings.TrimRight(baseURL, "/") + presignPath)
	if err != nil {
		return "", fmt.Errorf("presign: invalid base URL: %w", err)
	}
	q := u.Query()
	q.Set("file_path", filePath)
	q.Set("tenant_id", strconv.FormatUint(tenantID, 10))
	q.Set("expires", strconv.FormatInt(expires, 10))
	q.Set("sig", sig)
	u.RawQuery = q.Encode()

	return u.String(), nil
}

// VerifyFileURLSig checks the HMAC signature and expiry of a presigned URL.
// Returns true only if the signature is valid and the URL has not expired.
func VerifyFileURLSig(filePath string, tenantID uint64, expiresStr, sig string) bool {
	key := getPresignKey()
	if key == nil || !ValidSignedStoragePath(filePath, tenantID) {
		return false
	}

	expires, err := strconv.ParseInt(expiresStr, 10, 64)
	if err != nil {
		return false
	}

	// Check expiry.
	if time.Now().Unix() > expires {
		return false
	}

	// Verify signature.
	expected := signPayload(key, filePath, tenantID, expires)
	return hmac.Equal([]byte(expected), []byte(sig))
}

// kbScopedExportsSegment is the only storage prefix served by the KB-scoped
// file proxy. Embedded wiki/chunk images land under exports/; raw knowledge
// uploads use {tenant}/{knowledgeID}/... and are served via
// /knowledge/{id}/download instead.
const kbScopedExportsSegment = "exports"

// ValidateStoragePathTenant ensures the tenant segment embedded in a provider://
// storage path matches the authenticated caller's tenant. Cross-tenant access
// for arbitrary tenant paths uses /api/v1/files/presigned with an HMAC bound to
// the resource owner; KB-scoped shared rendering uses ValidateKBScopedStoragePath.
func ValidateStoragePathTenant(filePath string, tenantID uint64) error {
	pathTenant := ParseTenantIDFromStoragePath(filePath)
	if pathTenant == 0 {
		return fmt.Errorf("storage path has no tenant segment")
	}
	if pathTenant != tenantID {
		return fmt.Errorf("storage path workspace mismatch")
	}
	return nil
}

// ValidateKBScopedStoragePath is used by GET /knowledge-bases/:id/files. It
// requires the path to belong to the KB owner tenant and to live under the
// exports/ namespace used for embedded images (SaveBytes / multimodal output).
// This prevents borrowers with shared-KB read access from using the proxy to
// fetch arbitrary owner-tenant objects such as raw knowledge uploads.
func ValidateKBScopedStoragePath(filePath string, tenantID uint64) error {
	if err := ValidateStoragePathTenant(filePath, tenantID); err != nil {
		return err
	}
	if _, exports := storageTenant(filePath); !exports {
		return fmt.Errorf("storage path is outside KB-scoped exports namespace")
	}
	return nil
}

// SplitStorageBackendPath is shared by storage resolution and authorization.
// A malformed wrapper must never be interpreted as a provider path.
func SplitStorageBackendPath(path string) (backendID, providerPath string, ok bool) {
	rest, ok := strings.CutPrefix(path, "storage://")
	if !ok {
		return "", "", false
	}
	id, inner, ok := strings.Cut(rest, "/")
	if !ok || strings.TrimSpace(id) == "" || inner == "" {
		return "", "", false
	}
	return id, inner, true
}

// Only accept canonical paths at an authorization boundary. The local driver
// also reads historical paths, normalizing slashes and stripping a backend
// prefix. Never let that compatibility behavior change the authorized owner.
func storagePathParts(path string) (string, []string) {
	if path != strings.TrimSpace(path) || strings.ContainsAny(path, "\\\x00") {
		return "", nil
	}
	if id, inner, ok := SplitStorageBackendPath(path); ok {
		if id == "." || id == ".." || id != strings.TrimSpace(id) || strings.Contains(id, ":") {
			return "", nil
		}
		path = inner
	}
	provider, rest, ok := strings.Cut(path, "://")
	if !ok || strings.Contains(rest, "://") {
		return "", nil
	}
	switch provider {
	case "local", "minio", "s3", "cos", "tos", "oss", "ks3", "obs", "dummy":
	default:
		return "", nil
	}
	parts := strings.Split(rest, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", nil
		}
	}
	return provider, parts
}

// Cloud keys may have a bucket, region or prefix before the tenant. Local
// paths always start with the tenant and must name an object below it.
func storageTenant(path string) (uint64, bool) {
	provider, parts := storagePathParts(path)
	for i, part := range parts {
		if id, err := strconv.ParseUint(part, 10, 64); err == nil {
			if i+1 == len(parts) {
				return 0, false
			}
			exports := parts[i+1] == kbScopedExportsSegment ||
				(provider == "oss" && i > 0 && parts[i-1] == kbScopedExportsSegment)
			return id, exports
		}
		if provider == "local" {
			break
		}
	}
	return 0, false
}

// ParseTenantIDFromStoragePath returns zero for ambiguous or unscoped paths.
// Cloud paths with numeric bucket names should use catalog ownership instead.
func ParseTenantIDFromStoragePath(filePath string) uint64 {
	id, _ := storageTenant(filePath)
	return id
}

// ValidSignedStoragePath checks a catalog-owned object before signing.
// Signed cloud objects may use catalog ownership independent of the key
// layout. Local objects must always agree with their physical tenant directory.
func ValidSignedStoragePath(path string, tenantID uint64) bool {
	provider, _ := storagePathParts(path)
	return tenantID != 0 && provider != "" && (provider != "local" || ParseTenantIDFromStoragePath(path) == tenantID)
}
