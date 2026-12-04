package im

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Exactly 32 bytes: utils.GetAESKey ignores any other length, which would
// quietly leave every value in plaintext and hide a broken test.
const testChannelAESKey = "weknora-im-channel-test-key-32b!"

// openIMChannelStore builds the SQLite shape of im_channels by hand: the model's
// PostgreSQL defaults (uuid_generate_v4, jsonb) are not valid SQLite DDL, and
// AutoMigrate would create a table the rows under test do not match.
func openIMChannelStore(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE im_channels (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		agent_id TEXT NOT NULL,
		platform TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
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
	return db
}

// TestChannelCredentialsAreSealedAtRestAndPlaintextWhenLoaded covers the
// storage half of the fix: what lands in the column is ciphertext, what the
// adapters and signature checks read is plaintext, and a row written before
// this change keeps working.
func TestChannelCredentialsAreSealedAtRestAndPlaintextWhenLoaded(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testChannelAESKey)
	db := openIMChannelStore(t)

	channel := &IMChannel{
		ID:       "ch-sealed",
		TenantID: 7,
		AgentID:  "agent-1",
		Platform: "wecom",
		Mode:     "websocket",
		Credentials: types.JSON(`{
			"bot_id": "bot-1",
			"bot_secret": "super-secret-value",
			"timeout_seconds": 10,
			"post_to_main": true
		}`),
	}
	require.NoError(t, db.Create(channel).Error)

	var row struct{ Credentials types.JSON }
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", channel.ID).Scan(&row).Error)
	stored := string(row.Credentials)
	require.NotContains(t, stored, "super-secret-value", "the secret must not be readable from the column")
	require.Contains(t, stored, "bot-1", "identifiers stay readable")
	require.Contains(t, stored, "enc:v1:", "sealed values carry the envelope prefix")

	var loaded IMChannel
	require.NoError(t, db.Where("id = ?", channel.ID).First(&loaded).Error)
	var creds map[string]any
	require.NoError(t, json.Unmarshal(loaded.Credentials, &creds))
	require.Equal(t, "super-secret-value", creds["bot_secret"])
	require.Equal(t, "bot-1", creds["bot_id"])
	require.Equal(t, float64(10), creds["timeout_seconds"])
	require.Equal(t, true, creds["post_to_main"])
	require.Equal(t, "wecom:ws:bot-1", loaded.BotIdentity, "the identity index is computed from plaintext")
}

// TestChannelCredentialsLegacyPlaintextRowStillLoads keeps rolling upgrades
// safe: rows written before sealing have no prefix and must still be readable.
func TestChannelCredentialsLegacyPlaintextRowStillLoads(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testChannelAESKey)
	db := openIMChannelStore(t)

	require.NoError(t, db.Exec(`INSERT INTO im_channels
		(id, tenant_id, agent_id, platform, name, enabled, mode, output_mode, credentials, bot_identity, session_mode)
		VALUES ('ch-legacy', 7, 'agent-1', 'wecom', '', 1, 'websocket', 'stream',
		'{"bot_id":"bot-legacy","bot_secret":"legacy-plaintext"}', 'wecom:ws:bot-legacy', 'user')`).Error)

	var loaded IMChannel
	require.NoError(t, db.Where("id = ?", "ch-legacy").First(&loaded).Error)
	var creds map[string]any
	require.NoError(t, json.Unmarshal(loaded.Credentials, &creds))
	require.Equal(t, "legacy-plaintext", creds["bot_secret"])

	// Saving the loaded channel seals it without changing its meaning.
	require.NoError(t, db.Save(&loaded).Error)
	var row struct{ Credentials types.JSON }
	require.NoError(t, db.Raw("SELECT credentials FROM im_channels WHERE id = ?", "ch-legacy").Scan(&row).Error)
	require.NotContains(t, string(row.Credentials), "legacy-plaintext")
}

// TestChannelResponseNeverContainsSecrets pins the response half of the fix:
// every handler that echoes a channel returns the mask instead of the secret.
func TestChannelResponseNeverContainsSecrets(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testChannelAESKey)
	channel := &IMChannel{
		ID:       "ch-echo",
		TenantID: 7,
		AgentID:  "agent-1",
		Platform: "wecom",
		Mode:     "webhook",
		Credentials: types.JSON(`{
			"corp_id": "corp-1",
			"corp_secret": "corp-secret-value",
			"encoding_aes_key": "aes-key-value",
			"bot_token": "bot-token-value",
			"corp_agent_id": 1001
		}`),
	}

	encoded, err := json.Marshal(channel)
	require.NoError(t, err)
	for _, secret := range []string{"corp-secret-value", "aes-key-value", "bot-token-value"} {
		require.NotContains(t, string(encoded), secret)
	}
	for _, visible := range []string{"corp-1", "1001"} {
		require.Contains(t, string(encoded), visible)
	}

	redacted, err := json.Marshal(channel.Redacted())
	require.NoError(t, err)
	require.NotContains(t, string(redacted), "corp-secret-value")
	require.Contains(t, string(redacted), MaskedCredentialValue)
}

func TestMergeCredentialUpdateKeepsMaskedFields(t *testing.T) {
	stored := types.JSON(`{"bot_id":"bot-1","bot_secret":"real-secret","timeout_seconds":10}`)
	submitted := types.JSON(`{"bot_id":"bot-1","bot_secret":"` + MaskedCredentialValue + `","timeout_seconds":30}`)

	merged := MergeCredentialUpdate(stored, submitted)
	var values map[string]any
	require.NoError(t, json.Unmarshal(merged, &values))
	require.Equal(t, "real-secret", values["bot_secret"], "a masked field keeps the stored secret")
	require.Equal(t, float64(30), values["timeout_seconds"], "an edited field is applied")

	// A genuinely new secret replaces the stored one.
	merged = MergeCredentialUpdate(stored, types.JSON(`{"bot_secret":"new-secret"}`))
	require.NoError(t, json.Unmarshal(merged, &values))
	require.Equal(t, "new-secret", values["bot_secret"])

	// An omitted field is not an instruction to clear it.
	merged = MergeCredentialUpdate(stored, types.JSON(`{"bot_id":"bot-2"}`))
	require.NoError(t, json.Unmarshal(merged, &values))
	require.Equal(t, "real-secret", values["bot_secret"])
}

// TestCreateLeavesPlaintextInMemory covers the first boot after a create:
// CreateChannel starts the adapter from the struct it just saved, so the
// sealing hook must not leave ciphertext behind for the adapter factories.
func TestCreateLeavesPlaintextInMemory(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testChannelAESKey)
	db := openIMChannelStore(t)

	channel := &IMChannel{
		ID:          "ch-create",
		TenantID:    7,
		AgentID:     "agent-1",
		Platform:    "telegram",
		Mode:        "webhook",
		Credentials: types.JSON(`{"bot_token":"tg-token-value"}`),
	}
	require.NoError(t, db.Create(channel).Error)

	var creds map[string]any
	require.NoError(t, json.Unmarshal(channel.Credentials, &creds))
	require.Equal(t, "tg-token-value", creds["bot_token"],
		"the adapter is started from this struct, so it must hold plaintext")
}
