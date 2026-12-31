package handler

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParserEngineCheckOverrides_PreservesStoredSecrets(t *testing.T) {
	body := types.ParserEngineConfig{
		MinerUAPIKey:          types.RedactedSecretPlaceholder,
		MinerUServerAPIKey:    types.RedactedSecretPlaceholder,
		PaddleOCRVLCloudToken: types.RedactedSecretPlaceholder,
		MinerUEndpoint:        "http://mineru-new",
	}
	existing := &types.ParserEngineConfig{
		MinerUAPIKey:          "mineru-secret",
		MinerUServerAPIKey:    "server-secret",
		PaddleOCRVLCloudToken: "paddle-secret",
		MinerUEndpoint:        "http://mineru-old",
	}

	merged := types.MergeParserEngineConfigForUpdate(&body, existing)
	require.NotNil(t, merged)
	overrides := merged.ToOverridesMap()
	assert.Equal(t, "mineru-secret", overrides["mineru_api_key"])
	assert.NotContains(t, overrides, "mineru_server_api_key")
	assert.Equal(t, "paddle-secret", overrides["paddleocr_vl_cloud_token"])
	assert.Equal(t, "http://mineru-new", overrides["mineru_endpoint"])
}

func TestValidateParserEngineCheckEndpointsRejectsSSRF(t *testing.T) {
	for _, cfg := range []*types.ParserEngineConfig{
		{MinerUEndpoint: "http://169.254.169.254/latest/meta-data"},
		{MinerUVLMServerURL: "http://127.0.0.1:8080"},
		{ODLHybridURL: "http://127.0.0.1:5002"},
		{PaddleOCRVLEndpoint: "http://[::1]:8080"},
	} {
		require.Error(t, validateParserEngineCheckEndpoints(cfg))
	}
	require.NoError(t, validateParserEngineCheckEndpoints(&types.ParserEngineConfig{}))
}

func TestFilterParserOverridesForRemoteDocReaderStripsThirdPartySecrets(t *testing.T) {
	cloudAddr := strings.TrimRight(providers.WeKnoraCloudBaseURL, "/") + "/api/v1/doc/reader"
	in := map[string]string{
		"docreader_addr":           cloudAddr,
		"mineru_api_key":           "secret-mineru",
		"mineru_server_api_key":    "secret-mineru-server",
		"paddleocr_vl_cloud_token": "secret-paddle",
		"weknoracloud_app_id":      "wk-app-1",
	}
	// Non-WeKnoraCloud addr keeps all overrides for local docreader.
	local := filterParserOverridesForRemoteDocReader(map[string]string{
		"mineru_api_key": "secret-mineru",
	})
	assert.Equal(t, "secret-mineru", local["mineru_api_key"])

	// When WeKnoraCloud addr is active, third-party cloud tokens are stripped.
	filtered := filterParserOverridesForRemoteDocReader(in)
	assert.NotContains(t, filtered, "mineru_api_key")
	assert.NotContains(t, filtered, "mineru_server_api_key")
	assert.NotContains(t, filtered, "paddleocr_vl_cloud_token")
	assert.Equal(t, "wk-app-1", filtered["weknoracloud_app_id"])
}
