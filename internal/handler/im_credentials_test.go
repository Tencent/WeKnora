package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const testHandlerAESKey = "0123456789abcdef0123456789abcdef"

var handlerTestDBSeq atomic.Int64

type stubHandlerIMAgentService struct {
	interfaces.CustomAgentService
	agents map[string]*types.CustomAgent
}

func (s *stubHandlerIMAgentService) GetAgentByID(_ context.Context, id string) (*types.CustomAgent, error) {
	if a, ok := s.agents[id]; ok {
		return a, nil
	}
	return nil, nil
}

func setupIMHandlerTestEnv(t *testing.T, tenantID uint64, agentID string) (*gin.Engine, *im.Service, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := fmt.Sprintf("file:im-handler-creds-%s-%d?mode=memory&cache=shared", t.Name(), handlerTestDBSeq.Add(1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, sqlErr := db.DB(); sqlErr == nil {
			_ = sqlDB.Close()
		}
	})

	require.NoError(t, db.Exec(`CREATE TABLE im_channels (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		agent_id TEXT NOT NULL,
		platform TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		enabled NUMERIC NOT NULL DEFAULT 1,
		mode TEXT NOT NULL DEFAULT 'websocket',
		output_mode TEXT NOT NULL DEFAULT 'stream',
		locale TEXT NOT NULL DEFAULT '',
		knowledge_base_id TEXT DEFAULT '',
		bot_identity TEXT NOT NULL DEFAULT '',
		session_mode TEXT NOT NULL DEFAULT 'user',
		credentials TEXT NOT NULL DEFAULT '{}',
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE custom_agents (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		deleted_at DATETIME
	)`).Error)
	require.NoError(t, db.Exec(
		`INSERT INTO custom_agents (id, tenant_id, name) VALUES (?, ?, ?)`,
		agentID, tenantID, "测试智能体",
	).Error)

	agentSvc := &stubHandlerIMAgentService{
		agents: map[string]*types.CustomAgent{
			agentID: {ID: agentID, TenantID: tenantID, Name: "测试智能体"},
		},
	}
	imSvc := im.NewService(db, nil, nil, nil, agentSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(imSvc.Stop)

	h := NewIMHandler(imSvc)
	router := gin.New()
	router.POST("/agents/:id/im-channels", h.CreateIMChannel)
	router.GET("/agents/:id/im-channels", h.ListIMChannels)
	router.GET("/im-channels", h.ListAllIMChannels)
	router.PUT("/im-channels/:id", h.UpdateIMChannel)
	router.POST("/im-channels/:id/toggle", h.ToggleIMChannel)

	return router, imSvc, db
}

func doIMJSONRequest(
	t *testing.T,
	router *gin.Engine,
	method, path, body string,
	tenantID uint64,
) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), types.TenantIDContextKey, tenantID))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func assertNoIMSecretLeak(t *testing.T, body string, secrets ...string) {
	t.Helper()
	assert.NotContains(t, body, `"credentials"`, "HTTP response must not include credentials field")
	assert.NotContains(t, body, utils.EncPrefix, "HTTP response must not include encrypted ciphertext")
	for _, secret := range secrets {
		assert.NotContains(t, body, secret, "HTTP response leaked secret %q", secret)
	}
}

