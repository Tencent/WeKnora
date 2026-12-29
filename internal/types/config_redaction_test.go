package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebSearchConfigForResponse_MasksSecrets(t *testing.T) {
	cfg := &WebSearchConfig{
		APIKey:   "search-secret",
		ProxyURL: "http://proxy.internal:8080",
	}
	resp := WebSearchConfigForResponse(cfg, true)
	require.NotNil(t, resp)
	assert.Empty(t, resp.APIKey)
	assert.Equal(t, RedactedSecretPlaceholder, resp.ProxyURL)
}

func TestWebSearchConfigForResponse_Unmasked(t *testing.T) {
	cfg := &WebSearchConfig{APIKey: "search-secret", ProxyURL: "http://proxy"}
	resp := WebSearchConfigForResponse(cfg, false)
	require.NotNil(t, resp)
	assert.Equal(t, "search-secret", resp.APIKey)
	assert.Equal(t, "http://proxy", resp.ProxyURL)
}

func TestMergeWebSearchConfigForUpdate_PreservesRedactedSecrets(t *testing.T) {
	existing := &WebSearchConfig{APIKey: "stored-key", ProxyURL: "http://stored"}
	incoming := &WebSearchConfig{
		APIKey:     "",
		ProxyURL:   RedactedSecretPlaceholder,
		MaxResults: 10,
	}
	merged := MergeWebSearchConfigForUpdate(incoming, existing)
	require.NotNil(t, merged)
	assert.Equal(t, "stored-key", merged.APIKey)
	assert.Equal(t, "http://stored", merged.ProxyURL)
	assert.Equal(t, 10, merged.MaxResults)
}

func TestMergeParserEngineConfigForUpdate_PreservesRedactedSecrets(t *testing.T) {
	existing := &ParserEngineConfig{
		MinerUAPIKey:          "mineru-secret",
		MinerUServerAPIKey:    "mineru-server-secret",
		PaddleOCRVLCloudToken: "paddle-secret",
		MinerUEndpoint:        "http://mineru",
	}
	incoming := &ParserEngineConfig{
		MinerUAPIKey:          RedactedSecretPlaceholder,
		MinerUServerAPIKey:    RedactedSecretPlaceholder,
		PaddleOCRVLCloudToken: RedactedSecretPlaceholder,
		MinerUEndpoint:        "http://mineru",
	}
	merged := MergeParserEngineConfigForUpdate(incoming, existing)
	require.NotNil(t, merged)
	assert.Equal(t, "mineru-secret", merged.MinerUAPIKey)
	assert.Equal(t, "mineru-server-secret", merged.MinerUServerAPIKey)
	assert.Equal(t, "paddle-secret", merged.PaddleOCRVLCloudToken)
	assert.Equal(t, "http://mineru", merged.MinerUEndpoint)
}

func TestParserEngineConfigForResponse_MasksMinerUSecrets(t *testing.T) {
	cfg := &ParserEngineConfig{
		MinerUAPIKey:       "mineru-secret",
		MinerUServerAPIKey: "mineru-server-secret",
		MinerUEndpoint:     "http://mineru",
	}
	resp := ParserEngineConfigForResponse(cfg, true)
	require.NotNil(t, resp)
	assert.Equal(t, RedactedSecretPlaceholder, resp.MinerUAPIKey)
	assert.Equal(t, RedactedSecretPlaceholder, resp.MinerUServerAPIKey)
	assert.Equal(t, "http://mineru", resp.MinerUEndpoint)
}

func TestMergeParserEngineConfigForUpdate_PreservesLegacyChatParserRules(t *testing.T) {
	existing := &ParserEngineConfig{
		ChatParserEngineRules: []ParserEngineRule{
			{FileTypes: []string{"pdf"}, Engine: "mineru"},
		},
	}
	incoming := &ParserEngineConfig{
		MinerUEndpoint: "http://mineru-new",
	}
	merged := MergeParserEngineConfigForUpdate(incoming, existing)
	require.NotNil(t, merged)
	require.Len(t, merged.ChatParserEngineRules, 1)
	assert.Equal(t, "mineru", merged.ChatParserEngineRules[0].Engine)
}

