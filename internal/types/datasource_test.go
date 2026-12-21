package types

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDataSourceConfig_ToJSON_EncryptsStringCredentials(t *testing.T) {
	withAESKey(t, testAESKey32)
	cfg := &DataSourceConfig{
		Type: "github",
		Credentials: map[string]interface{}{
			"token":           "ghp-real-secret",
			"client_secret":   "cs-real-secret",
			"refresh_count":   42,   // non-string, must pass through untouched
			"refresh_enabled": true, // non-string, must pass through untouched
		},
		Settings: map[string]interface{}{"branch": "main"},
	}
	blob, err := cfg.ToJSON()
	assert.NoError(t, err)
	s := string(blob)

	// Plaintext secrets must not appear in the persisted JSON.
	assert.NotContains(t, s, "ghp-real-secret")
	assert.NotContains(t, s, "cs-real-secret")

	// String credentials are encrypted with the enc:v1: prefix.
	var raw map[string]json.RawMessage
	assert.NoError(t, json.Unmarshal(blob, &raw))
	var creds map[string]interface{}
	assert.NoError(t, json.Unmarshal(raw["credentials"], &creds))
	assert.True(t, strings.HasPrefix(creds["token"].(string), "enc:v1:"))
	assert.True(t, strings.HasPrefix(creds["client_secret"].(string), "enc:v1:"))

	// Non-string credentials survive verbatim (some connectors persist
	// integers / bools alongside the secrets — refresh_count and friends).
	assert.EqualValues(t, 42, creds["refresh_count"])
	assert.EqualValues(t, true, creds["refresh_enabled"])

	// In-memory caller's map must not be mutated.
	assert.Equal(t, "ghp-real-secret", cfg.Credentials["token"])
	assert.Equal(t, "cs-real-secret", cfg.Credentials["client_secret"])
}

func TestDataSourceConfig_ToJSON_PassthroughWhenNoKey(t *testing.T) {
	withAESKey(t, "")
	cfg := &DataSourceConfig{
		Credentials: map[string]interface{}{"token": "plain-token"},
	}
	blob, err := cfg.ToJSON()
	assert.NoError(t, err)
	assert.Contains(t, string(blob), "plain-token")
}

func TestNextcloudAppPasswordEncryption(t *testing.T) {
	withAESKey(t, testAESKey32)
	cfg := DataSourceConfig{Type: ConnectorTypeNextcloud, Credentials: map[string]any{
		"base_url": "https://nextcloud.example.com", "username": "alice", "app_password": "app-password-for-tests",
	}}
	blob, err := cfg.ToJSON()
	assert.NoError(t, err)
	assert.NotContains(t, string(blob), "app-password-for-tests")
	parsed, err := (&DataSource{Config: blob}).ParseConfig()
	assert.NoError(t, err)
	assert.Equal(t, "app-password-for-tests", parsed.Credentials["app_password"])
	assert.Equal(t, "app-password-for-tests", cfg.Credentials["app_password"])
}

func TestDataSource_ParseConfig_Roundtrip(t *testing.T) {
	withAESKey(t, testAESKey32)
	original := &DataSourceConfig{
		Type: "notion",
		Credentials: map[string]interface{}{
			"token":   "ntn-roundtrip",
			"team_id": "team-public-id",
		},
		ResourceIDs: []string{"page-1"},
	}
	blob, err := original.ToJSON()
	assert.NoError(t, err)

	ds := &DataSource{Config: blob}
	parsed, err := ds.ParseConfig()
	assert.NoError(t, err)
	assert.Equal(t, "ntn-roundtrip", parsed.Credentials["token"])
	assert.Equal(t, "team-public-id", parsed.Credentials["team_id"])
	assert.Equal(t, []string{"page-1"}, parsed.ResourceIDs)
}

func TestDataSource_ParseConfig_LegacyPlaintext(t *testing.T) {
	// Rows persisted before encryption was wired in have no enc:v1: prefix
	// — DecryptStoredSecret returns them verbatim. Historical data must
	// keep working without an offline migration.
	withAESKey(t, testAESKey32)
	legacy := JSON([]byte(`{"type":"github","credentials":{"token":"legacy-plain"}}`))
	ds := &DataSource{Config: legacy}
	parsed, err := ds.ParseConfig()
	assert.NoError(t, err)
	assert.Equal(t, "legacy-plain", parsed.Credentials["token"])
}

func TestDataSource_ParseConfig_MissingKeyDegradesGracefully(t *testing.T) {
	// Encrypt with key, drop the key, then load. ParseConfig must succeed
	// so the data source row is still visible — the credential blanks
	// out so HasCredentials() returns false and the UI shows
	// "not configured". A loud Scan failure would break the whole list.
	withAESKey(t, testAESKey32)
	cfg := &DataSourceConfig{
		Type: "github",
		Credentials: map[string]interface{}{
			"token":         "secret",
			"refresh_count": 42, // non-string survives regardless
		},
		ResourceIDs: []string{"repo-1"},
	}
	blob, err := cfg.ToJSON()
	assert.NoError(t, err)

	withAESKey(t, "")
	ds := &DataSource{Config: blob}
	parsed, err := ds.ParseConfig()
	assert.NoError(t, err)
	assert.Equal(t, "", parsed.Credentials["token"], "encrypted credential must blank out, not leak ciphertext")
	assert.EqualValues(t, 42, parsed.Credentials["refresh_count"], "non-string credentials unaffected")
	assert.Equal(t, []string{"repo-1"}, parsed.ResourceIDs, "non-credential config survives")
	assert.False(t, parsed.HasCredentials() && parsed.Credentials["token"] != "",
		"HasCredentials should not report a usable credential when decrypt failed")
}

