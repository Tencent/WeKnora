package im

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const (
	testIMKeyA = "0123456789abcdef0123456789abcdef"
	testIMKeyB = "fedcba9876543210fedcba9876543210"
)

func TestCredentials_RoundTripAndRuntimeParity(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-enc")
	t.Cleanup(svc.Stop)

	var (
		mu             sync.Mutex
		seenByFactory  = make(map[string]map[string]any)
		factoryStarts  int
		capturedCancel int
	)
	for _, platform := range []string{"feishu", "wecom", "telegram", "yunzhijia", "mattermost"} {
		p := platform
		svc.RegisterAdapterFactory(p, func(
			_ context.Context,
			ch *IMChannel,
			_ func(context.Context, *IncomingMessage) error,
		) (Adapter, context.CancelFunc, error) {
			creds, err := ParseCredentials(ch.Credentials)
			if err != nil {
				return nil, nil, err
			}
			mu.Lock()
			seenByFactory[ch.ID] = creds
			factoryStarts++
			mu.Unlock()
			var once sync.Once
			return &lifecycleTestAdapter{}, func() {
				once.Do(func() {
					mu.Lock()
					capturedCancel++
					mu.Unlock()
				})
			}, nil
		})
	}

	cases := []struct {
		name           string
		platform       string
		mode           string
		rawCreds       string
		secretStrings  []string
		wantIdentity   string
		checkNonString func(t *testing.T, creds map[string]any)
	}{
		{
			name:     "feishu webhook secrets",
			platform: "feishu",
			mode:     "webhook",
			rawCreds: `{"app_id":"cli_feishu_1","app_secret":"fs-secret-中文密钥",` +
				`"verification_token":"fs-verify-tok","encrypt_key":"fs-enc-key"}`,
			secretStrings: []string{"cli_feishu_1", "fs-secret-中文密钥", "fs-verify-tok", "fs-enc-key"},
			wantIdentity:  "feishu:cli_feishu_1",
		},
		{
			name:     "wecom webhook with integer agent id",
			platform: "wecom",
			mode:     "webhook",
			rawCreds: `{"corp_id":"ww_corp_1","agent_secret":"wecom-agent-sec",` +
				`"token":"wecom-tok","encoding_aes_key":"wecom-aes-43chars","corp_agent_id":1000002}`,
			secretStrings: []string{"ww_corp_1", "wecom-agent-sec", "wecom-tok", "wecom-aes-43chars"},
			wantIdentity:  "wecom:wh:ww_corp_1:1000002",
			checkNonString: func(t *testing.T, creds map[string]any) {
				assert.EqualValues(t, 1000002, creds["corp_agent_id"])
			},
		},
		{
			name:          "telegram bot token",
			platform:      "telegram",
			mode:          "webhook",
			rawCreds:      `{"bot_token":"123456:tg-secret-token","secret_token":"tg-webhook-sec"}`,
			secretStrings: []string{"123456:tg-secret-token", "tg-webhook-sec"},
			wantIdentity:  "telegram:123456",
		},
		{
			name:     "yunzhijia url token and timeout",
			platform: "yunzhijia",
			mode:     "webhook",
			rawCreds: `{"send_msg_url":"https://www.yunzhijia.com/gateway/robot/webhook/send?yzjtoken=yzj-secret",` +
				`"secret":"yzj-sign-secret","app_secret":"yzj-app-secret","timeout_seconds":15}`,
			secretStrings: []string{"yzj-secret", "yzj-sign-secret", "yzj-app-secret"},
			checkNonString: func(t *testing.T, creds map[string]any) {
				assert.EqualValues(t, 15, creds["timeout_seconds"])
			},
		},
		{
			name:     "mattermost bool and nested credentials",
			platform: "mattermost",
			mode:     "webhook",
			rawCreds: `{"site_url":"https://mm.example.com","bot_token":"mm-bot-tok",` +
				`"outgoing_token":"mm-out-tok","post_to_main":true,` +
				`"nested":{"token":"nested-sec"},"list":["arr-sec",42]}`,
			secretStrings: []string{"mm-bot-tok", "mm-out-tok", "nested-sec", "arr-sec"},
			wantIdentity:  fmt.Sprintf("mattermost:wh:sha256:%x", sha256.Sum256([]byte("mm-out-tok"))),
			checkNonString: func(t *testing.T, creds map[string]any) {
				assert.Equal(t, true, creds["post_to_main"])
				nested, ok := creds["nested"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "nested-sec", nested["token"])
				list, ok := creds["list"].([]any)
				require.True(t, ok)
				assert.Equal(t, "arr-sec", list[0])
				assert.EqualValues(t, 42, list[1])
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := &IMChannel{
				ID:          uuid.New().String(),
				TenantID:    1,
				AgentID:     "agent-1",
				Platform:    tc.platform,
				Name:        tc.name,
				Enabled:     true,
				Mode:        tc.mode,
				OutputMode:  "full",
				SessionMode: string(SessionModeUser),
				Credentials: Credentials(tc.rawCreds),
			}
			require.NoError(t, svc.CreateChannel(ch))

			// In-memory credentials must remain plaintext (not mutated by Value()).
			for _, secret := range tc.secretStrings {
				assert.Contains(t, string(ch.Credentials), secret)
			}
			assert.NotContains(t, string(ch.Credentials), utils.EncPrefix)
			if tc.wantIdentity != "" {
				assert.Equal(t, tc.wantIdentity, ch.BotIdentity)
			}

			// Raw DB column must contain enc:v1: ciphertext and zero plaintext secrets.
			var rawDB string
			require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawDB).Error)
			for _, secret := range tc.secretStrings {
				assert.NotContains(t, rawDB, secret, "plaintext secret must not be stored in DB")
			}
			var rawMap map[string]any
			require.NoError(t, json.Unmarshal([]byte(rawDB), &rawMap))
			assertAllStringsEncrypted(t, rawMap)

			// Adapter factory must have received decrypted plaintext immediately.
			mu.Lock()
			factoryCreds := seenByFactory[ch.ID]
			startsBefore := factoryStarts
			mu.Unlock()
			require.NotNil(t, factoryCreds)
			if tc.checkNonString != nil {
				tc.checkNonString(t, factoryCreds)
			}

			// Reload from DB transparently decrypts credentials.
			reloaded, err := svc.GetChannelByID(ch.ID)
			require.NoError(t, err)
			reloadedCreds, err := ParseCredentials(reloaded.Credentials)
			require.NoError(t, err)
			expectedCreds, err := ParseCredentials([]byte(tc.rawCreds))
			require.NoError(t, err)
			assert.Equal(t, expectedCreds, reloadedCreds)

			// EnsureChannelAdapter must NOT rebuild adapter despite random AES-GCM nonces.
			_, _, err = svc.EnsureChannelAdapter(ch.ID)
			require.NoError(t, err)
			mu.Lock()
			assert.Equal(t, startsBefore, factoryStarts, "reloading encrypted row must not trigger adapter rebuild")
			mu.Unlock()
		})
	}
}

