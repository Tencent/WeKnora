package service

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *userService) ListEnterpriseUsers(
	ctx context.Context,
	search string,
	offset, limit int,
) ([]types.EnterpriseUser, int64, error) {
	store, ok := s.userRepo.(interface {
		ListEnterpriseUsers(context.Context, string, int, int) ([]types.EnterpriseUser, int64, error)
	})
	if !ok {
		return nil, 0, errors.New("enterprise user repository unavailable")
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return store.ListEnterpriseUsers(ctx, search, offset, limit)
}

type enterpriseProfileStore interface {
	SyncEnterpriseProfile(context.Context, string, string, string, map[string]interface{}) error
	RecordEnterpriseProfileFailure(context.Context, string) error
}

func (s *userService) syncEnterpriseProfile(
	ctx context.Context,
	issuer, subject, userID string,
	claims map[string]interface{},
) {
	store, ok := s.userRepo.(enterpriseProfileStore)
	if !ok {
		return
	}
	syncCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := store.SyncEnterpriseProfile(syncCtx, issuer, subject, userID, claims); err != nil {
		logger.Warnf(ctx, "enterprise_profile_sync_failed; compensation=next_verified_oa_login")
		recordCtx, recordCancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer recordCancel()
		if err := store.RecordEnterpriseProfileFailure(recordCtx, userID); err != nil {
			logger.Warnf(ctx, "enterprise_profile_failure_record_unavailable")
		}
	}
}
