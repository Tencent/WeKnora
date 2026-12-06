package types

import (
	"fmt"

	"github.com/google/uuid"
)

// AgentUseAccess restricts use of one agent without granting authoring rights.
// Nil preserves the existing workspace-wide behavior.
type AgentUseAccess struct {
	Mode    string       `json:"mode" binding:"required" enums:"workspace,restricted"`
	UserIDs []string     `json:"user_ids,omitempty"`
	Roles   []TenantRole `json:"roles,omitempty"`
}

// Validate checks the administrator-managed allowlist.
func (p AgentUseAccess) Validate() error {
	if p.Mode != "workspace" && p.Mode != "restricted" {
		return fmt.Errorf("mode must be workspace or restricted")
	}
	if len(p.UserIDs) > 200 || len(p.Roles) > 2 {
		return fmt.Errorf("at most 200 users and two member roles are allowed")
	}
	if p.Mode == "workspace" && (len(p.UserIDs) != 0 || len(p.Roles) != 0) {
		return fmt.Errorf("workspace mode does not accept grants")
	}
	for _, id := range p.UserIDs {
		if _, err := uuid.Parse(id); err != nil {
			return fmt.Errorf("user_ids must contain UUIDs")
		}
	}
	for _, role := range p.Roles {
		if role != TenantRoleViewer && role != TenantRoleContributor {
			return fmt.Errorf("roles must contain viewer or contributor")
		}
	}
	return nil
}
