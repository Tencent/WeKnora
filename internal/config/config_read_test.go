package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigParsesExpandedYAML(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		valid bool
	}{
		{"valid expansion", "127.0.0.9", true},
		{"malformed expansion", "[", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			previousDir := resolvedConfigDir
			t.Cleanup(func() { resolvedConfigDir = previousDir })
			t.Setenv("WEKNORA_TEST_CONFIG_HOST", tc.value)
			t.Setenv("SERVER_HOST", "")
			path := filepath.Join(t.TempDir(), "config.yaml")
			contents := "server:\n  port: 8080\n  host: ${WEKNORA_TEST_CONFIG_HOST}\n" +
				"knowledge_base:\n  chunk_size: 512\n  chunk_overlap: 80\n"
			require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
			viper.AddConfigPath(filepath.Dir(path))

			cfg, err := LoadConfig()
			if !tc.valid {
				var parseErr viper.ConfigParseError
				require.ErrorAs(t, err, &parseErr)
				require.Nil(t, cfg)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, cfg.Server)
			require.Equal(t, tc.value, cfg.Server.Host)
		})
	}
}

func TestLoadConfigDocumentProcessTimeoutByKB(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	previousDir := resolvedConfigDir
	t.Cleanup(func() { resolvedConfigDir = previousDir })
	t.Setenv("WEKNORA_DOCUMENT_PROCESS_TIMEOUT", "3h")
	path := filepath.Join(t.TempDir(), "config.yaml")
	const kbID = "36dc89ad-070b-46a9-bae4-e7298bbee293"
	contents := `server:
  port: 8080
knowledge_base:
  chunk_size: 512
  chunk_overlap: 80
  document_process_timeout: 2h
  document_process_timeout_by_kb:
    ` + kbID + `: 6h30m
`
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
	viper.AddConfigPath(filepath.Dir(path))

	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.Equal(t, 3*time.Hour, DocumentProcessTimeoutForKB(cfg, "other"))
	require.Equal(t, 6*time.Hour+30*time.Minute, DocumentProcessTimeoutForKB(cfg, kbID))
}

func TestAgentBackgroundCompactionEnvOverride(t *testing.T) {
	const key = "WEKNORA_AGENT_BACKGROUND_COMPACTION"
	cfg := &Config{}
	t.Setenv(key, "")
	applyAgentEnvOverrides(cfg)
	require.False(t, cfg.Agent.BackgroundCompaction)
	cfg.Agent.BackgroundCompaction = true
	applyAgentEnvOverrides(cfg)
	require.True(t, cfg.Agent.BackgroundCompaction, "an empty environment variable preserves the YAML setting")
	t.Setenv(key, "false")
	applyAgentEnvOverrides(cfg)
	require.False(t, cfg.Agent.BackgroundCompaction)
	t.Setenv(key, "true")
	cfg = &Config{}
	applyAgentEnvOverrides(cfg)
	require.True(t, cfg.Agent.BackgroundCompaction, "existing configs can opt in via the environment")
}
