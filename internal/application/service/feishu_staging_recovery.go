package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *DataSourceService) stagingRecoveryAuthority(
	ctx context.Context,
	ds *types.DataSource,
	actor string,
) (*types.KnowledgeBase, error) {
	if err := s.documentReparseAuthority(ctx, ds, actor); err != nil {
		return nil, err
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(
		types.WithLegacyKBAdminMetadata(ctx, ds.KnowledgeBaseID),
		ds.KnowledgeBaseID,
	)
	if err != nil || kb == nil || kb.TenantID != ds.TenantID {
		return nil, apperrors.NewForbiddenError("Staging recovery permission denied")
	}
	config, err := ds.ParseConfig()
	if err != nil {
		return nil, err
	}
	ref, err := types.ParseFeishuSourceReference(config)
	if err != nil {
		return nil, err
	}
	// Application-credential sources have no separate creator/owner field.
	// Reuse live SourceManagement owner/admin/contributor semantics rather
	// than inventing a KB-creator-only restriction for legitimate managers.
	if ref != nil && actor != ref.OwnerUserID {
		return nil, apperrors.NewForbiddenError("Staging recovery requires the source owner")
	}
	return kb, nil
}

func stagingRecoveryPrincipal(ctx context.Context) error {
	caller := types.CallerFromContext(ctx)
	principal, ok := ctx.Value(types.PrincipalContextKey).(types.Principal)
	if !ok || principal.Type != types.PrincipalWebUser || principal.ID == "" || principal.ID != caller.UserID ||
		types.IsSyntheticUserID(caller.UserID) {
		return apperrors.NewForbiddenError("Staging recovery requires an authenticated source owner")
	}
	return nil
}

func (s *DataSourceService) stagingRecoveryTarget(
	ctx context.Context,
	source, resource string,
) (*types.DataSource, *types.KnowledgeBase, *types.FeishuDocumentReparse, error) {
	if err := stagingRecoveryPrincipal(ctx); err != nil {
		return nil, nil, nil, err
	}
	caller := types.CallerFromContext(ctx)
	ds, err := s.GetDataSource(ctx, source)
	if err != nil || ds == nil || ds.TenantID != caller.TenantID {
		return nil, nil, nil, apperrors.NewForbiddenError("Staging recovery permission denied")
	}
	kb, err := s.stagingRecoveryAuthority(ctx, ds, caller.UserID)
	if err != nil {
		return nil, nil, nil, err
	}
	store, err := repository.FeishuLegacyStoreFor(s.knowledgeService.GetRepository())
	if err != nil {
		return nil, nil, nil, err
	}
	request, err := store.SourceStagingRecoveryTarget(ctx, ds, resource)
	if err != nil {
		return nil, nil, nil, err
	}
	request.KBConfigHash = repository.LegacyKBConfigHash(kb)
	if err := bindStagingRecoveryModels(ctx, store, kb, request); err != nil {
		return nil, nil, nil, err
	}
	return ds, kb, request, nil
}

func bindStagingRecoveryModels(
	ctx context.Context,
	store *repository.FeishuLegacyStore,
	kb *types.KnowledgeBase,
	request *types.FeishuDocumentReparse,
) error {
	effective := ResolveProcessConfig(kb, request.ProcessConfig)
	ids := []string{kb.EmbeddingModelID}
	if effective.VLMConfig.IsEnabled() {
		if effective.VLMConfig.ModelID == "" {
			return apperrors.NewConflictError("Staging recovery requires an identified VLM model")
		}
		ids = append(ids, effective.VLMConfig.ModelID)
	}
	request.StagingModelStamps = map[string]string{}
	for _, id := range ids {
		if id == "" {
			return apperrors.NewConflictError("Staging recovery requires an embedding model")
		}
		stamp, err := store.ModelStamp(ctx, id)
		if err != nil {
			return err
		}
		request.StagingModelStamps[id] = stamp
	}
	return nil
}

// StagingRecoveryPlan is content-free and performs no source fetch/model call.
func (s *DataSourceService) StagingRecoveryPlan(
	ctx context.Context,
	source, resource string,
) (*types.FeishuStagingRecoveryPlan, error) {
	_, _, request, err := s.stagingRecoveryTarget(ctx, source, resource)
	if err != nil {
		return nil, err
	}
	b := request.StagingRecovery
	return &types.FeishuStagingRecoveryPlan{
		ResourceID:       b.ResourceID,
		AttemptID:        b.AttemptID,
		FailureCode:      b.FailureCode,
		OriginalAttempts: b.FailureAttempts,
		BindingSHA256:    repository.SourceStagingRecoveryDigest(request),
	}, nil
}

// RequestStagingRecovery creates a new bounded, auditable intent. The original
// failed cursor, attempts, source status, schedule and selection are untouched.
func (s *DataSourceService) RequestStagingRecovery(
	ctx context.Context,
	source, resource, expected string,
	overrides *types.KnowledgeProcessOverrides,
) (*types.FeishuDocumentReparseStatus, error) {
	ds, kb, request, err := s.stagingRecoveryTarget(ctx, source, resource)
	if err != nil {
		return nil, err
	}
	if expected == "" || expected != repository.SourceStagingRecoveryDigest(request) {
		return nil, apperrors.NewConflictError("Staging recovery preview changed; reload the plan")
	}
	if err := validateSourceDocumentReparseConfig(ctx, kb, "", overrides); err != nil {
		return nil, err
	}
	request.ProcessConfig = overrides
	request.Initiator = types.TaskInitiatorFromContext(ctx)
	if request.Initiator.UserID != types.CallerFromContext(ctx).UserID {
		return nil, apperrors.NewForbiddenError("Staging recovery initiator changed")
	}
	store, err := repository.FeishuLegacyStoreFor(s.knowledgeService.GetRepository())
	if err != nil {
		return nil, err
	}
	if err := bindStagingRecoveryModels(ctx, store, kb, request); err != nil {
		return nil, err
	}
	status, err := store.QueueSourceDocumentReparse(ctx, ds, request)
	if err != nil {
		return nil, err
	}
	// Preserve accepted SQL intent if admission is temporarily unavailable.
	_, _ = s.ManualSync(context.WithValue(ctx, documentReparseRunKey{}, true), ds.ID)
	return status, nil
}

// StagingRecoveryStatus reads the last explicit intent under live source management authority.
func (s *DataSourceService) StagingRecoveryStatus(
	ctx context.Context,
	source, resource string,
) (*types.FeishuDocumentReparseStatus, error) {
	if err := stagingRecoveryPrincipal(ctx); err != nil {
		return nil, err
	}
	ds, err := s.GetDataSource(ctx, source)
	if err != nil || ds == nil || ds.TenantID != types.CallerFromContext(ctx).TenantID {
		return nil, apperrors.NewForbiddenError("Staging recovery permission denied")
	}
	if _, err := s.stagingRecoveryAuthority(ctx, ds, types.CallerFromContext(ctx).UserID); err != nil {
		return nil, err
	}
	store, err := repository.FeishuLegacyStoreFor(s.knowledgeService.GetRepository())
	if err != nil {
		return nil, err
	}
	return store.SourceStagingRecoveryStatus(ctx, ds, resource)
}

// One helper is shared by initial execution, durable redelivery and scheduled
// wakeup so an old editor/owner cannot outlive current source ownership.
func (s *DataSourceService) sourceReparseRequestAuthority(
	ctx context.Context,
	ds *types.DataSource,
	request *types.FeishuDocumentReparse,
) error {
	if request.StagingRecovery != nil {
		_, err := s.stagingRecoveryAuthority(ctx, ds, request.Initiator.UserID)
		return err
	}
	return s.documentReparseAuthority(ctx, ds, request.Initiator.UserID)
}