func TestCredentials_LegacyPlaintextCompatibility(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-legacy")
	t.Cleanup(svc.Stop)

	const id = "legacy-ch-1"
	const legacyPlain = `{"app_id":"cli_legacy","app_secret":"legacy-plain-secret"}`
	require.NoError(t, db.Exec(
		`INSERT INTO im_channels (
			id, tenant_id, agent_id, platform, name, enabled, mode,
			output_mode, locale, knowledge_base_id, bot_identity, session_mode, credentials
		) VALUES (
			?, 1, 'agent-1', 'feishu', 'legacy', 0, 'webhook',
			'full', '', '', 'feishu:cli_legacy', 'user', ?
		)`,
		id, legacyPlain,
	).Error)

	loaded, err := svc.GetChannelByID(id)
	require.NoError(t, err)
	creds, err := ParseCredentials(loaded.Credentials)
	require.NoError(t, err)
	assert.Equal(t, "legacy-plain-secret", creds["app_secret"])
	assert.True(t, SummarizeIMChannel(*loaded).CredentialsConfigured)

	// Re-saving upgrades the legacy row to AES-GCM ciphertext at rest.
	loaded.Name = "legacy-upgraded"
	require.NoError(t, svc.UpdateChannel(loaded))

	var rawDB string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", id).Scan(&rawDB).Error)
	assert.NotContains(t, rawDB, "legacy-plain-secret")
	assert.Contains(t, rawDB, utils.EncPrefix)
}