func TestMergeStorageEngineConfigForUpdate_PreservesRedactedSecrets(t *testing.T) {
	existing := &StorageEngineConfig{
		DefaultProvider: "minio",
		MinIO: &MinIOEngineConfig{
			AccessKeyID:     "access-id",
			SecretAccessKey: "secret-key",
			BucketName:      "bucket",
		},
	}
	incoming := &StorageEngineConfig{
		DefaultProvider: "minio",
		MinIO: &MinIOEngineConfig{
			AccessKeyID:     RedactedSecretPlaceholder,
			SecretAccessKey: RedactedSecretPlaceholder,
			BucketName:      "bucket-new",
		},
	}
	merged := MergeStorageEngineConfigForUpdate(incoming, existing)
	require.NotNil(t, merged)
	require.NotNil(t, merged.MinIO)
	assert.Equal(t, "access-id", merged.MinIO.AccessKeyID)
	assert.Equal(t, "secret-key", merged.MinIO.SecretAccessKey)
	assert.Equal(t, "bucket-new", merged.MinIO.BucketName)
}

func TestMergeStorageEngineConfigForUpdate_ClearsS3Credentials(t *testing.T) {
	existing := &StorageEngineConfig{
		DefaultProvider: "s3",
		S3: &S3EngineConfig{
			AccessKey:  "stored-access-key",
			SecretKey:  "stored-secret-key",
			Region:     "us-east-1",
			BucketName: "bucket",
		},
	}

	t.Run("empty credentials enable the default credential chain", func(t *testing.T) {
		incoming := &StorageEngineConfig{
			DefaultProvider: "s3",
			S3: &S3EngineConfig{
				AccessKey:  "",
				SecretKey:  "",
				Region:     "us-east-1",
				BucketName: "bucket",
			},
		}
		merged := MergeStorageEngineConfigForUpdate(incoming, existing)
		require.NotNil(t, merged)
		require.NotNil(t, merged.S3)
		assert.Empty(t, merged.S3.AccessKey)
		assert.Empty(t, merged.S3.SecretKey)
	})

	t.Run("redacted placeholders preserve stored credentials", func(t *testing.T) {
		incoming := &StorageEngineConfig{
			DefaultProvider: "s3",
			S3: &S3EngineConfig{
				AccessKey:  RedactedSecretPlaceholder,
				SecretKey:  RedactedSecretPlaceholder,
				Region:     "us-east-1",
				BucketName: "bucket",
			},
		}
		merged := MergeStorageEngineConfigForUpdate(incoming, existing)
		require.NotNil(t, merged)
		require.NotNil(t, merged.S3)
		assert.Equal(t, "stored-access-key", merged.S3.AccessKey)
		assert.Equal(t, "stored-secret-key", merged.S3.SecretKey)
	})
}

func TestParserEngineConfigForResponse_NilSafe(t *testing.T) {
	assert.Nil(t, ParserEngineConfigForResponse(nil, true))
}

func TestStorageEngineConfigForResponse_NilSafe(t *testing.T) {
	assert.Nil(t, StorageEngineConfigForResponse(nil, true))
}

func TestMergeParserEngineConfigBindsServerKeyToEndpoint(t *testing.T) {
	prev := &ParserEngineConfig{
		MinerUEndpoint: "https://parser.example/api/", MinerUServerAPIKey: "server", MinerUAPIKey: "cloud",
	}
	for _, tc := range []struct{ endpoint, key, want string }{
		{"https://parser.example/api", RedactedSecretPlaceholder, "server"},
		{"https://parser.example/api/", "", "server"},
		{"https://parser.example/other", RedactedSecretPlaceholder, ""},
		{"https://other.example/api", "", ""},
		{"https://other.example/api", "replacement", "replacement"},
		{"", RedactedSecretPlaceholder, ""},
	} {
		got := MergeParserEngineConfigForUpdate(&ParserEngineConfig{
			MinerUEndpoint: tc.endpoint, MinerUServerAPIKey: tc.key,
		}, prev)
		assert.Equal(t, tc.want, got.MinerUServerAPIKey)
		assert.Equal(t, "cloud", got.MinerUAPIKey)
		assert.Equal(t, "server", prev.MinerUServerAPIKey)
	}
}
