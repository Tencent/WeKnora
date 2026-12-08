package service

import (
	"context"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type emailLoginRepo struct {
	interfaces.UserRepository
	stored  string
	lookups []string
}

func (r *emailLoginRepo) GetUserByEmail(_ context.Context, email string) (*types.User, error) {
	r.lookups = append(r.lookups, email)
	if email != r.stored {
		return nil, apprepo.ErrUserNotFound
	}
	return &types.User{Email: email}, nil
}

func TestLoginEmailLookupHandlesKeyboardCapitalization(t *testing.T) {
	for _, item := range []struct {
		stored, input string
		lookups       []string
	}{
		{"registered@example.test", " Registered@example.test ", []string{"Registered@example.test", "registered@example.test"}},
		{"Registered@example.test", "Registered@example.test", []string{"Registered@example.test"}},
	} {
		repo := &emailLoginRepo{stored: item.stored}
		svc := &userService{userRepo: repo}
		response, err := svc.Login(context.Background(), &types.LoginRequest{Email: item.input, Password: "test input"})
		require.NoError(t, err)
		require.Equal(t, item.lookups, repo.lookups)
		require.Equal(t, "Account is disabled", response.Message)
	}
}