func TestDataSourceConfig_HasConfiguredCredentials_RSS(t *testing.T) {
	feedOnly := DataSourceConfig{
		Credentials: map[string]interface{}{
			"feed_urls": "https://example.com/feed.xml",
		},
	}
	assert.False(t, feedOnly.HasConfiguredCredentials(ConnectorTypeRSS))
	assert.True(t, feedOnly.HasCredentials())

	withAuth := DataSourceConfig{
		Credentials: map[string]interface{}{
			"feed_urls":    "https://example.com/feed.xml",
			"auth_headers": "Authorization: Bearer x",
		},
	}
	assert.True(t, withAuth.HasConfiguredCredentials(ConnectorTypeRSS))

	t.Run("strip feed_urls", func(t *testing.T) {
		cfg := feedOnly
		cfg.StripNonSecretCredentials(ConnectorTypeRSS)
		assert.Nil(t, cfg.Credentials)
		assert.False(t, cfg.HasCredentials())
	})
}

func cursorTestInt64(t *testing.T, value interface{}) int64 {
	t.Helper()
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case json.Number:
		n, err := v.Int64()
		assert.NoError(t, err)
		return n
	case float64:
		return int64(v)
	default:
		t.Fatalf("cursor value has unexpected type %T (%v)", value, value)
		return 0
	}
}

// TestSyncCursor_ConnectorCursorPreservesInt64Precision reproduces the
// local_dir cursor bug: a nanosecond mtime is an int64 far above 2^53, but the
// generic connector_cursor map previously decoded every JSON number through
// float64, rounding it. A full sync then compared the rounded cursor mtime to
// the exact filesystem mtime and re-ingested every unchanged file.
func TestSyncCursor_ConnectorCursorPreservesInt64Precision(t *testing.T) {
	const (
		mtime    int64 = 1796008561315494900
		minInt64 int64 = -9223372036854775808
	)
	original := &SyncCursor{ConnectorCursor: map[string]interface{}{
		"files": map[string]interface{}{
			"notes/a.md": map[string]interface{}{
				"size": int64(12), "mtime": mtime, "sha256": "abc",
			},
			"notes/b.md": map[string]interface{}{
				"size": int64(7), "mtime": minInt64, "ratio": 0.5,
			},
		},
	}}
	blob, err := original.ToJSON()
	assert.NoError(t, err)

	check := func(t *testing.T, parsed *SyncCursor) {
		t.Helper()
		assert.NotNil(t, parsed)
		files, ok := parsed.ConnectorCursor["files"].(map[string]interface{})
		assert.True(t, ok)
		a, ok := files["notes/a.md"].(map[string]interface{})
		assert.True(t, ok)
		assert.Equal(t, mtime, cursorTestInt64(t, a["mtime"]), "ns mtime must survive the JSON round trip exactly")
		assert.Equal(t, int64(12), cursorTestInt64(t, a["size"]))
		b, ok := files["notes/b.md"].(map[string]interface{})
		assert.True(t, ok)
		assert.Equal(t, minInt64, cursorTestInt64(t, b["mtime"]))
		assert.Equal(t, 0.5, b["ratio"], "non-integral numbers stay float64")
	}

	t.Run("DataSource.ParseSyncCursor", func(t *testing.T) {
		ds := &DataSource{LastSyncCursor: blob}
		parsed, err := ds.ParseSyncCursor()
		assert.NoError(t, err)
		check(t, parsed)
	})

	t.Run("json.Unmarshal", func(t *testing.T) {
		var parsed SyncCursor
		assert.NoError(t, json.Unmarshal(blob, &parsed))
		check(t, &parsed)
	})
}

// TestSubtreeChildID_MatchesPrefix locks the producer/consumer contract: a child
// ID built by SubtreeChildID must start with the parent's SubtreeChildPrefix
// (what the sweep queries), and the prefix must not match a sibling node whose
// external_id merely shares a leading substring.
func TestSubtreeChildID_MatchesPrefix(t *testing.T) {
	parent := "node123"
	prefix := SubtreeChildPrefix(parent)
	assert.Equal(t, "node123#", prefix)

	fileChild := SubtreeChildID(parent, "file", "tokABC")
	imageChild := SubtreeChildID(parent, "image", "tokXYZ")
	assert.Equal(t, "node123#file#tokABC", fileChild)
	assert.Equal(t, "node123#image#tokXYZ", imageChild)

	// Every child of this node is swept by the prefix.
	assert.True(t, strings.HasPrefix(fileChild, prefix))
	assert.True(t, strings.HasPrefix(imageChild, prefix))

	// A sibling node "node1234" (shares the "node123" leading substring but is a
	// different node) must NOT be caught by node123's prefix — the '#' guards it.
	sibling := SubtreeChildID("node1234", "file", "tokABC")
	assert.False(t, strings.HasPrefix(sibling, prefix),
		"sibling node whose id shares a leading substring must not match the prefix")
}
