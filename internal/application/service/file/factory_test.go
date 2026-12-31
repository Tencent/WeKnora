package file

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestStorageConfigPinsManagedMinIO(t *testing.T) {
	t.Setenv("STORAGE_TYPE", "minio")
	t.Setenv("MINIO_ENDPOINT", "minio:9000")
	t.Setenv("MINIO_ACCESS_KEY_ID", "deployment-id")
	t.Setenv("MINIO_SECRET_ACCESS_KEY", "deployment-key")
	t.Setenv("MINIO_BUCKET_NAME", "managed")
	t.Setenv("MINIO_USE_SSL", "true")
	env := types.StorageBackendFromEnvironment(7).ToStorageEngineConfig().MinIO
	got, err := ResolveMinIOConfig(*env)
	require.NoError(t, err)
	require.Equal(t, *env, got)
	for _, mode := range []string{"docker", ""} {
		got, err := ResolveMinIOConfig(types.MinIOEngineConfig{Mode: mode, Endpoint: "other", BucketName: "managed"})
		require.NoError(t, err)
		require.Equal(t, env.Endpoint, got.Endpoint)
		require.Equal(t, env.BucketName, got.BucketName)
		require.True(t, got.UseSSL)
		_, err = ResolveMinIOConfig(types.MinIOEngineConfig{Mode: mode, BucketName: "other"})
		require.Error(t, err)
	}
	_, err = ResolveMinIOConfig(types.MinIOEngineConfig{Mode: "unknown"})
	require.Error(t, err)
	_, err = ResolveMinIOConfig(types.MinIOEngineConfig{
		Mode: "remote", Endpoint: "custom", AccessKeyID: "own", SecretAccessKey: "own",
	})
	require.Error(t, err)
}

func TestStorageConfigDisallowsMixedHostCredentials(t *testing.T) {
	t.Setenv("OBS_ACCESS_KEY", "deployment-id")
	t.Setenv("OBS_SECRET_KEY", "deployment-key")
	t.Setenv("STORAGE_TYPE", "s3")
	t.Setenv("S3_ENDPOINT", "https://storage.example.com")
	t.Setenv("S3_REGION", "region")
	t.Setenv("S3_BUCKET_NAME", "managed")
	t.Setenv("S3_ACCESS_KEY", "")
	t.Setenv("S3_SECRET_KEY", "")
	s3 := types.StorageBackendFromEnvironment(7).ToStorageEngineConfig().S3
	require.True(t, S3CredentialsAllowed(s3))
	s3.BucketName = "other"
	require.False(t, S3CredentialsAllowed(s3))
	s3.BucketName = "managed"
	s3.Endpoint = "https://custom.example.com"
	require.False(t, S3CredentialsAllowed(s3))
	for provider, cfg := range map[string]*types.StorageEngineConfig{
		"s3":  {S3: s3},
		"obs": {OBS: &types.OBSEngineConfig{Endpoint: "custom.example.com", Region: "region", BucketName: "custom"}},
	} {
		svc, _, err := NewFileServiceFromStorageConfig(provider, cfg, "")
		require.ErrorContains(t, err, "incomplete")
		require.Nil(t, svc)
	}
	s3.AccessKey, s3.SecretKey = "own-id", "own-key"
	require.True(t, S3CredentialsAllowed(s3))
}
