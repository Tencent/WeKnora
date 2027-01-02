package file

import (
	"fmt"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// ResolveMinIOConfig keeps host credentials bound to the deployment's exact
// destination. A remote backend must bring its own complete credentials.
func ResolveMinIOConfig(cfg types.MinIOEngineConfig) (types.MinIOEngineConfig, error) {
	cfg.BucketName = strings.TrimSpace(cfg.BucketName)
	switch cfg.Mode {
	case "remote":
		cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
		cfg.AccessKeyID = strings.TrimSpace(cfg.AccessKeyID)
		cfg.SecretAccessKey = strings.TrimSpace(cfg.SecretAccessKey)
	case "docker", "": // Empty denotes the legacy deployment-managed mode.
		bucket := strings.TrimSpace(os.Getenv("MINIO_BUCKET_NAME"))
		if cfg.BucketName != "" && cfg.BucketName != bucket {
			return types.MinIOEngineConfig{}, fmt.Errorf("managed MinIO bucket cannot be overridden")
		}
		cfg.Mode = "docker"
		cfg.Endpoint = strings.TrimSpace(os.Getenv("MINIO_ENDPOINT"))
		cfg.AccessKeyID = strings.TrimSpace(os.Getenv("MINIO_ACCESS_KEY_ID"))
		cfg.SecretAccessKey = strings.TrimSpace(os.Getenv("MINIO_SECRET_ACCESS_KEY"))
		cfg.BucketName = bucket
		cfg.UseSSL = strings.EqualFold(os.Getenv("MINIO_USE_SSL"), "true")
		cfg.PathPrefix = os.Getenv("MINIO_PATH_PREFIX")
	default:
		return types.MinIOEngineConfig{}, fmt.Errorf("invalid MinIO mode")
	}
	if cfg.Endpoint == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || cfg.BucketName == "" {
		return types.MinIOEngineConfig{}, fmt.Errorf("incomplete MinIO config")
	}
	return cfg, nil
}

// S3CredentialsAllowed permits the AWS default credential chain only for the
// deployment-configured S3 destination. Never send it to tenant-defined endpoints.
func S3CredentialsAllowed(cfg *types.S3EngineConfig) bool {
	if cfg == nil {
		return false
	}
	if cfg.AccessKey != "" || cfg.SecretKey != "" {
		return strings.TrimSpace(cfg.AccessKey) != "" && strings.TrimSpace(cfg.SecretKey) != ""
	}
	env := types.StorageBackendFromEnvironment(0)
	return env != nil && env.Provider == "s3" && *cfg == *env.ToStorageEngineConfig().S3
}

// NewFileServiceFromStorageConfig builds a provider-specific FileService from tenant storage config.
// provider can be empty; in that case it falls back to sec.DefaultProvider.
// Returns the resolved provider name together with the service.
func NewFileServiceFromStorageConfig(
	provider string,
	sec *types.StorageEngineConfig,
	localBaseDir string,
) (interfaces.FileService, string, error) {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" && sec != nil {
		p = strings.ToLower(strings.TrimSpace(sec.DefaultProvider))
	}
	if p == "" {
		return nil, "", fmt.Errorf("empty provider")
	}

	if localBaseDir == "" {
		localBaseDir = strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	}
	if localBaseDir == "" {
		localBaseDir = "/data/files"
	}

	switch p {
	case "local":
		baseDir := localBaseDir
		if sec != nil && sec.Local != nil {
			if safeBaseDir, err := secutils.SafeJoinUnderBase(baseDir, sec.Local.PathPrefix); err == nil {
				baseDir = safeBaseDir
			}
		}
		externalURL := strings.TrimSpace(os.Getenv("APP_EXTERNAL_URL"))
		return NewLocalFileService(baseDir, externalURL), p, nil

	case "minio":
		if sec == nil || sec.MinIO == nil {
			return nil, p, fmt.Errorf("missing minio config")
		}
		cfg, err := ResolveMinIOConfig(*sec.MinIO)
		if err != nil {
			return nil, p, err
		}
		svc, err := NewMinioFileService(cfg.Endpoint, cfg.AccessKeyID, cfg.SecretAccessKey, cfg.BucketName, cfg.UseSSL)
		return svc, p, err

	case "cos":
		if sec == nil || sec.COS == nil || sec.COS.SecretID == "" || sec.COS.SecretKey == "" || sec.COS.BucketName == "" || sec.COS.Region == "" {
			return nil, p, fmt.Errorf("incomplete cos config")
		}
		pathPrefix := strings.TrimSpace(sec.COS.PathPrefix)
		if pathPrefix == "" {
			pathPrefix = "weknora"
		}
		svc, err := NewCosFileServiceWithTempBucket(sec.COS.BucketName, sec.COS.Region, sec.COS.SecretID, sec.COS.SecretKey, pathPrefix, sec.COS.TempBucketName, sec.COS.TempRegion)
		return svc, p, err

	case "tos":
		if sec == nil || sec.TOS == nil || sec.TOS.Endpoint == "" || sec.TOS.Region == "" || sec.TOS.AccessKey == "" || sec.TOS.SecretKey == "" || sec.TOS.BucketName == "" {
			return nil, p, fmt.Errorf("incomplete tos config")
		}
		svc, err := NewTosFileServiceWithTempBucket(sec.TOS.Endpoint, sec.TOS.Region, sec.TOS.AccessKey, sec.TOS.SecretKey, sec.TOS.BucketName, sec.TOS.PathPrefix, sec.TOS.TempBucketName, sec.TOS.TempRegion)
		return svc, p, err
	case "s3":
		if sec == nil || sec.S3 == nil || sec.S3.Region == "" ||
			sec.S3.BucketName == "" || !S3CredentialsAllowed(sec.S3) {
			return nil, p, fmt.Errorf("incomplete s3 config")
		}
		pathPrefix := strings.TrimSpace(sec.S3.PathPrefix)
		if pathPrefix == "" {
			pathPrefix = "weknora/"
		}
		svc, err := NewS3FileServiceWithOptions(sec.S3.Endpoint, sec.S3.AccessKey, sec.S3.SecretKey, sec.S3.BucketName, sec.S3.Region, pathPrefix, sec.S3.ForcePathStyle)
		return svc, p, err

	case "obs":
		obsEndpoint, obsRegion, obsAccessKey := "", "", ""
		obsSecretKey, obsBucketName, obsPathPrefix := "", "", ""
		if sec != nil && sec.OBS != nil {
			obsEndpoint = strings.TrimSpace(sec.OBS.Endpoint)
			obsRegion = strings.TrimSpace(sec.OBS.Region)
			obsAccessKey = strings.TrimSpace(sec.OBS.AccessKey)
			obsSecretKey = strings.TrimSpace(sec.OBS.SecretKey)
			obsBucketName = strings.TrimSpace(sec.OBS.BucketName)
			obsPathPrefix = strings.TrimSpace(sec.OBS.PathPrefix)
		}
		if obsPathPrefix == "" {
			obsPathPrefix = "weknora/"
		}
		if obsEndpoint == "" || obsAccessKey == "" || obsSecretKey == "" || obsBucketName == "" {
			return nil, p, fmt.Errorf("incomplete obs config")
		}
		if obsRegion == "" {
			obsRegion = "cn-north-4"
		}
		svc, err := NewObsFileService(obsEndpoint, obsRegion, obsAccessKey, obsSecretKey, obsBucketName, obsPathPrefix)
		return svc, p, err

	case "oss":
		if sec == nil || sec.OSS == nil || sec.OSS.Endpoint == "" || sec.OSS.Region == "" || sec.OSS.AccessKey == "" || sec.OSS.SecretKey == "" || sec.OSS.BucketName == "" {
			return nil, p, fmt.Errorf("incomplete oss config")
		}
		pathPrefix := strings.TrimSpace(sec.OSS.PathPrefix)
		if pathPrefix == "" {
			pathPrefix = "weknora/"
		}
		var svc interfaces.FileService
		var err error
		if sec.OSS.UseTempBucket && sec.OSS.TempBucketName != "" {
			svc, err = NewOssFileServiceWithTempBucket(
				sec.OSS.Endpoint, sec.OSS.Region, sec.OSS.AccessKey, sec.OSS.SecretKey,
				sec.OSS.BucketName, pathPrefix,
				sec.OSS.TempBucketName, sec.OSS.TempRegion,
			)
		} else {
			svc, err = NewOssFileService(
				sec.OSS.Endpoint, sec.OSS.Region, sec.OSS.AccessKey, sec.OSS.SecretKey,
				sec.OSS.BucketName, pathPrefix,
			)
		}
		return svc, p, err

	case "ks3":
		if sec == nil || sec.KS3 == nil || sec.KS3.Endpoint == "" || sec.KS3.Region == "" || sec.KS3.AccessKey == "" || sec.KS3.SecretKey == "" || sec.KS3.BucketName == "" {
			return nil, p, fmt.Errorf("incomplete ks3 config")
		}
		pathPrefix := strings.TrimSpace(sec.KS3.PathPrefix)
		if pathPrefix == "" {
			pathPrefix = "weknora/"
		}
		svc, err := NewKS3FileService(sec.KS3.Endpoint, sec.KS3.Region, sec.KS3.AccessKey, sec.KS3.SecretKey, sec.KS3.BucketName, pathPrefix)
		return svc, p, err

	default:
		return nil, p, fmt.Errorf("unsupported provider %q", p)
	}
}

// NewFileServiceFromStorageBackend keeps deployment role credentials out of the
// tenant-config path. Source is set by the server, not accepted from API input.
func NewFileServiceFromStorageBackend(
	backend *types.StorageBackend, localBaseDir string,
) (interfaces.FileService, string, error) {
	if backend == nil {
		return nil, "", fmt.Errorf("missing storage backend")
	}
	if backend.Source == types.StorageBackendSourceEnv && backend.Provider == "oss" {
		svc, err := NewEnvironmentOssFileService(backend.ToStorageEngineConfig().OSS)
		return svc, backend.Provider, err
	}
	return NewFileServiceFromStorageConfig(backend.Provider, backend.ToStorageEngineConfig(), localBaseDir)
}
