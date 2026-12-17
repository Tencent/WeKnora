// Package envfile loads optional dotenv configuration before the application
// container reads environment variables.
package envfile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
)

// liteDefaults 是 Lite 版的内置默认配置，仅在对应环境变量未设置（或为空）时生效。
// 这些默认值让 Lite 版无需任何配置文件即可单机运行：SQLite + 本地存储 + 内存流管理，
// 不依赖 Redis / Neo4j / 图 RAG / 沙箱。
var liteDefaults = []struct {
	key   string
	value string
}{
	{"DB_DRIVER", "sqlite"},
	{"DB_PATH", "./data/weknora.db"},
	{"RETRIEVE_DRIVER", "sqlite"},
	{"STORAGE_TYPE", "local"},
	{"LOCAL_STORAGE_BASE_DIR", "./data/files"},
	{"STREAM_MANAGER_TYPE", "memory"},
	{"NEO4J_ENABLE", "false"},
	{"ENABLE_GRAPH_RAG", "false"},
	{"WEKNORA_SANDBOX_MODE", "disabled"},
	// 离线环境默认跳过 DuckDB 联网安装扩展，避免启动时因外网不可达而阻塞；
	// 需要 Excel/空间扩展时可显式设置 DUCKDB_SKIP_EXTENSION_LOAD=0。
	{"DUCKDB_SKIP_EXTENSION_LOAD", "1"},
	{"OLLAMA_BASE_URL", "http://127.0.0.1:11434"},
}

const (
	// liteSecretsFileName 保存 Lite 版自动生成的密钥，与数据库放在同一目录。
	liteSecretsFileName = ".lite-secrets"
	jwtSecretEnv        = "JWT_SECRET"
	aesKeyEnv           = "SYSTEM_AES_KEY"
)

// ApplyLiteDefaults 为未设置（或为空）的环境变量填入 Lite 版内置默认值。
// 已由进程环境或 .env.lite 设置的变量不会被覆盖。桌面版也复用此函数。
func ApplyLiteDefaults() {
	for _, item := range liteDefaults {
		if strings.TrimSpace(os.Getenv(item.key)) == "" {
			_ = os.Setenv(item.key, item.value)
		}
	}
}

// EnsureLiteSecrets 确保 JWT_SECRET 与 SYSTEM_AES_KEY 存在且可用：
// 已设置的有效值保持不变；否则优先复用数据库同目录 .lite-secrets 中持久化的值；
// 仍缺失时生成随机密钥并持久化，避免每次重启后登录态失效或已加密数据无法解密。
func EnsureLiteSecrets() error {
	dir := liteSecretsDir()
	path := filepath.Join(dir, liteSecretsFileName)
	saved := readLiteSecrets(path)
	generated := false

	jwt := strings.TrimSpace(os.Getenv(jwtSecretEnv))
	if isPlaceholderJWTSecret(jwt) {
		if persisted := saved[jwtSecretEnv]; persisted != "" && !isPlaceholderJWTSecret(persisted) {
			jwt = persisted
		} else {
			value, err := generateHexSecret()
			if err != nil {
				return fmt.Errorf("generate %s: %w", jwtSecretEnv, err)
			}
			jwt = value
			saved[jwtSecretEnv] = value
			generated = true
		}
		if err := os.Setenv(jwtSecretEnv, jwt); err != nil {
			return err
		}
	}

	aes := strings.TrimSpace(os.Getenv(aesKeyEnv))
	if aes == "" {
		if persisted := saved[aesKeyEnv]; validLiteAESKey(persisted) {
			aes = persisted
		} else {
			value, err := generateHexSecret()
			if err != nil {
				return fmt.Errorf("generate %s: %w", aesKeyEnv, err)
			}
			aes = value
			saved[aesKeyEnv] = value
			generated = true
		}
		if err := os.Setenv(aesKeyEnv, aes); err != nil {
			return err
		}
	}

	if !generated {
		return nil
	}
	return writeLiteSecrets(dir, path, saved)
}

// liteSecretsDir 返回密钥持久化目录：DB_PATH 所在目录（默认 ./data）。
func liteSecretsDir() string {
	dbPath := strings.TrimSpace(os.Getenv("DB_PATH"))
	if dbPath == "" {
		dbPath = filepath.Join(".", "data", "weknora.db")
	}
	dir := filepath.Dir(dbPath)
	if dir == "" {
		dir = "."
	}
	return dir
}

func readLiteSecrets(path string) map[string]string {
	secrets := make(map[string]string)
	data, err := os.ReadFile(path)
	if err != nil {
		return secrets
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		secrets[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return secrets
}

func writeLiteSecrets(dir, path string, secrets map[string]string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var builder strings.Builder
	builder.WriteString("# WeKnora Lite 自动生成的密钥，请勿删除或泄露\n")
	for _, key := range []string{jwtSecretEnv, aesKeyEnv} {
		if value := secrets[key]; value != "" {
			builder.WriteString(key + "=" + value + "\n")
		}
	}
	if err := os.WriteFile(path, []byte(builder.String()), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func isPlaceholderJWTSecret(value string) bool {
	return value == "" || value == "weknora-jwt-secret" || value == "CHANGE-ME-jwt-secret"
}

func validLiteAESKey(value string) bool {
	if value == "" {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32
}

func generateHexSecret() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// Load reads ENV_FILE when it is set, on any build. Otherwise it only acts on
// Lite builds, loading .env.lite — first beside the running executable (the
// tarball layout), then the current working directory (the repo/dev layout).
// There is deliberately no .env fallback: a standard binary built in the repo
// root must never pick up Lite defaults, and on Lite builds .env.lite is the
// single source of file defaults, so a stray .env cannot flip Lite into the
// Redis/Asynq path or enable Langfuse tracing.
//
// godotenv never overwrites a variable already present in the process
// environment, so deployment-level settings always win over files.
//
// Missing default files are normal and ignored. An explicitly requested file,
// or a present file with invalid syntax, is reported to the caller.
//
// On Lite builds the built-in Lite defaults are then applied to unset
// variables, and JWT_SECRET / SYSTEM_AES_KEY are generated and persisted when
// missing, so a fresh Lite install can start without any manual configuration.
func Load(lite bool) error {
	if path := strings.TrimSpace(os.Getenv("ENV_FILE")); path != "" {
		if err := godotenv.Load(path); err != nil {
			return fmt.Errorf("load ENV_FILE %q: %w", path, err)
		}
	} else if lite {
		for _, path := range liteDotenvPaths() {
			if err := godotenv.Load(path); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return fmt.Errorf("load %s: %w", path, err)
			}
			break
		}
	}
	if !lite {
		return nil
	}
	// Lite 版：补齐内置默认配置，并确保 JWT / AES 密钥可用且持久化。
	ApplyLiteDefaults()
	return EnsureLiteSecrets()
}

// liteDotenvPaths returns the .env.lite candidate locations in priority
// order: beside the running executable first, then the working directory.
func liteDotenvPaths() []string {
	paths := []string{".env.lite"}
	if exe, err := os.Executable(); err == nil {
		if dir := filepath.Dir(exe); dir != "" && dir != "." {
			paths = append([]string{filepath.Join(dir, ".env.lite")}, paths...)
		}
	}
	return paths
}
