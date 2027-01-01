package service

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // Register GIF decoding.
	_ "image/jpeg" // Register JPEG decoding.
	_ "image/png"  // Register PNG decoding.

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

const manualImageMaxBytes = 10 << 20

// UploadManualImage stores an image under a saved manual document's ownership.
func (s *knowledgeService) UploadManualImage(ctx context.Context, id string, data []byte) (string, error) {
	knowledge, kb, err := loadKnowledgeWrite(ctx, s.repo, s.kbService, id)
	if err != nil {
		return "", err
	}
	if !knowledge.IsManual() {
		return "", werrors.NewBadRequestError("images require a manual document")
	}
	if len(data) == 0 || len(data) > manualImageMaxBytes {
		return "", werrors.NewBadRequestError("image must contain between 1 byte and 10 MiB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40000000 {
		return "", werrors.NewBadRequestError("use a PNG, JPEG or GIF image with at most 40 million pixels")
	}
	if s.resourceCatalog == nil {
		return "", fmt.Errorf("resource catalog unavailable")
	}
	ctx, err = withKBWriteTenantInfo(ctx, kb, s.tenantRepo)
	if err != nil {
		return "", err
	}
	tenant, _ := types.TenantInfoFromContext(ctx)
	if tenant.StorageQuota > 0 && tenant.StorageUsed >= tenant.StorageQuota {
		return "", werrors.NewBadRequestError("Storage quota exceeded")
	}
	storage := s.resolveFileService(ctx, kb)
	if storage == nil {
		return "", fmt.Errorf("image storage unavailable")
	}
	reference, err := storage.SaveBytes(ctx, data, knowledge.TenantID, uuid.NewString()+"."+format, false)
	if err != nil {
		return "", err
	}
	err = s.resourceCatalog.Bind(ctx, reference, types.ResourceOwnerKnowledge, id, types.ResourceRelationAttachment)
	if err != nil {
		// SaveBytes can deduplicate an image used elsewhere. Keep shared bytes on a binding error.
		return "", fmt.Errorf("attach manual image: %w", err)
	}
	return reference, nil
}
