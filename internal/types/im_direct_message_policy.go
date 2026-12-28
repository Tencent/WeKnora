package types

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// IMDirectMessagePolicy is the per-tenant policy for IM direct messages.
//
// A row exists only for tenants an operator explicitly configured. Tenants
// without a row keep the fail-closed default: every direct message is dropped.
// The table is deliberately separate from im_channels because the policy is
// tenant-wide, not per channel, and removing the feature is a drop table rather
// than a column rewind.
type IMDirectMessagePolicy struct {
	ID string `json:"id" gorm:"type:varchar(36);primaryKey"`
	// TenantID is the unique key: at most one policy row per tenant.
	TenantID uint64 `json:"tenant_id" gorm:"not null;uniqueIndex:idx_im_dm_policy_tenant"`
	// Enabled is the master switch. False drops every direct message.
	Enabled bool `json:"enabled" gorm:"not null;default:false"`
	// AllowedOpenIDs is the JSON encoding of a string slice. It is stored as
	// text rather than JSONB so the same schema works on PostgreSQL and SQLite.
	// Entries may be app-scoped open_ids or platform-wide union_ids; the field
	// name is retained for compatibility with existing rows and API clients.
	AllowedOpenIDs string    `json:"allowed_open_ids" gorm:"type:text;not null;default:'[]'"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// BeforeCreate sets ID for IMDirectMessagePolicy.
func (p *IMDirectMessagePolicy) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}

// TableName pins the table name so a rename of the Go type cannot silently
// orphan the migration.
func (p *IMDirectMessagePolicy) TableName() string {
	return "im_direct_message_policies"
}

// ParseAllowedOpenIDs decodes the stored allowlist. An unreadable value is
// reported to the caller, which must treat it as an empty list (fail-closed).
func ParseAllowedOpenIDs(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, err
	}
	if ids == nil {
		return []string{}, nil
	}
	return ids, nil
}

// MarshalAllowedOpenIDs encodes an allowlist for storage.
func MarshalAllowedOpenIDs(ids []string) (string, error) {
	if ids == nil {
		ids = []string{}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
