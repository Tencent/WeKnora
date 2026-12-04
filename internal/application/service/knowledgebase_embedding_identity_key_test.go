package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type identitySecretMarshaler struct{}

func (identitySecretMarshaler) MarshalJSON() ([]byte, error) {
	return nil, errors.New("private-marshaler-secret")
}

func TestEmbeddingIdentityKey_StableOpaqueConfiguration(t *testing.T) {
	a := &types.Model{ID: "first", Name: "bge", Source: types.ModelSourceRemote}
	a.Parameters.APIKey = "private-api-key"
	a.Parameters.CustomHeaders = map[string]string{"X-Route": "a", "X-Space": "b"}
	a.Parameters.MaxConcurrency = 1
	b := *a
	b.ID = "second"
	b.Parameters.MaxConcurrency = 2
	b.Parameters.CustomHeaders = map[string]string{"X-Space": "b", "X-Route": "a"}
	b.Parameters.ExtraConfig = map[string]string{}
	key, err := embeddingIdentityKey(a, 1)
	require.NoError(t, err)
	other, err := embeddingIdentityKey(&b, 2)
	require.NoError(t, err)
	require.Equal(t, key, other)
	require.True(t, strings.HasPrefix(key, "embedding:v2:"))
	require.Len(t, key, len("embedding:v2:")+64)
	require.NotContains(t, key, "private-api-key")
	require.Equal(t, "first", a.ID, "must not mutate the model used for billing/admission")
	require.Equal(t, 1, a.Parameters.MaxConcurrency)
	b.Parameters.CustomHeaders["X-Route"] = "different"
	other, err = embeddingIdentityKey(&b, 2)
	require.NoError(t, err)
	require.NotEqual(t, key, other)
}

func TestEmbeddingIdentityKey_RedactsEncodingErrors(t *testing.T) {
	m := &types.Model{Parameters: types.ModelParameters{
		Spec: &types.ModelSpecOverride{Compat: map[string]any{"private": identitySecretMarshaler{}}},
	}}
	key, err := embeddingIdentityKey(m, 1)
	require.Error(t, err)
	require.Empty(t, key)
	require.NotContains(t, err.Error(), "private-marshaler-secret")
	_, err = embeddingIdentityKey(nil, 1)
	require.Error(t, err)
}
