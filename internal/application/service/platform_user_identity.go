package service

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ErrUserVersionRequired indicates that the caller omitted the account version.
var ErrUserVersionRequired = errors.New("expected_updated_at is required; refresh the user list")

// BootstrapSystemAdmin is reserved for the startup first-administrator hook.
func (s *userService) BootstrapSystemAdmin(ctx context.Context, id, email string) (bool, error) {
	store, ok := s.userRepo.(interface {
		BootstrapSystemAdmin(context.Context, string, string) (bool, error)
	})
	if !ok {
		return false, errors.New("bootstrap role store unavailable")
	}
	return store.BootstrapSystemAdmin(ctx, id, email)
}

func (s *userService) GrantSystemAdmin(ctx context.Context, id string) (*types.User, error) {
	if _, ok := ctx.Value(types.PlatformUserExpectedVersionKey{}).(time.Time); !ok {
		return nil, ErrUserVersionRequired
	}
	store, ok := s.userRepo.(interface {
		GrantSystemAdmin(context.Context, string) (*types.User, error)
	})
	if !ok {
		return nil, errors.New("role store unavailable")
	}
	return store.GrantSystemAdmin(ctx, id)
}

func (s *userService) RevokeSystemAdminVersioned(ctx context.Context, id, actor string) (*types.User, error) {
	if _, ok := ctx.Value(types.PlatformUserExpectedVersionKey{}).(time.Time); !ok {
		return nil, ErrUserVersionRequired
	}
	return s.RevokeSystemAdmin(ctx, id, actor)
}

// ErrExternalAccountPassword protects passwords managed by an external identity provider.
var ErrExternalAccountPassword = errors.New("externally managed accounts cannot reset a local password")

func (s *userService) PlatformEmployeeNo(ctx context.Context, id string) (string, error) {
	if store, ok := s.userRepo.(interface {
		PlatformEmployeeNo(context.Context, string) (string, error)
	}); ok {
		return store.PlatformEmployeeNo(ctx, id)
	}
	return "", nil
}

func (s *userService) IsExternalAccount(ctx context.Context, id string) (bool, error) {
	user, err := s.userRepo.GetUserByID(ctx, id)
	if err != nil {
		return false, err
	}
	if user.Preferences.OidcOnlyLogin != nil && *user.Preferences.OidcOnlyLogin {
		return true, nil
	}
	if store, ok := s.userRepo.(interface {
		IsExternalAccount(context.Context, string) (bool, error)
	}); ok {
		return store.IsExternalAccount(ctx, id)
	}
	return false, nil
}
