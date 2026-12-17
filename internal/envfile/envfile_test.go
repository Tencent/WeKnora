package envfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadLiteBuildLoadsEnvLite(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, ".env.lite"),
		[]byte("DB_DRIVER=sqlite\nJWT_SECRET=from-lite\n"),
		0o600,
	))
	t.Chdir(dir)

	unsetEnvForTest(t, "ENV_FILE", "DB_DRIVER", "JWT_SECRET")
	t.Setenv("JWT_SECRET", "from-process")
	t.Setenv("SYSTEM_AES_KEY", "")

	require.NoError(t, Load(true))
	assert.Equal(t, "sqlite", os.Getenv("DB_DRIVER"))
	assert.Equal(t, "from-process", os.Getenv("JWT_SECRET"), "process environment must take precedence")
}

func TestLoadLiteBuildIgnoresDotEnv(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env.lite"), []byte("DB_DRIVER=sqlite\n"), 0o600))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, ".env"),
		[]byte("DB_DRIVER=postgres\nREDIS_ADDR=redis:6379\n"),
		0o600,
	))
	t.Chdir(dir)

	unsetEnvForTest(t, "ENV_FILE", "DB_DRIVER", "REDIS_ADDR")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("SYSTEM_AES_KEY", "")

	require.NoError(t, Load(true))
	assert.Equal(t, "sqlite", os.Getenv("DB_DRIVER"), ".env.lite wins; .env must not override it")
	assert.Empty(t, os.Getenv("REDIS_ADDR"), ".env must not be consulted on Lite builds")
}

func TestLoadStandardBuildLoadsNothing(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env.lite"), []byte("DB_DRIVER=sqlite\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("DB_DRIVER=postgres\n"), 0o600))
	t.Chdir(dir)

	unsetEnvForTest(t, "ENV_FILE", "DB_DRIVER")

	require.NoError(t, Load(false))
	assert.Empty(t, os.Getenv("DB_DRIVER"), "standard builds must not auto-load dotenv files")
}

func TestLoadExplicitEnvFileOnStandardBuild(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, "custom.env")
	require.NoError(t, os.WriteFile(custom, []byte("DB_DRIVER=custom\n"), 0o600))
	t.Chdir(dir)

	unsetEnvForTest(t, "DB_DRIVER")
	t.Setenv("ENV_FILE", custom)

	require.NoError(t, Load(false))
	assert.Equal(t, "custom", os.Getenv("DB_DRIVER"), "explicit ENV_FILE is honored on every build")
}

func TestLoadMissingFilesAreIgnored(t *testing.T) {
	t.Chdir(t.TempDir())
	unsetEnvForTest(t, "ENV_FILE")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("SYSTEM_AES_KEY", "")
	require.NoError(t, Load(true))
}

func TestLoadInvalidSyntaxIsReported(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env.lite"), []byte("DB_DRIVER=\"unterminated\n"), 0o600))
	t.Chdir(dir)

	unsetEnvForTest(t, "ENV_FILE", "DB_DRIVER")

	err := Load(true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ".env.lite")
}

func TestLoadLiteBuildAppliesDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	unsetEnvForTest(t, "ENV_FILE", "DB_DRIVER", "DB_PATH", "RETRIEVE_DRIVER", "STORAGE_TYPE",
		"LOCAL_STORAGE_BASE_DIR", "STREAM_MANAGER_TYPE", "NEO4J_ENABLE", "ENABLE_GRAPH_RAG",
		"WEKNORA_SANDBOX_MODE", "OLLAMA_BASE_URL")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("SYSTEM_AES_KEY", "")

	require.NoError(t, Load(true))
	assert.Equal(t, "sqlite", os.Getenv("DB_DRIVER"))
	assert.Equal(t, "./data/weknora.db", os.Getenv("DB_PATH"))
	assert.Equal(t, "sqlite", os.Getenv("RETRIEVE_DRIVER"))
	assert.Equal(t, "local", os.Getenv("STORAGE_TYPE"))
	assert.Equal(t, "./data/files", os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	assert.Equal(t, "memory", os.Getenv("STREAM_MANAGER_TYPE"))
	assert.Equal(t, "false", os.Getenv("NEO4J_ENABLE"))
	assert.Equal(t, "false", os.Getenv("ENABLE_GRAPH_RAG"))
	assert.Equal(t, "disabled", os.Getenv("WEKNORA_SANDBOX_MODE"))
	assert.Equal(t, "http://127.0.0.1:11434", os.Getenv("OLLAMA_BASE_URL"))
	assert.NotEmpty(t, os.Getenv("JWT_SECRET"))
	assert.Len(t, os.Getenv("SYSTEM_AES_KEY"), 64)
}

func TestLoadLiteBuildPersistsAndReusesSecrets(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	unsetEnvForTest(t, "ENV_FILE")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("SYSTEM_AES_KEY", "")

	require.NoError(t, Load(true))
	jwtSecret := os.Getenv("JWT_SECRET")
	aesKey := os.Getenv("SYSTEM_AES_KEY")
	require.NotEmpty(t, jwtSecret)
	require.Len(t, aesKey, 64)
	_, err := os.Stat(filepath.Join(dir, "data", ".lite-secrets"))
	require.NoError(t, err, "secrets should be persisted beside the database")

	// 模拟重启：环境变量清空后再次加载，应复用已持久化的密钥。
	require.NoError(t, os.Unsetenv("JWT_SECRET"))
	require.NoError(t, os.Unsetenv("SYSTEM_AES_KEY"))
	require.NoError(t, Load(true))
	assert.Equal(t, jwtSecret, os.Getenv("JWT_SECRET"))
	assert.Equal(t, aesKey, os.Getenv("SYSTEM_AES_KEY"))
}

func TestLoadLiteBuildKeepsExplicitSecrets(t *testing.T) {
	t.Chdir(t.TempDir())
	unsetEnvForTest(t, "ENV_FILE")
	explicitAES := "0123456789abcdef0123456789abcdef"
	t.Setenv("SYSTEM_AES_KEY", explicitAES)
	t.Setenv("JWT_SECRET", "explicit-jwt-secret-at-least-32-bytes!!")

	require.NoError(t, Load(true))
	assert.Equal(t, explicitAES, os.Getenv("SYSTEM_AES_KEY"))
	assert.Equal(t, "explicit-jwt-secret-at-least-32-bytes!!", os.Getenv("JWT_SECRET"))
}

func unsetEnvForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		value, exists := os.LookupEnv(key)
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}