func TestCredentials_MissingOrRotatedKeyDegradesGracefully(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-rotate")
	t.Cleanup(svc.Stop)

	ch := &IMChannel{
		ID:          "ch-rotate",
		TenantID:    7,
		AgentID:     "agent-1",
		Platform:    "wecom",
		Name:        "wecom-bot",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"corp_id":"ww1","agent_secret":"top-sec","corp_agent_id":10001}`),
	}
	require.NoError(t, svc.CreateChannel(ch))

	for _, tc := range []struct {
		name string
		key  string
	}{
		{name: "missing key", key: ""},
		{name: "rotated key", key: testIMKeyB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SYSTEM_AES_KEY", tc.key)

			list, err := svc.ListChannelsByAgent("agent-1", 7)
			require.NoError(t, err)
			require.Len(t, list, 1)

			assert.NotContains(t, string(list[0].Credentials), utils.EncPrefix)
			assert.NotContains(t, string(list[0].Credentials), "top-sec")

			creds, err := ParseCredentials(list[0].Credentials)
			require.NoError(t, err)
			assert.Equal(t, "", creds["corp_id"])
			assert.Equal(t, "", creds["agent_secret"])
			assert.EqualValues(t, 10001, creds["corp_agent_id"])

			summary := SummarizeIMChannel(list[0])
			assert.False(t, summary.CredentialsConfigured, "unreadable encrypted row must report not configured")
		})
	}
}

func TestToggleChannel_PreservesCredentialsWhenKeyMissing(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-toggle")
	t.Cleanup(svc.Stop)

	ch := &IMChannel{
		ID:          "ch-toggle-safe",
		TenantID:    9,
		AgentID:     "agent-1",
		Platform:    "feishu",
		Name:        "feishu-bot",
		Enabled:     true,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"app_id":"cli_toggle","app_secret":"keep-me-safe"}`),
	}
	require.NoError(t, svc.CreateChannel(ch))

	var rawBefore string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawBefore).Error)
	require.Contains(t, rawBefore, utils.EncPrefix)

	// Toggle while SYSTEM_AES_KEY is temporarily unset must NOT wipe DB ciphertext or bot_identity.
	t.Setenv("SYSTEM_AES_KEY", "")
	toggled, err := svc.ToggleChannel(ch.ID, 9)
	require.NoError(t, err)
	assert.False(t, toggled.Enabled)

	var rawAfter, botIdentityAfter string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawAfter).Error)
	require.NoError(t, db.Raw("SELECT bot_identity FROM im_channels WHERE id = ?", ch.ID).Scan(&botIdentityAfter).Error)
	assert.Equal(t, rawBefore, rawAfter)
	assert.Equal(t, "feishu:cli_toggle", botIdentityAfter)

	// Restoring key recovers the exact original credentials.
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)
	restored, err := svc.GetChannelByID(ch.ID)
	require.NoError(t, err)
	creds, err := ParseCredentials(restored.Credentials)
	require.NoError(t, err)
	assert.Equal(t, "keep-me-safe", creds["app_secret"])
}

