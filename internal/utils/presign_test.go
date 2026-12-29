package utils

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignFileURL_RoundTrip(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "weknora-test-aes-key-32bytes!!!")

	baseURL := "https://weknora.example.com"
	filePath := "local://1/abc/img.png"
	var tenantID uint64 = 1

	signed, err := SignFileURL(baseURL, filePath, tenantID, 1*time.Hour)
	require.NoError(t, err)
	assert.Contains(t, signed, "https://weknora.example.com/api/v1/files/presigned")
	assert.Contains(t, signed, "file_path=")
	assert.Contains(t, signed, "tenant_id=1")
	assert.Contains(t, signed, "sig=")
}

func TestSignFileURL_NoKey(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "")

	_, err := SignFileURL("https://example.com", "local://1/img.png", 1, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "SYSTEM_AES_KEY")
}

func TestVerifyFileURLSig_Valid(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "weknora-test-aes-key-32bytes!!!")

	filePath := "local://42/knowledge/img.jpg"
	var tenantID uint64 = 42
	key := getPresignKey()
	require.NotNil(t, key)

	expires := time.Now().Add(1 * time.Hour).Unix()
	sig := signPayload(key, filePath, tenantID, expires)

	assert.True(t, VerifyFileURLSig(filePath, tenantID, strconv.FormatInt(expires, 10), sig))
}

func TestVerifyFileURLSig_Expired(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "weknora-test-aes-key-32bytes!!!")

	filePath := "local://1/img.png"
	var tenantID uint64 = 1
	key := getPresignKey()
	require.NotNil(t, key)

	expires := time.Now().Add(-1 * time.Hour).Unix() // already expired
	sig := signPayload(key, filePath, tenantID, expires)

	assert.False(t, VerifyFileURLSig(filePath, tenantID, strconv.FormatInt(expires, 10), sig))
}

func TestVerifyFileURLSig_Tampered(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "weknora-test-aes-key-32bytes!!!")

	filePath := "local://1/img.png"
	var tenantID uint64 = 1
	key := getPresignKey()
	require.NotNil(t, key)

	expires := time.Now().Add(1 * time.Hour).Unix()
	sig := signPayload(key, filePath, tenantID, expires)
	expiresStr := strconv.FormatInt(expires, 10)

	// Tamper with file path
	assert.False(t, VerifyFileURLSig("local://1/other.png", tenantID, expiresStr, sig))
	// Tamper with tenant ID
	assert.False(t, VerifyFileURLSig(filePath, 999, expiresStr, sig))
	// Tamper with signature
	assert.False(t, VerifyFileURLSig(filePath, tenantID, expiresStr, "deadbeef"))
}

func TestVerifyFileURLSig_NoKey(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "")

	assert.False(t, VerifyFileURLSig("local://1/img.png", 1, "99999999999", "abc"))
}

func TestValidateStoragePathTenant(t *testing.T) {
	assert.NoError(t, ValidateStoragePathTenant("local://42/knowledge/file.pdf", 42))
	assert.Error(t, ValidateStoragePathTenant("local://7/knowledge/file.pdf", 42))
	assert.Error(t, ValidateStoragePathTenant("local://docs/example.txt", 42))
}

func TestValidateKBScopedStoragePath(t *testing.T) {
	const tenantID uint64 = 10008

	assert.NoError(t, ValidateKBScopedStoragePath("local://10008/exports/img.jpg", tenantID))
	assert.NoError(t, ValidateKBScopedStoragePath("minio://bucket/10008/exports/uuid.png", tenantID))
	assert.NoError(t, ValidateKBScopedStoragePath("oss://bucket/exports/10008/uuid.png", tenantID))

	// storage://<backendID>/ wrapped paths must resolve to the same tenant/exports scope.
	assert.NoError(t, ValidateKBScopedStoragePath("storage://backend-a/local://10008/exports/img.jpg", tenantID))
	assert.NoError(t, ValidateKBScopedStoragePath("storage://backend-a/cos://bucket/ap-test/10008/exports/a.png", tenantID))

	assert.Error(t, ValidateKBScopedStoragePath("local://10008/knowledge-id/123.pdf", tenantID))
	assert.Error(t, ValidateKBScopedStoragePath("local://9999/exports/img.jpg", tenantID))
	assert.Error(t, ValidateKBScopedStoragePath("local://10008/other/img.jpg", tenantID))
	assert.Error(t, ValidateKBScopedStoragePath("storage://backend-a/local://9999/exports/img.jpg", tenantID))
}

func TestParseTenantIDFromStoragePath(t *testing.T) {
	tests := []struct {
		path string
		want uint64
	}{
		{"local://1/abc/img.png", 1},
		{"local://42/knowledge/file.pdf", 42},
		{"minio://bucket/1/abc/img.png", 1},
		{"s3://bucket/weknora/1/abc/img.png", 1},
		{"cos://bucket/region/prefix/1/abc/img.png", 1},
		{"tos://bucket/1/abc/img.png", 1},
		{"oss://bucket/weknora/1/abc/img.png", 1},
		{"https://example.com/img.png", 0},
		{"invalid", 0},
		{"local://exports/file.csv", 0},
		{"storage://backend-a/local://1/abc/img.png", 1},
		{"storage://backend-a/cos://bucket/region/prefix/42/abc/img.png", 42},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := ParseTenantIDFromStoragePath(tt.path)
			assert.Equal(t, tt.want, got, "ParseTenantIDFromStoragePath(%q)", tt.path)
		})
	}
}

func TestSystemHMACKeyConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, signingKey, aesKey, want string
	}{
		{
			"signing key takes precedence", "test-signing-key-32-bytes-long!!!!", "legacy-aes-key-32-bytes-long!!!!!",
			"test-signing-key-32-bytes-long!!!!",
		},
		{"legacy fallback", "", "legacy-aes-key-32-bytes-long!!!!!", "legacy-aes-key-32-bytes-long!!!!!"},
		{"invalid explicit key fails closed", "short", "legacy-aes-key-32-bytes-long!!!!!", ""},
		{"no keys", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SYSTEM_SIGNING_KEY", tc.signingKey)
			t.Setenv("SYSTEM_AES_KEY", tc.aesKey)
			require.Equal(t, tc.want, string(SystemHMACKey()))
		})
	}
}

func TestAmbiguousStoragePathsCannotAuthorizeOrSign(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "synthetic-test-signing-key")
	for _, p := range []string{
		"storage:///17/local://23/file", "storage:/17/local://23/file", "storage://a/storage://17/local://23/file",
		"local://17/../23/file", "local://other/17/file", "local://17//file", `local://17/..\23/file`,
		"unknown://17/file", " storage://17/local://23/file",
	} {
		assert.Zero(t, ParseTenantIDFromStoragePath(p), p)
		assert.Error(t, ValidateStoragePathTenant(p, 17), p)
		_, err := SignFileURL("https://example.com", p, 17, time.Hour)
		assert.Error(t, err, p)
		// Even a valid MAC issued before the fix must not revive an ambiguous path.
		expires := time.Now().Add(time.Hour).Unix()
		sig := signPayload(SystemHMACKey(), p, 17, expires)
		assert.False(t, VerifyFileURLSig(p, 17, strconv.FormatInt(expires, 10), sig), p)
	}
	assert.Error(t, ValidateKBScopedStoragePath("local://17/docs/17/exports/file", 17))
}
