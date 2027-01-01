package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// unknownFileType is returned by getFileType when a name carries no extension.
const unknownFileType = "unknown"

// dataTableFileExtensions are the spreadsheet formats that get an extra
// table-summary task after their document-process task.
var dataTableFileExtensions = map[string]struct{}{
	"csv": {}, "xlsx": {}, "xls": {},
}

// normalizeFileExtension delegates to the shared helper; kept so the many
// package-private call sites stay untouched.
func normalizeFileExtension(ext string) string {
	return secutils.NormalizeImportExtension(ext)
}

// isSupportedImportExtension delegates to the shared set in internal/utils so
// data source connectors filter on the same extensions as direct upload and
// URL import. The "unknown" sentinel from getFileType is not in the set.
func isSupportedImportExtension(ext string) bool {
	return secutils.IsSupportedImportExtension(ext)
}

// isValidFileType checks if a filename's extension is supported for import.
func isValidFileType(filename string) bool {
	return isSupportedImportExtension(getFileType(filename))
}

// isDataTableFileType reports whether an extension is a spreadsheet format.
func isDataTableFileType(ext string) bool {
	_, ok := dataTableFileExtensions[normalizeFileExtension(ext)]
	return ok
}

// validateImportFileType applies the extension constraints shared by every
// file import path and reports a user-facing reason when one is violated.
func validateImportFileType(fileType string) error {
	fileType = normalizeFileExtension(fileType)
	if fileType == "" || fileType == unknownFileType {
		return werrors.NewBadRequestError("无法确定文件类型")
	}
	if IsVideoType(fileType) {
		return werrors.NewBadRequestError("暂不支持上传视频文件")
	}
	if !isSupportedImportExtension(fileType) {
		return werrors.NewBadRequestError(fmt.Sprintf("不支持的文件类型: %s", fileType))
	}
	return nil
}

// getFileType extracts the file extension from a filename
func getFileType(filename string) string {
	ext := strings.Split(filename, ".")
	if len(ext) < 2 {
		return unknownFileType
	}
	return ext[len(ext)-1]
}

// isValidURL verifies if a URL is valid
// isValidURL 检查URL是否有效
func isValidURL(url string) bool {
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		return true
	}
	return false
}