func TestIMChannelEndpoints_NeverReturnCredentialsAndEncryptAtRest(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testHandlerAESKey)

	const (
		tenantID = uint64(42)
		agentID  = "agent-im-sec-1"
	)
	router, imSvc, db := setupIMHandlerTestEnv(t, tenantID, agentID)

	secrets := []string{
		"feishu-app-secret-001",
		"corp-secret-002",
		"encoding-aes-key-003",
		"bot-token-004",
	}

	// 1. CreateIMChannel must omit credentials in response and encrypt at rest in DB.
	createPayload := fmt.Sprintf(`{
		"platform": "feishu",
		"name": "客服机器人",
		"mode": "webhook",
		"output_mode": "full",
		"enabled": true,
		"credentials": {
			"app_id": "cli_create_1",
			"app_secret": %q,
			"corp_secret": %q,
			"encoding_aes_key": %q,
			"bot_token": %q
		}
	}`, secrets[0], secrets[1], secrets[2], secrets[3])

	createRec := doIMJSONRequest(t, router, http.MethodPost, "/agents/"+agentID+"/im-channels", createPayload, tenantID)
	require.Equal(t, http.StatusOK, createRec.Code, createRec.Body.String())
	assertNoIMSecretLeak(t, createRec.Body.String(), secrets...)

	var createResp struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &createResp))
	require.NotEmpty(t, createResp.Data.ID)
	assert.Equal(t, "客服机器人", createResp.Data.Name)
	assert.True(t, createResp.Data.Enabled)
	assert.True(t, createResp.Data.CredentialsConfigured)
	channelID := createResp.Data.ID

	// Verify DB row stores AES-GCM ciphertext, not plaintext.
	var rawDB string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", channelID).Scan(&rawDB).Error)
	assert.Contains(t, rawDB, utils.EncPrefix)
	for _, secret := range secrets {
		assert.NotContains(t, rawDB, secret)
	}

	// 2. ListIMChannels & ListAllIMChannels must not leak credentials.
	listRec := doIMJSONRequest(t, router, http.MethodGet, "/agents/"+agentID+"/im-channels", "", tenantID)
	require.Equal(t, http.StatusOK, listRec.Code)
	assertNoIMSecretLeak(t, listRec.Body.String(), secrets...)

	listAllRec := doIMJSONRequest(t, router, http.MethodGet, "/im-channels", "", tenantID)
	require.Equal(t, http.StatusOK, listAllRec.Code)
	assertNoIMSecretLeak(t, listAllRec.Body.String(), secrets...)

	// 3. ToggleIMChannel must flip enabled (true -> false -> true) without leaking credentials.
	toggleOffRec := doIMJSONRequest(t, router, http.MethodPost, "/im-channels/"+channelID+"/toggle", "", tenantID)
	require.Equal(t, http.StatusOK, toggleOffRec.Code, toggleOffRec.Body.String())
	assertNoIMSecretLeak(t, toggleOffRec.Body.String(), secrets...)

	var toggleResp struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(toggleOffRec.Body.Bytes(), &toggleResp))
	assert.False(t, toggleResp.Data.Enabled)
	assert.True(t, toggleResp.Data.CredentialsConfigured)

	toggleOnRec := doIMJSONRequest(t, router, http.MethodPost, "/im-channels/"+channelID+"/toggle", "", tenantID)
	require.Equal(t, http.StatusOK, toggleOnRec.Code, toggleOnRec.Body.String())
	assertNoIMSecretLeak(t, toggleOnRec.Body.String(), secrets...)
	require.NoError(t, json.Unmarshal(toggleOnRec.Body.Bytes(), &toggleResp))
	assert.True(t, toggleResp.Data.Enabled)

	// 4. UpdateIMChannel metadata-only (credentials omitted, null, or empty {})
	// preserves stored secrets & never leaks them.
	for _, payload := range []string{
		`{"name":"客服机器人-改名"}`,
		`{"name":"客服机器人-改名2","credentials":null}`,
		`{"name":"客服机器人-改名3","credentials":{}}`,
	} {
		metaUpdateRec := doIMJSONRequest(
			t, router, http.MethodPut, "/im-channels/"+channelID, payload, tenantID,
		)
		require.Equal(t, http.StatusOK, metaUpdateRec.Code, metaUpdateRec.Body.String())
		assertNoIMSecretLeak(t, metaUpdateRec.Body.String(), secrets...)
	}

	var updateResp struct {
		Data im.IMChannelSummary `json:"data"`
	}
	metaRec := doIMJSONRequest(
		t, router, http.MethodPut, "/im-channels/"+channelID,
		`{"name":"客服机器人-改名","credentials":{}}`, tenantID,
	)
	require.Equal(t, http.StatusOK, metaRec.Code)
	require.NoError(t, json.Unmarshal(metaRec.Body.Bytes(), &updateResp))
	assert.Equal(t, "客服机器人-改名", updateResp.Data.Name)
	assert.True(t, updateResp.Data.CredentialsConfigured)

	loaded, err := imSvc.GetChannelByID(channelID)
	require.NoError(t, err)
	creds, err := im.ParseCredentials(loaded.Credentials)
	require.NoError(t, err)
	assert.Equal(t, secrets[0], creds["app_secret"], "metadata-only update must preserve stored credentials")

	// 4b. Metadata-only PUT while SYSTEM_AES_KEY is temporarily unset must NOT
	// wipe stored encrypted credentials or bot_identity.
	var encryptedBefore string
	err = db.Raw("SELECT credentials FROM im_channels WHERE id = ?", channelID).Scan(&encryptedBefore).Error
	require.NoError(t, err)
	t.Setenv("SYSTEM_AES_KEY", "")
	keyUnsetRec := doIMJSONRequest(
		t, router, http.MethodPut, "/im-channels/"+channelID,
		`{"name":"客服机器人-无密钥改名"}`, tenantID,
	)
	require.Equal(t, http.StatusOK, keyUnsetRec.Code, keyUnsetRec.Body.String())
	assertNoIMSecretLeak(t, keyUnsetRec.Body.String(), secrets...)
	var encryptedAfter, identityAfter string
	err = db.Raw("SELECT credentials FROM im_channels WHERE id = ?", channelID).Scan(&encryptedAfter).Error
	require.NoError(t, err)
	err = db.Raw("SELECT bot_identity FROM im_channels WHERE id = ?", channelID).Scan(&identityAfter).Error
	require.NoError(t, err)
	assert.Equal(t, encryptedBefore, encryptedAfter)
	assert.Equal(t, "feishu:cli_create_1", identityAfter)
	t.Setenv("SYSTEM_AES_KEY", testHandlerAESKey)

	// 5. UpdateIMChannel replacing credentials encrypts new secrets at rest and omits them from response.
	const rotatedSecret = "feishu-rotated-secret-999"
	credUpdateRec := doIMJSONRequest(
		t, router, http.MethodPut, "/im-channels/"+channelID,
		fmt.Sprintf(`{"credentials":{"app_id":"cli_create_1","app_secret":%q}}`, rotatedSecret), tenantID,
	)
	require.Equal(t, http.StatusOK, credUpdateRec.Code, credUpdateRec.Body.String())
	assertNoIMSecretLeak(t, credUpdateRec.Body.String(), append(secrets, rotatedSecret)...)

	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", channelID).Scan(&rawDB).Error)
	assert.Contains(t, rawDB, utils.EncPrefix)
	assert.NotContains(t, rawDB, rotatedSecret)

	loaded, err = imSvc.GetChannelByID(channelID)
	require.NoError(t, err)
	creds, err = im.ParseCredentials(loaded.Credentials)
	require.NoError(t, err)
	assert.Equal(t, rotatedSecret, creds["app_secret"])

	// 6. Cross-tenant & missing channel requests return 404.
	foreignToggle := doIMJSONRequest(t, router, http.MethodPost, "/im-channels/"+channelID+"/toggle", "", 999)
	assert.Equal(t, http.StatusNotFound, foreignToggle.Code)
	missingToggle := doIMJSONRequest(t, router, http.MethodPost, "/im-channels/nonexistent/toggle", "", tenantID)
	assert.Equal(t, http.StatusNotFound, missingToggle.Code)
	foreignUpdate := doIMJSONRequest(t, router, http.MethodPut, "/im-channels/"+channelID, `{"name":"x"}`, 999)
	assert.Equal(t, http.StatusNotFound, foreignUpdate.Code)
}