func TestCredentials_PassthroughWhenNoKey(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", "")

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-plain")
	t.Cleanup(svc.Stop)

	ch := &IMChannel{
		ID:          "ch-plain",
		TenantID:    1,
		AgentID:     "agent-1",
		Platform:    "feishu",
		Name:        "plain-bot",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"app_id":"cli_plain","app_secret":"plain-sec"}`),
	}
	require.NoError(t, svc.CreateChannel(ch))

	var rawDB string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawDB).Error)
	assert.Contains(t, rawDB, "plain-sec")
	assert.NotContains(t, rawDB, utils.EncPrefix)
}

func TestCredentials_EmptyNullInvalidAndJSONTag(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	for _, empty := range []Credentials{nil, Credentials(""), Credentials("null")} {
		v, err := empty.Value()
		require.NoError(t, err)
		assert.Equal(t, []byte("{}"), v)
	}

	for _, bad := range [][]byte{[]byte(`"str"`), []byte(`[1,2,3]`), []byte(`123`), []byte(`{"a":1}{}`)} {
		_, err := Credentials(bad).Value()
		assert.Error(t, err)
		assert.Error(t, ValidateCredentialsJSON(bad))
	}

	// Struct-level json:"-" prevents accidental serialization even outside SummarizeIMChannel.
	ch := IMChannel{
		ID:          "ch-json-guard",
		Platform:    "feishu",
		Credentials: Credentials(`{"app_secret":"never-serialize-me"}`),
	}
	encoded, err := json.Marshal(ch)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "never-serialize-me")
	assert.NotContains(t, string(encoded), `"credentials"`)
}

func TestEncryptedCredentials_PreventsCiphertextDecryptionOracle(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-oracle")
	t.Cleanup(svc.Stop)

	// Simulate an existing enc:v1: ciphertext stolen from another table/tenant.
	const victimSecret = "victim-super-secret-api-key"
	victimCiphertext, err := utils.EncryptAESGCM(victimSecret, []byte(testIMKeyA))
	require.NoError(t, err)

	ch := &IMChannel{
		ID:          "ch-oracle",
		TenantID:    2,
		AgentID:     "agent-2",
		Platform:    "feishu",
		Name:        "oracle-probe",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(fmt.Sprintf(`{"app_id":%q,"app_secret":"x"}`, victimCiphertext)),
	}
	require.NoError(t, svc.CreateChannel(ch))

	// Stored DB row must double-wrap the caller's enc:v1: value rather than
	// storing it verbatim.
	var rawDB string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawDB).Error)
	assert.NotContains(t, rawDB, victimCiphertext)
	assert.NotContains(t, rawDB, victimSecret)

	// Reloading and re-saving must yield the literal caller string, NEVER the
	// decrypted victim secret in Credentials or BotIdentity.
	reloaded, err := svc.GetChannelByID(ch.ID)
	require.NoError(t, err)
	assert.NotContains(t, string(reloaded.Credentials), victimSecret)
	creds, err := ParseCredentials(reloaded.Credentials)
	require.NoError(t, err)
	assert.Equal(t, victimCiphertext, creds["app_id"])

	reloaded.Name = "oracle-probe-updated"
	require.NoError(t, svc.UpdateChannel(reloaded))
	assert.NotContains(t, reloaded.BotIdentity, victimSecret)
	assert.NotContains(t, SummarizeIMChannel(*reloaded).BotIdentity, victimSecret)

	// Without SYSTEM_AES_KEY, Value() must refuse to persist raw enc:v1:
	// strings so an unencrypted replica cannot plant ciphertext for an
	// encrypted replica to later decrypt.
	t.Setenv("SYSTEM_AES_KEY", "")
	_, err = Credentials(fmt.Sprintf(`{"app_id":%q}`, victimCiphertext)).Value()
	require.Error(t, err)
}

func TestCredentials_ScanIsolatesLegacyMalformedRows(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-malformed")
	t.Cleanup(svc.Stop)

	require.NoError(t, db.Exec(
		`INSERT INTO im_channels (
			id, tenant_id, agent_id, platform, name, enabled, mode,
			output_mode, locale, knowledge_base_id, bot_identity, session_mode, credentials
		) VALUES (
			'ch-bad-json', 1, 'agent-1', 'feishu', 'bad-legacy', 0, 'webhook',
			'full', '', '', '', 'user', '["not-an-object"]'
		)`,
	).Error)

	healthy := &IMChannel{
		ID:          "ch-good",
		TenantID:    1,
		AgentID:     "agent-1",
		Platform:    "feishu",
		Name:        "good",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"app_id":"cli_good","app_secret":"good-sec"}`),
	}
	require.NoError(t, svc.CreateChannel(healthy))

	channels, err := svc.ListChannelsByAgent("agent-1", 1)
	require.NoError(t, err)
	require.Len(t, channels, 2)
	for _, ch := range channels {
		if ch.ID == "ch-bad-json" {
			assert.False(t, SummarizeIMChannel(ch).CredentialsConfigured)
		}
		if ch.ID == "ch-good" {
			assert.True(t, SummarizeIMChannel(ch).CredentialsConfigured)
		}
	}
}

