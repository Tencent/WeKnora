package runtime

import (
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/models"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDecisionEndpoint(t *testing.T) {
	const workspace = "https://ws-test.cn-beijing.maas.aliyuncs.com"
	const path = "/compatible-mode/v1/systemone"
	ref := Ref{
		Provider: "aliyun", Model: "billing-classifier", ModelType: types.ModelTypeDecision,
		Extra: map[string]string{models.ExtraRemoteModelName: "decision-model"},
	}
	for _, suffix := range []string{"", "/compatible-mode", "/compatible-mode/v1", path + "/"} {
		ref.BaseURL = workspace + suffix
		resolved, err := Resolve(ref)
		require.NoError(t, err)
		require.Empty(t, resolved.API)
		require.Equal(t, []string{"text"}, resolved.Capabilities().Input)

		_, err = resolved.Endpoint(ref.ModelType, Connection{})
		require.ErrorContains(t, err, "API key is required")
		endpoint, err := resolved.Endpoint(ref.ModelType, Connection{
			Credentials: api.Credentials{APIKey: "workspace-key"},
		})
		require.NoError(t, err)
		require.Equal(t, "decision-model", endpoint.Model)
		require.Equal(t, workspace+path, endpoint.Resolve(path))
		req, err := http.NewRequest(http.MethodPost, endpoint.Resolve(path), nil)
		require.NoError(t, err)
		endpoint.Auth(req, nil)
		require.Equal(t, "Bearer workspace-key", req.Header.Get("Authorization"))
	}

	for _, invalid := range []string{"", workspace + "/chat/completions", workspace + "?key=unused"} {
		ref.BaseURL = invalid
		_, err := Resolve(ref)
		require.Error(t, err, invalid)
	}
	ref.BaseURL = workspace
	ref.Provider = "openai"
	_, err := Resolve(ref)
	require.ErrorContains(t, err, "aliyun provider")
}
