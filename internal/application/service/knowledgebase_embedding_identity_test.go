package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestResolveEmbeddingModelKeys_RoutingIsolation(t *testing.T) {
	cases := map[string]func(*types.Model){
		"gateway routing": func(m *types.Model) {
			m.Parameters.CustomHeaders = map[string]string{"X-Embedding-Route": "other-space"}
		},
		"API credential": func(m *types.Model) { m.Parameters.APIKey = "other-private-key" },
		"provider":       func(m *types.Model) { m.Parameters.Provider = "another-provider" },
		"source":         func(m *types.Model) { m.Source = types.ModelSourceLocal },
		"provider option": func(m *types.Model) {
			m.Parameters.ExtraConfig = map[string]string{"deployment": "other-space"}
		},
		"protocol": func(m *types.Model) {
			m.Parameters.Spec = &types.ModelSpecOverride{API: "other-protocol"}
		},
		"protocol compatibility": func(m *types.Model) {
			m.Parameters.Spec = &types.ModelSpecOverride{Compat: map[string]any{"input_type": "other"}}
		},
		"truncation": func(m *types.Model) { m.Parameters.EmbeddingParameters.TruncatePromptTokens = 50 },
		"dimension override": func(m *types.Model) {
			m.Parameters.EmbeddingParameters.SupportsDimensionOverride = true
		},
		"dimension":     func(m *types.Model) { m.Parameters.EmbeddingParameters.Dimension = 768 },
		"signed app ID": func(m *types.Model) { m.Parameters.AppID = "other-app" },
		"signed secret": func(m *types.Model) { m.Parameters.AppSecret = "other-secret" },
		"delimiter collision": func(m *types.Model) {
			m.Name = "bge"
			m.Parameters.BaseURL = "m3|https://embedding.invalid"
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			a := buildModel("a", "bge|m3", "https://embedding.invalid")
			a.Source = types.ModelSourceRemote
			a.Parameters.APIKey = "private-base-credential"
			a.Parameters.EmbeddingParameters.Dimension = 1024
			b := *a
			b.ID = "b"
			change(&b)
			svc := newKBSvcForValidate(&fakeModelSvcForKeys{byID: map[string]*types.Model{"a": a, "b": &b}})
			kbs := []*types.KnowledgeBase{
				{ID: "kb-a", EmbeddingModelID: "a", TenantID: 1},
				{ID: "kb-b", EmbeddingModelID: "b", TenantID: 1},
			}
			keys := svc.ResolveEmbeddingModelKeys(context.Background(), kbs)
			require.NotEqual(t, keys["kb-a"], keys["kb-b"], "different vector spaces must not share a query")
			require.Error(t, svc.validateSameEmbeddingModel(context.Background(), kbs))
			for _, key := range keys {
				require.False(t, strings.Contains(key, "private-base-credential"))
				require.False(t, strings.Contains(key, "other-secret"))
			}
		})
	}
}

func TestResolveEmbeddingModelKeys_UnresolvedTenantIsolation(t *testing.T) {
	svc := newKBSvcForValidate(&fakeModelSvcForKeys{})
	keys := svc.ResolveEmbeddingModelKeys(context.Background(), []*types.KnowledgeBase{
		{ID: "a", EmbeddingModelID: "same-unresolved-id", TenantID: 1},
		{ID: "b", EmbeddingModelID: "same-unresolved-id", TenantID: 2},
		{ID: "wiki", TenantID: 2},
	})
	require.NotEqual(t, keys["a"], keys["b"])
	require.Empty(t, keys["wiki"])
}

type ownerCheckingIdentityModels struct {
	fakeModelSvcForKeys
	t      *testing.T
	owners map[string]uint64
}

func (f *ownerCheckingIdentityModels) GetModelByID(ctx context.Context, id string) (*types.Model, error) {
	require.Equal(f.t, f.owners[id], types.MustTenantIDFromContext(ctx), "resolve under the KB owner")
	return f.fakeModelSvcForKeys.GetModelByID(ctx, id)
}

func TestResolveEmbeddingModelKeys_CloudCredentialTenantIsolation(t *testing.T) {
	a := buildModel("a", "bge-m3", "https://embedding.invalid")
	a.Parameters.Provider = providers.WeKnoraCloudID
	b := *a
	b.ID = "b"
	svc := newKBSvcForValidate(&ownerCheckingIdentityModels{
		fakeModelSvcForKeys: fakeModelSvcForKeys{byID: map[string]*types.Model{"a": a, "b": &b}},
		t:                   t, owners: map[string]uint64{"a": 10, "b": 20},
	})
	keys := svc.ResolveEmbeddingModelKeys(types.WithExecutionTenant(context.Background(), 99), []*types.KnowledgeBase{
		{ID: "a", EmbeddingModelID: "a", TenantID: 10},
		{ID: "b", EmbeddingModelID: "b", TenantID: 20},
	})
	require.NotEqual(t, keys["a"], keys["b"], "factory can resolve different tenant signing credentials")
}

func TestResolveEmbeddingModelKeys_CompatibleConfigurationReuse(t *testing.T) {
	a := buildModel("a", "bge-m3", "https://embedding.invalid")
	a.Parameters.CustomHeaders = map[string]string{"X-Space": "same", "X-Route": "same"}
	a.Parameters.MaxConcurrency = 1
	b := *a
	b.ID = "b"
	b.Parameters.MaxConcurrency = 9
	b.Parameters.CustomHeaders = map[string]string{"X-Route": "same", "X-Space": "same"}
	b.Parameters.ExtraConfig = map[string]string{}
	svc := newKBSvcForValidate(&fakeModelSvcForKeys{byID: map[string]*types.Model{"a": a, "b": &b}})
	kbs := []*types.KnowledgeBase{
		{ID: "a", EmbeddingModelID: "a", TenantID: 1},
		{ID: "b", EmbeddingModelID: "b", TenantID: 2},
	}
	keys := svc.ResolveEmbeddingModelKeys(context.Background(), kbs)
	require.Equal(t, keys["a"], keys["b"], "equivalent model rows must avoid duplicate query calls")
	require.NoError(t, svc.validateSameEmbeddingModel(context.Background(), kbs))
}

func TestResolveEmbeddingModelKeys_UnencodableConfigurationIsolates(t *testing.T) {
	a := buildModel("a", "bge-m3", "https://embedding.invalid")
	a.Parameters.Spec = &types.ModelSpecOverride{Compat: map[string]any{"bad": make(chan int)}}
	b := *a
	b.ID = "b"
	svc := newKBSvcForValidate(&fakeModelSvcForKeys{byID: map[string]*types.Model{"a": a, "b": &b}})
	keys := svc.ResolveEmbeddingModelKeys(context.Background(), []*types.KnowledgeBase{
		{ID: "a", EmbeddingModelID: "a", TenantID: 1},
		{ID: "b", EmbeddingModelID: "b", TenantID: 1},
	})
	require.NotEqual(t, keys["a"], keys["b"])
	require.Equal(t, fmt.Sprintf("unresolved:%d:%s", 1, "a"), keys["a"])
}