func TestUpdateChannel_DoesNotResurrectSoftDeletedRow(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-del-race")
	t.Cleanup(svc.Stop)

	ch := &IMChannel{
		ID:          "ch-del-race",
		TenantID:    1,
		AgentID:     "agent-1",
		Platform:    "feishu",
		Name:        "to-delete",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"app_id":"cli_del","app_secret":"sec-del"}`),
	}
	require.NoError(t, svc.CreateChannel(ch))
	require.NoError(t, svc.DeleteChannel(ch.ID, 1))

	ch.Name = "should-not-resurrect"
	err := svc.UpdateChannel(ch)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	_, err = svc.GetChannelByID(ch.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestBotIdentity_HashesMattermostAndHidesCrossTenantDetails(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE custom_agents (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		deleted_at DATETIME
	)`).Error)
	require.NoError(t, db.Exec(
		`INSERT INTO custom_agents (id, tenant_id, name) VALUES ('agent-1', 1, 'Agent One')`,
	).Error)

	svc := newLifecycleTestService(db, nil, "instance-bot-id")
	t.Cleanup(svc.Stop)

	// Colon-less Telegram token must never leak raw token into bot_identity.
	tgBad := &IMChannel{
		Platform:    "telegram",
		Credentials: Credentials(`{"bot_token":"raw-secret-no-colon"}`),
	}
	assert.Empty(t, tgBad.computeBotIdentity())

	// Legacy unhashed Mattermost row — even if the raw token happens to be
	// 64 lowercase hex characters, HTTP summaries & tenant overview must still
	// hash it rather than guessing by shape, and duplicate detection must still
	// catch the same token.
	const rawMMToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	require.NoError(t, db.Exec(
		`INSERT INTO im_channels (
			id, tenant_id, agent_id, platform, name, enabled, mode,
			output_mode, locale, knowledge_base_id, bot_identity, session_mode, credentials
		) VALUES (
			'mm-legacy', 1, 'agent-1', 'mattermost', 'Tenant1 Secret Bot', 0, 'webhook',
			'full', '', '', ?, 'user', ?
		)`,
		"mattermost:wh:"+rawMMToken,
		fmt.Sprintf(`{"outgoing_token":%q}`, rawMMToken),
	).Error)

	legacyLoaded, err := svc.GetChannelByID("mm-legacy")
	require.NoError(t, err)
	summary := SummarizeIMChannel(*legacyLoaded)
	assert.NotContains(t, summary.BotIdentity, rawMMToken)
	assert.Equal(t, hashMattermostBotIdentity(rawMMToken), summary.BotIdentity)

	overview, err := svc.ListChannelsByTenant(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, overview, 1)
	assert.NotContains(t, overview[0].BotIdentity, rawMMToken)
	assert.Equal(t, hashMattermostBotIdentity(rawMMToken), overview[0].BotIdentity)

	// Foreign tenant trying to bind the same Mattermost token must be rejected
	// as duplicate_bot WITHOUT leaking tenant 1's channel name or UUID.
	dupForeign := &IMChannel{
		ID:          "mm-foreign",
		TenantID:    2,
		AgentID:     "agent-2",
		Platform:    "mattermost",
		Name:        "Foreign Bot",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(fmt.Sprintf(`{"outgoing_token":%q}`, rawMMToken)),
	}
	err = svc.CreateChannel(dupForeign)
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "duplicate_bot:"))
	assert.NotContains(t, err.Error(), "Tenant1 Secret Bot")
	assert.NotContains(t, err.Error(), "mm-legacy")

	// Same tenant duplicate still identifies its own conflicting channel.
	dupSame := *dupForeign
	dupSame.ID = "mm-same"
	dupSame.TenantID = 1
	err = svc.CreateChannel(&dupSame)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Tenant1 Secret Bot")
}