// readMultipartFileContent reads the full upload payload. Each Open() returns a
// fresh reader, so callers that hash or SaveFile later open again themselves.
func readMultipartFileContent(file *multipart.FileHeader) ([]byte, error) {
	f, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

// ValidateJSONUploadContent rejects malformed .json uploads before they are
// stored and queued. Shares the same validity gate as the simple JSON reader.
// Call this from HTTP upload / replace handlers only — CreateKnowledgeFromFile
// itself must not, so datasource sync and IM can still create a knowledge row
// that fails in async parse (delete-then-create must not leave a gap).
func ValidateJSONUploadContent(fileName string, file *multipart.FileHeader) error {
	if normalizeFileExtension(getFileType(fileName)) != "json" {
		return nil
	}
	data, err := readMultipartFileContent(file)
	if err != nil {
		return err
	}
	// The upload queue shows this message verbatim, so localize it here rather
	// than in docparser, whose error text is shared with the async JSON reader.
	switch err := docparser.ValidateJSONContent(data); {
	case err == nil:
		return nil
	case errors.Is(err, docparser.ErrEmptyJSONContent):
		return werrors.NewBadRequestError("JSON 文件内容为空")
	case errors.Is(err, docparser.ErrInvalidJSONContent):
		return werrors.NewBadRequestError("JSON 文件内容无效，请检查格式")
	default:
		return werrors.NewBadRequestError(err.Error())
	}
}

// calculateFileHash calculates MD5 hash of a file
func calculateFileHash(file *multipart.FileHeader) (string, error) {
	f, err := file.Open()
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	// Reset file pointer for subsequent operations
	if _, err := f.Seek(0, 0); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// File uploads persist a digest of the original bytes via calculateFileHash.
// URLs store a digest of the URL instead. Older records may have no digest.
func uploadedFileMatchesHash(k *types.Knowledge, content []byte) bool {
	if k.Type != "file" || k.FileHash == "" {
		return true
	}
	sum := md5.Sum(content)
	return strings.EqualFold(k.FileHash, hex.EncodeToString(sum[:]))
}

func calculateStr(strList ...string) string {
	h := md5.New()
	input := strings.Join(strList, "")
	h.Write([]byte(input))
	return hex.EncodeToString(h.Sum(nil))
}

func (s *knowledgeService) getVLMConfig(ctx context.Context, kb *types.KnowledgeBase) (*types.DocParserVLMConfig, error) {
	if kb == nil {
		return nil, nil
	}
	// 兼容老版本：直接使用 ModelName 和 BaseURL
	if kb.VLMConfig.ModelName != "" && kb.VLMConfig.BaseURL != "" {
		return &types.DocParserVLMConfig{
			ModelName:     kb.VLMConfig.ModelName,
			BaseURL:       kb.VLMConfig.BaseURL,
			APIKey:        kb.VLMConfig.APIKey,
			InterfaceType: kb.VLMConfig.InterfaceType,
		}, nil
	}

	// 新版本：未启用或无模型ID时返回nil
	if !kb.VLMConfig.Enabled || kb.VLMConfig.ModelID == "" {
		return nil, nil
	}

	model, err := s.modelService.GetModelByID(ctx, kb.VLMConfig.ModelID)
	if err != nil {
		return nil, err
	}

	interfaceType := model.Parameters.InterfaceType
	if interfaceType == "" {
		interfaceType = "openai"
	}

	return &types.DocParserVLMConfig{
		ModelName:     model.Name,
		BaseURL:       model.Parameters.BaseURL,
		APIKey:        model.Parameters.APIKey,
		InterfaceType: interfaceType,
	}, nil
}

func (s *knowledgeService) buildStorageConfig(ctx context.Context, kb *types.KnowledgeBase) *types.DocParserStorageConfig {
	provider := kb.GetStorageProvider()
	tenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
	backendID := ""
	if kb.StorageBackendID != nil {
		backendID = *kb.StorageBackendID
	}
	if s.storageResolver != nil && tenant != nil {
		if backend, err := s.storageResolver.ResolveBackend(ctx, tenant, backendID, provider); err == nil && backend != nil {
			provider = backend.Provider
			tenantCopy := *tenant
			tenantCopy.StorageEngineConfig = backend.ToStorageEngineConfig()
			tenant = &tenantCopy
		}
	}
	if provider == "" {
		provider = "local"
	}

	// Backward compatibility: if legacy cos_config has full params for the chosen provider, use them.
	// Note: legacy StorageConfig predates tos/s3/oss/ks3, so those providers always
	// resolve via the tenant-merge path below. Listing them here keeps the fall-through
	// intentional (instead of an unrecognised provider silently sliding past the switch).
	// See issue #1117: provider enum was missing tos/s3/oss in this switch.
	sc := &kb.StorageConfig
	hasKBFull := false
	switch provider {
	case "cos":
		hasKBFull = sc.SecretID != "" && sc.BucketName != ""
	case "minio":
		// Managed MinIO initialization stores the bucket, never deployment
		// credentials. Resolve those only for the deployment's own bucket.
		if sc.BucketName != "" && sc.SecretID == "" && sc.SecretKey == "" {
			cfg, err := filesvc.ResolveMinIOConfig(types.MinIOEngineConfig{Mode: "docker", BucketName: sc.BucketName})
			if err != nil {
				return nil
			}
			return &types.DocParserStorageConfig{
				Provider: "MINIO", Endpoint: cfg.Endpoint, BucketName: cfg.BucketName, PathPrefix: cfg.PathPrefix,
				AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey,
			}
		}
		hasKBFull = sc.BucketName != ""
	case "local", "tos", "s3", "oss", "ks3", "obs", "us3":
		hasKBFull = false
	}

	if hasKBFull {
		logger.Infof(ctx, "[storage] buildStorageConfig use legacy kb config: kb=%s provider=%s bucket=%s path_prefix=%s",
			kb.ID, provider, sc.BucketName, sc.PathPrefix)
		return &types.DocParserStorageConfig{
			Provider:        strings.ToUpper(provider),
			Region:          sc.Region,
			BucketName:      sc.BucketName,
			AccessKeyID:     sc.SecretID,
			SecretAccessKey: sc.SecretKey,
			AppID:           sc.AppID,
			PathPrefix:      sc.PathPrefix,
		}
	}

	// Merge from tenant's StorageEngineConfig.
	var out types.DocParserStorageConfig
	out.Provider = strings.ToUpper(provider)

	if tenant != nil && tenant.StorageEngineConfig != nil {
		sec := tenant.StorageEngineConfig
		if sec.DefaultProvider != "" && provider == "" {
			provider = strings.ToLower(strings.TrimSpace(sec.DefaultProvider))
			out.Provider = strings.ToUpper(provider)
		}
		// Provider list must match types.StorageEngineConfig + ParseProviderScheme.
		// Missing a case here causes DocParserStorageConfig to be returned with only
		// Provider set — bucket/endpoint/credentials are silently dropped, and the
		// docreader then fails or fetches from the wrong location. See issue #1117.
		switch provider {
		case "local":
			if sec.Local != nil {
				out.PathPrefix = sec.Local.PathPrefix
			}
		case "minio":
			if sec.MinIO != nil {
				cfg, err := filesvc.ResolveMinIOConfig(*sec.MinIO)
				if err != nil {
					return nil
				}
				out.BucketName = cfg.BucketName
				out.PathPrefix = cfg.PathPrefix
				out.Endpoint = cfg.Endpoint
				out.AccessKeyID = cfg.AccessKeyID
				out.SecretAccessKey = cfg.SecretAccessKey
			}
		case "cos":
			if sec.COS != nil {
				out.Region = sec.COS.Region
				out.BucketName = sec.COS.BucketName
				out.AccessKeyID = sec.COS.SecretID
				out.SecretAccessKey = sec.COS.SecretKey
				out.AppID = sec.COS.AppID
				out.PathPrefix = sec.COS.PathPrefix
			}
		case "tos":
			if sec.TOS != nil {
				out.Endpoint = sec.TOS.Endpoint
				out.Region = sec.TOS.Region
				out.AccessKeyID = sec.TOS.AccessKey
				out.SecretAccessKey = sec.TOS.SecretKey
				out.BucketName = sec.TOS.BucketName
				out.PathPrefix = sec.TOS.PathPrefix
			}
		case "s3":
			if sec.S3 != nil {
				if !filesvc.S3CredentialsAllowed(sec.S3) {
					return nil
				}
				out.Endpoint = sec.S3.Endpoint
				out.Region = sec.S3.Region
				out.AccessKeyID = sec.S3.AccessKey
				out.SecretAccessKey = sec.S3.SecretKey
				out.BucketName = sec.S3.BucketName
				out.PathPrefix = sec.S3.PathPrefix
			}
		case "oss":
			if sec.OSS != nil {
				out.Endpoint = sec.OSS.Endpoint
				out.Region = sec.OSS.Region
				out.AccessKeyID = sec.OSS.AccessKey
				out.SecretAccessKey = sec.OSS.SecretKey
				out.BucketName = sec.OSS.BucketName
				out.PathPrefix = sec.OSS.PathPrefix
			}
		case "ks3":
			if sec.KS3 != nil {
				out.Endpoint = sec.KS3.Endpoint
				out.Region = sec.KS3.Region
				out.AccessKeyID = sec.KS3.AccessKey
				out.SecretAccessKey = sec.KS3.SecretKey
				out.BucketName = sec.KS3.BucketName
				out.PathPrefix = sec.KS3.PathPrefix
			}
		case "obs":
			if sec.OBS != nil {
				out.Endpoint = sec.OBS.Endpoint
				out.Region = sec.OBS.Region
				out.AccessKeyID = sec.OBS.AccessKey
				out.SecretAccessKey = sec.OBS.SecretKey
				out.BucketName = sec.OBS.BucketName
				out.PathPrefix = sec.OBS.PathPrefix
			}
		case "us3":
			if sec.US3 != nil {
				out.Endpoint = sec.US3.Endpoint
				out.Region = sec.US3.Region
				out.AccessKeyID = sec.US3.AccessKey
				out.SecretAccessKey = sec.US3.SecretKey
				out.BucketName = sec.US3.BucketName
				out.PathPrefix = sec.US3.PathPrefix
			}
		}
	}

	logger.Infof(ctx, "[storage] buildStorageConfig use merged tenant/global config: kb=%s provider=%s bucket=%s path_prefix=%s endpoint=%s",
		kb.ID, strings.ToLower(out.Provider), out.BucketName, out.PathPrefix, out.Endpoint)
	return &out
}

// resolveFileService returns the FileService for the given knowledge base,
// based on the KB's StorageProviderConfig (or legacy StorageConfig.Provider) and the tenant's StorageEngineConfig.
// Falls back to the global fileSvc when no tenant-level storage config is found.
func (s *knowledgeService) resolveFileService(ctx context.Context, kb *types.KnowledgeBase) interfaces.FileService {
	if kb == nil {
		logger.Infof(ctx, "[storage] resolveFileService fallback default: kb=nil")
		return s.fileSvc
	}

	provider := kb.GetStorageProvider()

	tenant := s.resolveTenantForStorage(ctx, kb.TenantID)
	backendID := storageBackendID(kb.StorageBackendID)
	if s.storageResolver != nil && tenant != nil {
		baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
		svc, resolvedProvider, err := s.storageResolver.ResolveFileService(ctx, tenant, backendID, provider, baseDir)
		if err == nil && svc != nil {
			logger.Infof(ctx, "[storage] resolveFileService selected instance: kb=%s backend=%s provider=%s",
				kb.ID, backendID, resolvedProvider)
			return svc
		}
		if err != nil {
			logger.Errorf(ctx, "Failed to resolve storage backend for kb=%s: %v", kb.ID, err)
		}
	}
	if provider == "" && tenant != nil && tenant.StorageEngineConfig != nil {
		provider = strings.ToLower(strings.TrimSpace(tenant.StorageEngineConfig.DefaultProvider))
	}

	if provider == "" || tenant == nil || !tenantHasProviderConfig(tenant.StorageEngineConfig, provider) {
		logger.Infof(ctx, "[storage] resolveFileService fallback default: kb=%s provider=%q tenant_cfg=%v",
			kb.ID, provider, tenant != nil && tenant.StorageEngineConfig != nil)
		return s.fileSvc
	}

	sec := tenant.StorageEngineConfig
	baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	svc, resolvedProvider, err := filesvc.NewFileServiceFromStorageConfig(provider, sec, baseDir)
	if err != nil {
		logger.Errorf(ctx,
			"Failed to create %s file service from tenant config: %v, falling back to default",
			provider, err)
		return s.fileSvc
	}
	logger.Infof(ctx, "[storage] resolveFileService selected: kb=%s provider=%s", kb.ID, resolvedProvider)
	return filesvc.NewResourceCatalogFileService(svc, s.resourceCatalog)
}

// errorFileService surfaces an explicit storage backend resolution error to
// callers instead of silently falling back to an unrelated backend.
type errorFileService struct {
	err error
}

func (e errorFileService) CheckConnectivity(context.Context) error { return e.err }

func (e errorFileService) SaveFile(context.Context, *multipart.FileHeader, uint64, string) (string, error) {
	return "", e.err
}

func (e errorFileService) SaveBytes(context.Context, []byte, uint64, string, bool) (string, error) {
	return "", e.err
}

func (e errorFileService) GetFile(context.Context, string) (io.ReadCloser, error) { return nil, e.err }
func (e errorFileService) GetFileURL(context.Context, string) (string, error)     { return "", e.err }
func (e errorFileService) DeleteFile(context.Context, string) error               { return e.err }

func (e errorFileService) CopyFile(context.Context, string, uint64, string) (string, error) {
	return "", e.err
}

func isUnresolvedFileService(svc interfaces.FileService) (bool, error) {
	if ef, ok := svc.(errorFileService); ok {
		return true, ef.err
	}
	return false, nil
}

// resolveStrictKBFileService behaves like resolveFileService, except when kb
// is explicitly bound to a concrete StorageBackendID and s.storageResolver is
// available: a resolution error fails loudly instead of silently writing cloned
// objects into global storage.
func (s *knowledgeService) resolveStrictKBFileService(
	ctx context.Context,
	kb *types.KnowledgeBase,
) (interfaces.FileService, error) {
	if kb != nil && s.storageResolver != nil {
		if backendID := storageBackendID(kb.StorageBackendID); backendID != "" {
			tenant := s.resolveTenantForStorage(ctx, kb.TenantID)
			if tenant == nil {
				return nil, fmt.Errorf("workspace context missing for storage backend %s", backendID)
			}
			baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
			svc, _, err := s.storageResolver.ResolveFileService(
				ctx, tenant, backendID, kb.GetStorageProvider(), baseDir,
			)
			if err != nil {
				return nil, err
			}
			if svc == nil {
				return nil, fmt.Errorf("storage backend %s unavailable", backendID)
			}
			return svc, nil
		}
	}
	return s.resolveFileService(ctx, kb), nil
}

// resolveFileServiceForPath resolves the exact FileService for filePath,
// honoring self-describing resource:// and storage://<backendID>/ paths first.
func (s *knowledgeService) resolveFileServiceForPath(
	ctx context.Context,
	kb *types.KnowledgeBase,
	filePath string,
) interfaces.FileService {
	return s.newPathFileServiceResolver(ctx, kb, nil)(filePath)
}

// newPathFileServiceResolver returns a per-operation cached path resolver.
// Caching by (tenantID, backendID, provider) avoids constructing new cloud SDK
// clients (and HeadBucket/BucketExists RPCs) on every image/file in a loop,
// and short-circuits directly to fallback when a resource already lives on
// kb's own bound backend.
func (s *knowledgeService) newPathFileServiceResolver(
	ctx context.Context,
	kb *types.KnowledgeBase,
	fallback interfaces.FileService,
) func(filePath string) interfaces.FileService {
	baseDir := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	kbBackend := ""
	kbTenantID := uint64(0)
	if kb != nil {
		kbBackend = storageBackendID(kb.StorageBackendID)
		kbTenantID = kb.TenantID
	}
	cache := make(map[string]cachedResolvedFileService)

	getFallback := func() interfaces.FileService {
		if fallback == nil {
			fallback = s.resolveFileService(ctx, kb)
		}
		return fallback
	}

	resolveCached := func(
		tenant *types.Tenant,
		backendID, provider string,
	) (interfaces.FileService, string, error) {
		backendID = strings.TrimSpace(backendID)
		provider = strings.ToLower(strings.TrimSpace(provider))
		// Only short-circuit to fallback when it is a verified backend-scoped
		// service (not an unscoped fallback to process-global s.fileSvc).
		if fallback != nil && fallback != s.fileSvc && backendID != "" && kbBackend != "" &&
			backendID == kbBackend && (kbTenantID == 0 || tenant.ID == kbTenantID) {
			return fallback, kb.GetStorageProvider(), nil
		}
		key := fmt.Sprintf("r|%d|%s|%s", tenant.ID, backendID, provider)
		if cached, ok := cache[key]; ok {
			return cached.svc, cached.provider, nil
		}
		resolved, resolvedProvider, err := s.storageResolver.ResolveFileService(
			ctx, tenant, backendID, provider, baseDir,
		)
		if err != nil {
			return nil, resolvedProvider, err
		}
		resolvedProvider = strings.ToLower(strings.TrimSpace(resolvedProvider))
		if resolved != nil {
			cache[key] = cachedResolvedFileService{svc: resolved, provider: resolvedProvider}
		}
		return resolved, resolvedProvider, nil
	}

	resolveTenantCfg := func(tenant *types.Tenant, provider string) interfaces.FileService {
		provider = strings.ToLower(strings.TrimSpace(provider))
		if tenant == nil || !tenantHasProviderConfig(tenant.StorageEngineConfig, provider) {
			return nil
		}
		key := fmt.Sprintf("cfg|%d|%s", tenant.ID, provider)
		if cached, ok := cache[key]; ok {
			return cached.svc
		}
		inner, resolvedProv, err := filesvc.NewFileServiceFromStorageConfig(
			provider, tenant.StorageEngineConfig, baseDir,
		)
		if err != nil || inner == nil {
			return nil
		}
		wrapped := filesvc.NewResourceCatalogFileService(inner, s.resourceCatalog)
		cache[key] = cachedResolvedFileService{svc: wrapped, provider: resolvedProv}
		return wrapped
	}

	return func(filePath string) interfaces.FileService {
		if _, ok := types.ParseResourcePath(filePath); ok && s.resourceCatalog != nil && s.storageResolver != nil {
			var (
				resource *types.StoredResource
				err      error
			)
			if binder, ok := s.resourceCatalog.(interfaces.ResourceStorageBindingResolver); ok {
				resource, err = binder.ResolveStorageBinding(ctx, filePath)
			} else {
				resource, err = s.resourceCatalog.Resolve(ctx, filePath)
			}
			if err != nil {
				logger.Warnf(ctx,
					"[storage] failed to resolve resource binding: ref=%s err=%v", filePath, err,
				)
				return errorFileService{err: err}
			}
			if resource != nil {
				if kbTenantID != 0 && resource.TenantID != 0 && resource.TenantID != kbTenantID {
					logger.Warnf(ctx,
						"[storage] blocked cross-tenant resource access: resource=%s resource_tenant=%d kb_tenant=%d",
						resource.Handle, resource.TenantID, kbTenantID,
					)
					return errorFileService{err: fmt.Errorf("resource belongs to another tenant")}
				}
				ownerTenant := s.resolveTenantForStorage(ctx, resource.TenantID)
				if ownerTenant != nil {
					backendID := strings.TrimSpace(resource.StorageBackendID)
					provider := strings.ToLower(strings.TrimSpace(resource.Provider))
					if backendID == "" {
						if parsedID, inner, scoped := types.ParseStorageBackendPath(resource.PhysicalPath); scoped {
							backendID = parsedID
							if provider == "" {
								provider = types.ParseProviderScheme(inner)
							}
						}
					}
					if backendID != "" {
						resolved, _, resolveErr := resolveCached(ownerTenant, backendID, provider)
						if resolveErr == nil && resolved != nil {
							return resolved
						}
						logger.Warnf(ctx,
							"[storage] failed to resolve resource backend: resource=%s backend=%s err=%v",
							resource.Handle, backendID, resolveErr,
						)
						if resolveErr == nil {
							resolveErr = fmt.Errorf("storage backend %s unavailable", backendID)
						}
						return errorFileService{err: resolveErr}
					}
					if provider != "" {
						resolved, resolvedProv, resolveErr := resolveCached(ownerTenant, "", provider)
						if resolveErr == nil && resolved != nil &&
							(resolvedProv == "" || resolvedProv == provider) {
							return resolved
						}
						if cfgSvc := resolveTenantCfg(ownerTenant, provider); cfgSvc != nil {
							return cfgSvc
						}
						if globalStorageProviderMatches(provider) {
							return s.fileSvc
						}
					}
				}
			}
		}

		if backendID, inner, ok := types.ParseStorageBackendPath(filePath); ok && s.storageResolver != nil {
			if tenant := s.resolveTenantForStorage(ctx, kbTenantID); tenant != nil {
				provider := types.ParseProviderScheme(inner)
				resolved, _, err := resolveCached(tenant, backendID, provider)
				if err == nil && resolved != nil {
					return resolved
				}
				logger.Warnf(ctx,
					"[storage] failed to resolve backend from file path: backend=%s err=%v", backendID, err,
				)
				if err == nil {
					err = fmt.Errorf("storage backend %s unavailable", backendID)
				}
				return errorFileService{err: err}
			}
		}

		return s.guardFileServiceProviderMismatch(ctx, kb, getFallback(), filePath)
	}
}

func (s *knowledgeService) resolveTenantForStorage(ctx context.Context, tenantID uint64) *types.Tenant {
	ctxTenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
	if tenantID == 0 {
		return ctxTenant
	}
	if ctxTenant != nil && ctxTenant.ID == tenantID {
		return ctxTenant
	}
	if s.tenantRepo != nil {
		if loaded, err := s.tenantRepo.GetTenantByID(ctx, tenantID); err == nil && loaded != nil {
			return loaded
		}
	}
	return &types.Tenant{ID: tenantID}
}

func (s *knowledgeService) guardFileServiceProviderMismatch(
	ctx context.Context,
	kb *types.KnowledgeBase,
	svc interfaces.FileService,
	filePath string,
) interfaces.FileService {
	if filePath == "" {
		return svc
	}

	inferred := types.InferStorageFromFilePath(filePath)
	if inferred == "" {
		return svc
	}

	configured := ""
	kbTenantID := uint64(0)
	hasConcreteBackend := false
	if kb != nil {
		configured = kb.GetStorageProvider()
		kbTenantID = kb.TenantID
		hasConcreteBackend = storageBackendID(kb.StorageBackendID) != ""
	}
	// When a KB is bound to a concrete StorageBackendID without an explicit
	// StorageProviderConfig, do not discard its backend based on unrelated
	// tenant/env DefaultProvider.
	if configured == "" && hasConcreteBackend {
		return svc
	}
	if configured == "" {
		if tenant := s.resolveTenantForStorage(ctx, kbTenantID); tenant != nil && tenant.StorageEngineConfig != nil {
			configured = strings.ToLower(strings.TrimSpace(tenant.StorageEngineConfig.DefaultProvider))
		}
	}
	if configured == "" {
		configured = strings.ToLower(strings.TrimSpace(os.Getenv("STORAGE_TYPE")))
	}

	if configured != "" && configured != inferred {
		logger.Warnf(ctx,
			"[storage] FilePath format mismatch: configured=%s inferred=%s filePath=%s, using global fallback",
			configured, inferred, filePath,
		)
		return s.fileSvc
	}
	return svc
}

func IsImageType(fileType string) bool {
	switch strings.ToLower(fileType) {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "tiff":
		return true
	default:
		return false
	}
}

// IsAudioType checks if a file type is an audio format
func IsAudioType(fileType string) bool {
	switch strings.ToLower(fileType) {
	case "mp3", "wav", "m4a", "flac", "ogg":
		return true
	default:
		return false
	}
}

// IsVideoType checks if a file type is a video format
func IsVideoType(fileType string) bool {
	switch strings.ToLower(fileType) {
	case "mp4", "mov", "avi", "mkv", "webm", "wmv", "flv":
		return true
	default:
		return false
	}
}

// downloadFileFromURL downloads a remote file to a temp file and returns its binary content.
// payloadFileName and payloadFileType are in/out pointers: if they point to an empty string,
// the function resolves the value from Content-Disposition / URL path and writes it back.
// It does NOT perform SSRF validation — callers are responsible for that.
func downloadFileFromURL(ctx context.Context, fileURL string, payloadFileName, payloadFileType *string) ([]byte, error) {
	httpClient := secutils.NewSSRFSafeHTTPClient(secutils.SSRFSafeHTTPClientConfig{
		Timeout:      60 * time.Second,
		MaxRedirects: 10,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request for file URL: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download file from URL: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("remote server returned status %d", resp.StatusCode)
	}

	// Reject oversized files early via Content-Length. The cap follows
	// MAX_FILE_URL_SIZE_MB (default 10, capped at MAX_FILE_SIZE_MB) (#3171).
	maxFileURLSize := secutils.GetMaxFileURLSize()
	if contentLength := resp.ContentLength; contentLength > maxFileURLSize {
		return nil, fmt.Errorf("file size %d bytes exceeds URL import limit of %d bytes (MAX_FILE_URL_SIZE_MB)", contentLength, maxFileURLSize)
	}

	// Resolve fileName: payload > Content-Disposition > URL path
	if *payloadFileName == "" {
		if cd := resp.Header.Get("Content-Disposition"); cd != "" {
			*payloadFileName = extractFileNameFromContentDisposition(cd)
		}
	}
	if *payloadFileName == "" {
		*payloadFileName = extractFileNameFromURL(fileURL)
	}
	if *payloadFileType == "" && *payloadFileName != "" {
		*payloadFileType = getFileType(*payloadFileName)
	}

	// Stream response body into a temp file, capped at maxFileURLSize
	tmpFile, err := os.CreateTemp("", "weknora-fileurl-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	limiter := &io.LimitedReader{R: resp.Body, N: maxFileURLSize + 1}
	written, err := io.Copy(tmpFile, limiter)
	tmpFile.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to write temp file: %w", err)
	}
	if written > maxFileURLSize {
		return nil, fmt.Errorf("file size exceeds URL import limit of %d bytes (MAX_FILE_URL_SIZE_MB)", maxFileURLSize)
	}

	contentBytes, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read temp file: %w", err)
	}

	return contentBytes, nil
}
