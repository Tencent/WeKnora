// Package mcp implements WeKnora's MCP client side: connections to remote MCP
// servers, their OAuth authorization, and the declarative built-in services
// loaded from config/builtin_mcp.yaml.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

// BuiltinServicesManagedBy is written into mcp_services.managed_by for rows
// whose lifecycle is owned by config/builtin_mcp.yaml. Every other row keeps
// the empty default and is never touched by the loader.
const BuiltinServicesManagedBy = "yaml"

// BuiltinServicesTenantID is the platform tenant that built-in MCP rows are
// stored under. It is no real workspace, so the rows never collide with a
// workspace's own services, and the repository already lists is_builtin rows
// in every workspace.
const BuiltinServicesTenantID uint64 = 0

// builtinServicesConfigEnv names an alternative path for builtin_mcp.yaml.
const builtinServicesConfigEnv = "BUILTIN_MCP_CONFIG"

// builtinServiceIDPattern restricts ids to stable, URL-safe values that fit
// mcp_services.id (varchar(36)).
var builtinServiceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,35}$`)

// builtinServiceEnvPattern matches ${NAME} placeholders.
var builtinServiceEnvPattern = regexp.MustCompile(`\$\{([^}]+)\}`)

// builtinServiceURLValidator is the outbound URL (SSRF) check applied to each
// entry, the same one the API applies. Tests replace it.
var builtinServiceURLValidator = ValidateServiceOutboundURLs

// BuiltinServiceScopes accepts either a YAML list or a single string. After
// ${ENV} interpolation every item is split on spaces and commas, so a
// space-separated environment variable works as well as a list.
type BuiltinServiceScopes []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *BuiltinServiceScopes) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			*s = nil
			return nil
		}
		*s = BuiltinServiceScopes{node.Value}
		return nil
	case yaml.SequenceNode:
		var list []string
		if err := node.Decode(&list); err != nil {
			return err
		}
		*s = list
		return nil
	default:
		return fmt.Errorf("scopes must be a string or a list of strings")
	}
}

// BuiltinServiceAuth is the auth block of one built-in MCP entry.
type BuiltinServiceAuth struct {
	// Type is none, api_key, bearer or oauth. Empty means none.
	Type string `yaml:"type"`
	// Static auth: one shared credential for every user in every workspace.
	APIKey       string `yaml:"api_key"`
	APIKeyHeader string `yaml:"api_key_header"`
	Token        string `yaml:"token"`
	// OAuth. ClientID is optional: empty means dynamic client registration.
	ClientID              string               `yaml:"client_id"`
	ClientSecret          string               `yaml:"client_secret"`
	AuthServerMetadataURL string               `yaml:"auth_server_metadata_url"`
	Scopes                BuiltinServiceScopes `yaml:"scopes"`
}

// BuiltinServiceAdvanced mirrors types.MCPAdvancedConfig with YAML keys. An
// omitted field keeps the API default (types.GetDefaultAdvancedConfig).
type BuiltinServiceAdvanced struct {
	Timeout    *int `yaml:"timeout"`
	RetryCount *int `yaml:"retry_count"`
	RetryDelay *int `yaml:"retry_delay"`
}

// BuiltinServiceEntry is one entry of builtin_mcp.yaml.
type BuiltinServiceEntry struct {
	ID                string                  `yaml:"id"`
	Name              string                  `yaml:"name"`
	Description       string                  `yaml:"description"`
	UsageInstructions string                  `yaml:"usage_instructions"`
	Enabled           *bool                   `yaml:"enabled"`
	Transport         types.MCPTransportType  `yaml:"transport"`
	URL               string                  `yaml:"url"`
	Headers           map[string]string       `yaml:"headers"`
	Auth              BuiltinServiceAuth      `yaml:"auth"`
	Advanced          *BuiltinServiceAdvanced `yaml:"advanced"`
}

type builtinServicesFile struct {
	BuiltinMCPServices []BuiltinServiceEntry `yaml:"builtin_mcp_services"`
}

// LoadBuiltinServices reads config/builtin_mcp.yaml (or the file named by
// BUILTIN_MCP_CONFIG) and reconciles the YAML-managed rows of mcp_services.
//
// Lifecycle contract:
//   - Each valid entry becomes one row with its configured id, tenant_id=0,
//     is_builtin=true and managed_by="yaml". A soft-deleted row is revived.
//   - A row with the same id whose managed_by is not "yaml" is never touched.
//   - A row whose managed fields already match the entry gets no UPDATE.
//     PostgreSQL's trigger_mcp_services_updated_at bumps updated_at on every
//     UPDATE and cached connections are versioned by updated_at, so a no-op
//     UPDATE on each start would reconnect every built-in service.
//   - When url, auth_server_metadata_url or client_id change, the registered
//     OAuth client stored for (tenant 0, id) is deleted so the next
//     authorization registers against the new server.
//   - A yaml-managed row whose id is no longer in the file is disabled
//     (enabled=false), not deleted, so users' tokens survive a re-add.
//   - An explicit empty list disables all YAML-managed services. An omitted
//     or null list skips reconciliation.
//   - ${NAME} placeholders are resolved per field after parsing, so env values
//     never alter the YAML structure. An invalid entry, including one whose
//     url is still unresolved, is skipped with a warning and its existing row
//     is left unchanged.
//
// Failure handling mirrors types.LoadBuiltinModelsConfig: a missing file is a
// no-op, a parse error aborts without the sweep, and per-entry errors are
// logged and skipped. It returns nil in all of these cases; the error result
// keeps the call site symmetric with the models loader.
func LoadBuiltinServices(ctx context.Context, db *gorm.DB, configDir string) error {
	path := os.Getenv(builtinServicesConfigEnv)
	if path == "" {
		path = filepath.Join(configDir, "builtin_mcp.yaml")
	}
	info, statErr := os.Stat(path)
	if statErr != nil || !info.Mode().IsRegular() {
		logger.Infof(ctx, "[builtin-mcp] config not present at %s; skipping", path)
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		logger.Warnf(ctx, "[builtin-mcp] read config %s failed: %v; skipping", path, err)
		return nil
	}
	var file builtinServicesFile
	if err := yaml.Unmarshal(raw, &file); err != nil {
		logger.Warnf(ctx, "[builtin-mcp] parse config %s failed: %v; skipping reconcile", path, err)
		return nil
	}
	if file.BuiltinMCPServices == nil {
		logger.Infof(ctx, "[builtin-mcp] no service list declared in %s; skipping reconcile", path)
		return nil
	}

	// keepIDs holds every id the file declares, including entries skipped for
	// a validation error, so the sweep never disables a row only because one
	// environment variable is missing on this start.
	keepIDs := make([]string, 0, len(file.BuiltinMCPServices))
	seenIDs := make(map[string]bool, len(file.BuiltinMCPServices))
	seenNames := make(map[string]bool, len(file.BuiltinMCPServices))
	written, unchanged := 0, 0
	for i := range file.BuiltinMCPServices {
		e := &file.BuiltinMCPServices[i]
		id := strings.TrimSpace(e.ID)
		if id != "" {
			keepIDs = append(keepIDs, id)
		}
		desired, err := e.toService(i)
		if err != nil {
			logger.Warnf(ctx, "[builtin-mcp] %v; skipping (an existing row is left unchanged)", err)
			continue
		}
		if seenIDs[desired.ID] {
			logger.Warnf(ctx, "[builtin-mcp] entry %d duplicates id %q; skipping", i, desired.ID)
			continue
		}
		if seenNames[desired.Name] {
			logger.Warnf(ctx, "[builtin-mcp] entry %d (%s) duplicates name %q; skipping", i, desired.ID, desired.Name)
			continue
		}
		seenIDs[desired.ID], seenNames[desired.Name] = true, true

		changed, err := reconcileBuiltinService(ctx, db, desired)
		if err != nil {
			logger.Warnf(ctx, "[builtin-mcp] upsert id=%s failed: %v; continuing", desired.ID, err)
			continue
		}
		if changed {
			written++
			logger.Infof(ctx, "[builtin-mcp] upserted id=%s name=%s", desired.ID, desired.Name)
		} else {
			unchanged++
		}
	}

	disabled, sweepErr := disableOrphanBuiltinServices(ctx, db, keepIDs)
	if sweepErr != nil {
		logger.Warnf(ctx, "[builtin-mcp] drift sweep failed: %v; continuing", sweepErr)
	}
	logger.Infof(ctx, "[builtin-mcp] applied: %d upserted, %d unchanged, %d disabled from %s",
		written, unchanged, disabled, path)
	return nil
}

// reconcileBuiltinService inserts or updates one row. changed is false when
// the row already matched (no statement was issued) or is not yaml-managed.
func reconcileBuiltinService(ctx context.Context, db *gorm.DB, desired *types.MCPService) (bool, error) {
	var existing types.MCPService
	err := db.WithContext(ctx).Unscoped().Where("id = ?", desired.ID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		now := time.Now()
		desired.CreatedAt, desired.UpdatedAt = now, now
		return true, db.WithContext(ctx).Create(desired).Error
	}
	if err != nil {
		return false, fmt.Errorf("inspect existing row: %w", err)
	}
	if existing.ManagedBy != BuiltinServicesManagedBy {
		logger.Warnf(ctx, "[builtin-mcp] id=%s exists and is not managed by builtin_mcp.yaml; leaving it alone",
			desired.ID)
		return false, nil
	}
	if builtinServiceRowMatches(&existing, desired) {
		return false, nil
	}

	desired.UpdatedAt = time.Now()
	err = db.WithContext(ctx).Unscoped().Model(&types.MCPService{}).
		Where("id = ? AND managed_by = ?", desired.ID, BuiltinServicesManagedBy).
		Select(
			"tenant_id", "name", "description", "usage_instructions", "enabled", "transport_type",
			"url", "headers", "auth_config", "advanced_config", "stdio_config", "env_vars",
			"is_builtin", "managed_by", "deleted_at", "updated_at",
		).
		Updates(desired).Error
	if err != nil {
		return false, err
	}
	if builtinServiceClientBasisChanged(&existing, desired) {
		if err := db.WithContext(ctx).
			Where("tenant_id = ? AND service_id = ?", desired.TenantID, desired.ID).
			Delete(&types.MCPOAuthClient{}).Error; err != nil {
			logger.Warnf(ctx, "[builtin-mcp] reset registered OAuth client of id=%s failed: %v", desired.ID, err)
		} else {
			logger.Infof(ctx, "[builtin-mcp] id=%s server or client changed; registered OAuth client reset",
				desired.ID)
		}
	}
	return true, nil
}

// disableOrphanBuiltinServices sets enabled=false on yaml-managed rows that
// the file no longer declares. Rows already disabled are not updated, so
// repeated starts issue no UPDATE.
func disableOrphanBuiltinServices(ctx context.Context, db *gorm.DB, keepIDs []string) (int64, error) {
	q := db.WithContext(ctx).Model(&types.MCPService{}).
		Where("managed_by = ? AND enabled = ?", BuiltinServicesManagedBy, true)
	if len(keepIDs) > 0 {
		q = q.Where("id NOT IN ?", keepIDs)
	}
	res := q.Update("enabled", false)
	return res.RowsAffected, res.Error
}

// builtinServiceRowMatches reports whether every field the loader manages
// already has the desired value. auth_config is compared decrypted (Scan
// decrypts), so a re-encrypted secret with a fresh nonce is not a change.
func builtinServiceRowMatches(existing, desired *types.MCPService) bool {
	return existing.TenantID == desired.TenantID &&
		existing.Name == desired.Name &&
		existing.Description == desired.Description &&
		existing.UsageInstructions == desired.UsageInstructions &&
		existing.Enabled == desired.Enabled &&
		existing.TransportType == desired.TransportType &&
		derefBuiltinString(existing.URL) == derefBuiltinString(desired.URL) &&
		reflect.DeepEqual(normalizedBuiltinHeaders(existing.Headers), normalizedBuiltinHeaders(desired.Headers)) &&
		reflect.DeepEqual(normalizedBuiltinAuth(existing.AuthConfig), normalizedBuiltinAuth(desired.AuthConfig)) &&
		reflect.DeepEqual(existing.AdvancedConfig, desired.AdvancedConfig) &&
		existing.StdioConfig == nil &&
		len(existing.EnvVars) == 0 &&
		existing.IsBuiltin == desired.IsBuiltin &&
		existing.ManagedBy == desired.ManagedBy &&
		!existing.DeletedAt.Valid
}

// builtinServiceClientBasisChanged reports a change that invalidates a stored
// registered OAuth client: another server, metadata URL or client.
func builtinServiceClientBasisChanged(existing, desired *types.MCPService) bool {
	before, after := normalizedBuiltinAuth(existing.AuthConfig), normalizedBuiltinAuth(desired.AuthConfig)
	return derefBuiltinString(existing.URL) != derefBuiltinString(desired.URL) ||
		before.AuthServerMetadataURL != after.AuthServerMetadataURL ||
		before.ClientID != after.ClientID
}

func normalizedBuiltinAuth(c *types.MCPAuthConfig) types.MCPAuthConfig {
	if c == nil {
		return types.MCPAuthConfig{}
	}
	out := *c
	if len(out.Scopes) == 0 {
		out.Scopes = nil
	}
	if len(out.CustomHeaders) == 0 {
		out.CustomHeaders = nil
	}
	return out
}

func normalizedBuiltinHeaders(h types.MCPHeaders) types.MCPHeaders {
	if len(h) == 0 {
		return nil
	}
	return h
}

func derefBuiltinString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// resolveBuiltinValue interpolates ${NAME} from the environment and trims the
// result. A value that still contains an unresolved placeholder counts as
// empty, so one file works whether or not an optional variable is set.
func resolveBuiltinValue(s string) string {
	v := strings.TrimSpace(builtinServiceEnvPattern.ReplaceAllStringFunc(s, func(m string) string {
		if v := os.Getenv(m[2 : len(m)-1]); v != "" {
			return v
		}
		return m
	}))
	if strings.Contains(v, "${") {
		return ""
	}
	return v
}

func (s BuiltinServiceScopes) resolve() []string {
	var out []string
	for _, item := range s {
		out = append(out, strings.FieldsFunc(resolveBuiltinValue(item), func(r rune) bool {
			return r == ' ' || r == ',' || r == '\t' || r == '\n'
		})...)
	}
	return out
}

// toService validates the entry and converts it into the row to store.
func (e *BuiltinServiceEntry) toService(index int) (*types.MCPService, error) {
	id := strings.TrimSpace(e.ID)
	if !builtinServiceIDPattern.MatchString(id) {
		return nil, fmt.Errorf("entry %d id %q must match %s", index, id, builtinServiceIDPattern)
	}
	name := resolveBuiltinValue(e.Name)
	if name == "" {
		return nil, fmt.Errorf("entry %d (%s) missing name", index, id)
	}
	transport := e.Transport
	if transport == "" {
		transport = types.MCPTransportHTTPStreamable
	}
	switch transport {
	case types.MCPTransportSSE, types.MCPTransportHTTPStreamable:
	case types.MCPTransportStdio:
		return nil, fmt.Errorf("entry %d (%s) uses stdio transport, which is disabled", index, id)
	default:
		return nil, fmt.Errorf("entry %d (%s) has unknown transport %q", index, id, transport)
	}
	url := resolveBuiltinValue(e.URL)
	if url == "" {
		return nil, fmt.Errorf("entry %d (%s) url is empty or its ${...} variable is unset", index, id)
	}

	var headers types.MCPHeaders
	for k, v := range e.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		value := resolveBuiltinValue(v)
		if value == "" {
			return nil, fmt.Errorf("entry %d (%s) header %q is empty or its ${...} variable is unset", index, id, key)
		}
		if headers == nil {
			headers = types.MCPHeaders{}
		}
		headers[key] = value
	}

	auth, err := e.Auth.toAuthConfig()
	if err != nil {
		return nil, fmt.Errorf("entry %d (%s) %w", index, id, err)
	}

	advanced := types.GetDefaultAdvancedConfig()
	if e.Advanced != nil {
		if e.Advanced.Timeout != nil {
			advanced.Timeout = *e.Advanced.Timeout
		}
		if e.Advanced.RetryCount != nil {
			advanced.RetryCount = *e.Advanced.RetryCount
		}
		if e.Advanced.RetryDelay != nil {
			advanced.RetryDelay = *e.Advanced.RetryDelay
		}
	}
	enabled := true
	if e.Enabled != nil {
		enabled = *e.Enabled
	}

	service := &types.MCPService{
		ID:                id,
		TenantID:          BuiltinServicesTenantID,
		Name:              name,
		Description:       resolveBuiltinValue(e.Description),
		UsageInstructions: resolveBuiltinValue(e.UsageInstructions),
		Enabled:           enabled,
		TransportType:     transport,
		URL:               &url,
		Headers:           headers,
		AuthConfig:        auth,
		AdvancedConfig:    advanced,
		IsBuiltin:         true,
		ManagedBy:         BuiltinServicesManagedBy,
	}
	if builtinServiceURLValidator != nil {
		if err := builtinServiceURLValidator(service); err != nil {
			return nil, fmt.Errorf("entry %d (%s): %w", index, id, err)
		}
	}
	return service, nil
}

// toAuthConfig validates the auth block and maps it onto the row's
// auth_config. type none (or empty) stores no auth config.
func (a BuiltinServiceAuth) toAuthConfig() (*types.MCPAuthConfig, error) {
	switch strings.TrimSpace(a.Type) {
	case "", "none":
		return nil, nil
	case string(types.MCPAuthOAuth):
		auth := &types.MCPAuthConfig{
			AuthType:              types.MCPAuthOAuth,
			ClientID:              resolveBuiltinValue(a.ClientID),
			ClientSecret:          resolveBuiltinValue(a.ClientSecret),
			AuthServerMetadataURL: resolveBuiltinValue(a.AuthServerMetadataURL),
			Scopes:                a.Scopes.resolve(),
		}
		if auth.ClientSecret != "" && auth.ClientID == "" {
			return nil, fmt.Errorf("sets client_secret without client_id")
		}
		return auth, nil
	case string(types.MCPAuthAPIKey):
		auth := &types.MCPAuthConfig{
			AuthType:     types.MCPAuthAPIKey,
			APIKey:       resolveBuiltinValue(a.APIKey),
			APIKeyHeader: resolveBuiltinValue(a.APIKeyHeader),
		}
		if auth.APIKey == "" {
			return nil, fmt.Errorf("api_key auth has an empty api_key")
		}
		return auth, nil
	case string(types.MCPAuthBearer):
		auth := &types.MCPAuthConfig{AuthType: types.MCPAuthBearer, Token: resolveBuiltinValue(a.Token)}
		if auth.Token == "" {
			return nil, fmt.Errorf("bearer auth has an empty token")
		}
		return auth, nil
	default:
		return nil, fmt.Errorf("has unknown auth.type %q", a.Type)
	}
}
