package types

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

var (
	// ErrMCPSharedRefreshForbidden requires an administrator to sync a shared directory in settings.
	ErrMCPSharedRefreshForbidden = errors.New("refreshing a shared MCP directory requires an administrator")
	// ErrMCPServiceNotFound is returned when the workspace cannot see this MCP service.
	ErrMCPServiceNotFound = errors.New("MCP service not found")
	// ErrMCPOAuthPrincipalRequired is returned when an OAuth directory is read without a user.
	ErrMCPOAuthPrincipalRequired = errors.New("OAuth metadata requires an authenticated principal")
	// ErrMCPMetadataStorage is returned when the metadata repository is unavailable.
	ErrMCPMetadataStorage = errors.New("MCP metadata storage is unavailable")
	// ErrMCPMetadataConnectionUnverified means the current connection could not be checked.
	ErrMCPMetadataConnectionUnverified = errors.New("could not verify current MCP connection")
	// ErrMCPMetadataConnectionChanged is returned when a refresh races a connection edit.
	ErrMCPMetadataConnectionChanged = errors.New("MCP connection changed during refresh")
	// ErrMCPMetadataTooLarge is returned when the serialized directory exceeds 8 MiB.
	ErrMCPMetadataTooLarge = errors.New("MCP metadata exceeds the 8 MiB storage limit")
	// ErrMCPMetadataInvalidTools is returned when the listed directory has empty or duplicate names.
	ErrMCPMetadataInvalidTools = errors.New("MCP directory contains empty or duplicate tool names")
)

// MCPServerInfo is the server identity an MCP initialize reported for a
// directory, kept so a later connection can tell whether the server changed.
type MCPServerInfo struct {
	Name        string
	Version     string
	Description string
}

// MCPMetadata is a complete, explicitly synchronized directory. OAuth snapshots
// are scoped to the authorizing principal; they must never become tenant-wide.
type MCPMetadata struct {
	TenantID          uint64     `json:"-"                  gorm:"primaryKey;autoIncrement:false"`
	ServiceID         string     `json:"service_id"         gorm:"primaryKey;type:varchar(36)" extensions:"x-agent=mcp_service_id"`
	Principal         string     `json:"-"                  gorm:"primaryKey;type:varchar(255)"`
	ConfigFingerprint string     `json:"-"                  gorm:"type:varchar(64);not null"`
	Tools             []*MCPTool `json:"tools"              gorm:"serializer:json;type:jsonb;not null" extensions:"x-agent"`
	Instructions      string     `json:"instructions"       gorm:"type:text"`
	ServerName        string     `json:"server_name" extensions:"x-agent"`
	ServerVersion     string     `json:"server_version" extensions:"x-agent"`
	ServerDescription string     `json:"server_description" gorm:"type:text"`
	SyncedAt          time.Time  `json:"synced_at" extensions:"x-agent"`
	Stale             bool       `json:"stale"              gorm:"-" extensions:"x-agent"`
}

// MCPMetadataSummary is the list-card view of a snapshot: counts only, no tool payloads.
type MCPMetadataSummary struct {
	ServiceID         string    `gorm:"column:service_id"`
	Principal         string    `gorm:"column:principal"`
	ConfigFingerprint string    `gorm:"column:config_fingerprint"`
	ToolCount         int       `gorm:"column:tool_count"`
	SyncedAt          time.Time `gorm:"column:synced_at"`
	ServerName        string    `gorm:"column:server_name"`
}

// TableName returns the directory snapshot table.
func (MCPMetadata) TableName() string { return "mcp_metadata" }

// MCPConfigFingerprint excludes display text and enabled state: editing documentation does not change
// upstream identity. Secrets affect identity but only their digest is stored. Dynamic headers are
// excluded too: they are never sent on tools/list, so they cannot change the directory.
func MCPConfigFingerprint(s *MCPService) string {
	return mcpConfigFingerprint(s, directoryAuth(s))
}

// MatchesMCPConfig also accepts directories saved with an explicit, empty
// auth_config before that and an absent config shared the same fingerprint.
func MatchesMCPConfig(s *MCPService, fingerprint string) bool {
	auth := directoryAuth(s)
	return fingerprint == mcpConfigFingerprint(s, auth) ||
		(auth == nil && fingerprint == mcpConfigFingerprint(s, json.RawMessage("{}")))
}

func directoryAuth(s *MCPService) json.RawMessage {
	if s.AuthConfig == nil {
		return nil
	}
	auth := *s.AuthConfig
	auth.DynamicHeaders = nil
	raw, _ := json.Marshal(&auth)
	if string(raw) == "{}" {
		return nil
	}
	return raw
}

func mcpConfigFingerprint(s *MCPService, auth json.RawMessage) string {
	raw, _ := json.Marshal(struct {
		Transport MCPTransportType
		URL       *string
		Headers   MCPHeaders
		Auth      json.RawMessage
		Stdio     *MCPStdioConfig
		Env       MCPEnvVars
	}{s.TransportType, s.URL, s.Headers, auth, s.StdioConfig, s.EnvVars})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
