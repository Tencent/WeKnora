package types

import "time"

// PlatformUserImportRow identifies one employee and the expected account version.
type PlatformUserImportRow struct {
	EmployeeNo        string     `json:"employee_no"`
	Username          string     `json:"username"`
	Email             string     `json:"email"`
	ExpectedUpdatedAt *time.Time `json:"expected_updated_at,omitempty"`
}

// PlatformUserBulkRequest describes a preview or application of employee changes.
type PlatformUserBulkRequest struct {
	Apply     bool                    `json:"apply"`
	Operation string                  `json:"operation"`
	TenantID  uint64                  `json:"tenant_id"`
	Role      TenantRole              `json:"role"`
	Rows      []PlatformUserImportRow `json:"rows"`
}

// PlatformUserBulkResult reports the outcome of one employee row.
type PlatformUserBulkResult struct {
	Row        int        `json:"row"`
	EmployeeNo string     `json:"employee_no"`
	UserID     string     `json:"user_id,omitempty"`
	Action     string     `json:"action"`
	Error      string     `json:"error,omitempty"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

// PlatformUserDetails contains memberships and safe MCP usage metadata.
type PlatformUserDetails struct {
	UserID            string       `json:"user_id"`
	Memberships       []Membership `json:"memberships"`
	MCPKeyCount       int64        `json:"mcp_key_count"`
	ActiveMCPKeyCount int64        `json:"active_mcp_key_count"`
	LastMCPUsedAt     *time.Time   `json:"last_mcp_used_at,omitempty"`
	LastOALoginAt     *time.Time   `json:"last_oa_login_at,omitempty"`
}