func TestUpdateChannelMetadata_PreservesEncryptedCredentialsWhenKeyMissing(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-meta")
	t.Cleanup(svc.Stop)

	ch := &IMChannel{
		ID:          "ch-meta-safe",
		TenantID:    11,
		AgentID:     "agent-1",
		Platform:    "feishu",
		Name:        "original-name",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"app_id":"cli_meta","app_secret":"keep-meta-safe"}`),
	}
	require.NoError(t, svc.CreateChannel(ch))

	var rawBefore string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawBefore).Error)

	// Temporarily unset key, load channel (blanking credentials in memory),
	// and perform a metadata-only update.
	t.Setenv("SYSTEM_AES_KEY", "")
	loaded, err := svc.GetChannelByIDAndTenant(ch.ID, 11)
	require.NoError(t, err)
	loaded.Name = "renamed-while-key-unset"
	require.NoError(t, svc.UpdateChannelMetadata(loaded, false))

	var rawAfter, botIdentityAfter string
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", ch.ID).Scan(&rawAfter).Error)
	require.NoError(t, db.Raw("SELECT bot_identity FROM im_channels WHERE id = ?", ch.ID).Scan(&botIdentityAfter).Error)
	assert.Equal(t, rawBefore, rawAfter)
	assert.Equal(t, "feishu:cli_meta", botIdentityAfter)

	// Restoring key recovers original credentials with updated name.
	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)
	restored, err := svc.GetChannelByID(ch.ID)
	require.NoError(t, err)
	assert.Equal(t, "renamed-while-key-unset", restored.Name)
	creds, err := ParseCredentials(restored.Credentials)
	require.NoError(t, err)
	assert.Equal(t, "keep-meta-safe", creds["app_secret"])
}

func TestCredentials_PostgreSQLRoundTrip(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("WEKNORA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN"))
	}
	if dsn == "" {
		t.Skip("set WEKNORA_TEST_POSTGRES_DSN or WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL test")
	}

	t.Setenv("SYSTEM_AES_KEY", testIMKeyA)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	// Ensure table exists in the target test database (idempotent).
	require.NoError(t, db.Exec(`
		CREATE TABLE IF NOT EXISTS im_channels (
			id VARCHAR(36) PRIMARY KEY,
			tenant_id BIGINT NOT NULL,
			agent_id VARCHAR(36) NOT NULL,
			platform VARCHAR(20) NOT NULL,
			name VARCHAR(255) NOT NULL DEFAULT '',
			enabled BOOLEAN NOT NULL DEFAULT true,
			mode VARCHAR(20) NOT NULL DEFAULT 'websocket',
			output_mode VARCHAR(20) NOT NULL DEFAULT 'stream',
			locale VARCHAR(16) NOT NULL DEFAULT '',
			knowledge_base_id VARCHAR(36) DEFAULT '',
			bot_identity VARCHAR(255) NOT NULL DEFAULT '',
			session_mode VARCHAR(20) NOT NULL DEFAULT 'user',
			credentials JSONB NOT NULL DEFAULT '{}',
			created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
			deleted_at TIMESTAMPTZ
		)
	`).Error)

	id := uuid.New().String()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM im_channels WHERE id = ?", id).Error
	})

	ch := &IMChannel{
		ID:          id,
		TenantID:    777,
		AgentID:     "agent-pg-1",
		Platform:    "wecom",
		Name:        "PG测试渠道",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"corp_id":"ww_pg","agent_secret":"pg-secret-中文","corp_agent_id":1000099}`),
	}
	require.NoError(t, db.Create(ch).Error)

	// Verify PostgreSQL JSONB stores encrypted strings, not plaintext.
	var rawJSONB string
	require.NoError(t, db.Raw("SELECT credentials::text FROM im_channels WHERE id = ?", id).Scan(&rawJSONB).Error)
	assert.NotContains(t, rawJSONB, "pg-secret-中文")
	assert.NotContains(t, rawJSONB, "ww_pg")
	assert.Contains(t, rawJSONB, utils.EncPrefix)

	// Reload and verify transparent decryption + JSONB number survival.
	var loaded IMChannel
	require.NoError(t, db.Where("id = ?", id).First(&loaded).Error)
	creds, err := ParseCredentials(loaded.Credentials)
	require.NoError(t, err)
	assert.Equal(t, "ww_pg", creds["corp_id"])
	assert.Equal(t, "pg-secret-中文", creds["agent_secret"])
	assert.EqualValues(t, 1000099, creds["corp_agent_id"])
	assert.Equal(t, "wecom:wh:ww_pg:1000099", loaded.BotIdentity)
}

func assertAllStringsEncrypted(t *testing.T, v any) {
	t.Helper()
	switch val := v.(type) {
	case string:
		if val != "" {
			assert.True(t, strings.HasPrefix(val, utils.EncPrefix), "expected enc:v1: prefix, got %q", val)
		}
	case map[string]any:
		for _, child := range val {
			assertAllStringsEncrypted(t, child)
		}
	case []any:
		for _, elem := range val {
			assertAllStringsEncrypted(t, elem)
		}
	}
}