func TestIMChannelEndpoints_RejectNonObjectCredentials(t *testing.T) {
	const (
		tenantID = uint64(42)
		agentID  = "agent-im-bad-creds"
	)
	router, _, _ := setupIMHandlerTestEnv(t, tenantID, agentID)

	for _, bad := range []string{`"string"`, `[1,2,3]`, `123`} {
		rec := doIMJSONRequest(
			t, router, http.MethodPost, "/agents/"+agentID+"/im-channels",
			fmt.Sprintf(`{"platform":"feishu","credentials":%s}`, bad), tenantID,
		)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "create should reject credentials=%s", bad)
	}

	createRec := doIMJSONRequest(
		t, router, http.MethodPost, "/agents/"+agentID+"/im-channels",
		`{"platform":"feishu","enabled":false,"credentials":{"app_id":"cli_ok","app_secret":"sec"}}`, tenantID,
	)
	require.Equal(t, http.StatusOK, createRec.Code)
	var created struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))

	for _, bad := range []string{`"string"`, `[1,2,3]`, `123`} {
		rec := doIMJSONRequest(
			t, router, http.MethodPut, "/im-channels/"+created.Data.ID,
			fmt.Sprintf(`{"credentials":%s}`, bad), tenantID,
		)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "update should reject credentials=%s", bad)
	}
}

func TestIMChannelEndpoints_MattermostNeverLeaksOutgoingToken(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testHandlerAESKey)

	const (
		tenantID = uint64(42)
		agentID  = "agent-im-mm"
		outTok   = "mm-outgoing-secret-token-xyz"
		botTok   = "mm-bot-secret-token-abc"
	)
	router, _, db := setupIMHandlerTestEnv(t, tenantID, agentID)

	payload := fmt.Sprintf(`{
		"platform": "mattermost",
		"name": "MM Bot",
		"mode": "webhook",
		"credentials": {
			"site_url": "https://mm.example.com",
			"bot_token": %q,
			"outgoing_token": %q
		}
	}`, botTok, outTok)

	createRec := doIMJSONRequest(t, router, http.MethodPost, "/agents/"+agentID+"/im-channels", payload, tenantID)
	require.Equal(t, http.StatusOK, createRec.Code, createRec.Body.String())
	assertNoIMSecretLeak(t, createRec.Body.String(), botTok, outTok)

	var created struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))

	var rawDB, botID string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", created.Data.ID).Scan(&rawDB).Error)
	require.NoError(t, db.Raw("SELECT bot_identity FROM im_channels WHERE id = ?", created.Data.ID).Scan(&botID).Error)
	assert.NotContains(t, rawDB, outTok)
	assert.NotContains(t, rawDB, botTok)
	assert.NotContains(t, botID, outTok, "bot_identity in DB must not store raw outgoing_token")

	for _, req := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/agents/" + agentID + "/im-channels", ""},
		{http.MethodGet, "/im-channels", ""},
		{http.MethodPut, "/im-channels/" + created.Data.ID, `{"name":"MM Bot 2"}`},
		{http.MethodPost, "/im-channels/" + created.Data.ID + "/toggle", ""},
	} {
		rec := doIMJSONRequest(t, router, req.method, req.path, req.body, tenantID)
		require.Equal(t, http.StatusOK, rec.Code, "%s %s: %s", req.method, req.path, rec.Body.String())
		assertNoIMSecretLeak(t, rec.Body.String(), botTok, outTok)
	}
}
