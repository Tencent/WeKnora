package service

import (
	"context"
	"errors"
)

var ErrExternalAccountPassword = errors.New("externally managed accounts cannot reset a local password")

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
