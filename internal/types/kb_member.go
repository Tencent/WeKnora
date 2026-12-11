package types

import (
	"time"

	"gorm.io/gorm"
)

// KBVisibility controls who inside the owning tenant can see a knowledge base.
//
// The zero value is not a valid state: rows created before migration 000143 /
// 000057 carry the 'tenant' database default, and any row that never touched
// the database (synthesised handler rows, fixtures) must be treated as
// unknown rather than inferred from an empty string. Authorization code loads
// the authoritative row through access.KBMemberLookup instead of trusting the
// zero value (see KnowledgeBase.ACLLoaded).
type KBVisibility string

const (
	// KBVisibilityTenant means every member of the owning tenant can read the
	// knowledge base (legacy behaviour, the migration default).
	KBVisibilityTenant KBVisibility = "tenant"
	// KBVisibilityMembers means only the creator, tenant Owner/Admin, and the
	// explicit kb_members rows can read the knowledge base.
	KBVisibilityMembers KBVisibility = "members"
)

// IsValid reports whether v is one of the two defined visibilities.
func (v KBVisibility) IsValid() bool {
	switch v {
	case KBVisibilityTenant, KBVisibilityMembers:
		return true
	default:
		return false
	}
}

// Normalize collapses an unknown/empty visibility to the legacy tenant value.
//
// This is a display/serialisation fallback for objects that never came from
// the repository (JSON defaults, UI prefill) and MUST NOT be used to decide
// whether an authorization check may skip loading the authoritative row.
func (v KBVisibility) Normalize() KBVisibility {
	if v.IsValid() {
		return v
	}
	return KBVisibilityTenant
}

// KBMemberSubjectTypeUser is the only supported subject type: KB membership is
// granted to individual users inside the KB's own tenant (documented as an
// extension point for future user groups, not implemented yet).
const KBMemberSubjectTypeUser = "user"

// KBAccessRecord is the authoritative ACL projection of one knowledge base row.
// It is what KBMemberLookup.LoadKBACL returns when a caller only has a bare
// KB reference and must not infer the visibility from an empty string.
type KBAccessRecord struct {
	// ID is the knowledge base ID the record was loaded for.
	ID string `json:"id"`
	// TenantID is the tenant that owns the knowledge base (never changes).
	TenantID uint64 `json:"tenant_id"`
	// CreatorID is the user ID recorded as the KB creator; may be empty for
	// legacy rows created before the RBAC backfill.
	CreatorID string `json:"creator_id"`
	// Visibility is the persisted visibility.
	Visibility KBVisibility `json:"visibility"`
}

// KBMember is one explicit, non-creator membership on a members-only knowledge
// base. Creator access is derived from knowledge_bases.creator_id and has no
// row here (design Q9: no mandatory creator row).
type KBMember struct {
	// Surrogate primary key.
	ID uint64 `json:"id" gorm:"primaryKey;autoIncrement"`
	// TenantID is the KB's tenant, denormalised from knowledge_bases so the
	// "my member KB IDs" list filter is a single index lookup.
	TenantID uint64 `json:"tenant_id" gorm:"not null;index"`
	// KBID references knowledge_bases.id.
	KBID string `json:"kb_id" gorm:"column:kb_id;type:varchar(36);not null;index"`
	// SubjectType is the kind of principal; only KBMemberSubjectTypeUser is
	// supported in this release.
	SubjectType string `json:"subject_type" gorm:"type:varchar(16);not null;default:'user'"`
	// SubjectID is the user ID of the member.
	SubjectID string `json:"subject_id" gorm:"type:varchar(36);not null;index"`
	// Role is the stored KB role (viewer/editor/admin). Content and read
	// decisions must use the tenant-capped effective role; member management
	// decisions use this stored role (design §5.4).
	Role OrgMemberRole `json:"role" gorm:"type:varchar(16);not null"`
	// CreatedBy is the user ID that granted the membership.
	CreatedBy string `json:"created_by" gorm:"type:varchar(36);not null;default:''"`
	// CreatedAt is when the membership was granted.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when the membership role last changed.
	UpdatedAt time.Time `json:"updated_at"`
	// DeletedAt soft-deletes the row; re-adding a member inserts a new row and
	// keeps the historical one for audit (design Q4).
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName binds KBMember to the kb_members table.
func (KBMember) TableName() string {
	return "kb_members"
}

// KBMemberListQuery is the pagination/search filter for one KB's member list.
type KBMemberListQuery struct {
	// Page is the 1-based page number; non-positive means page 1.
	Page int
	// PageSize is the maximum number of rows per page; non-positive means the
	// service default, values above the maximum are clamped by the service.
	PageSize int
	// Search is a case-insensitive fuzzy match on invitee email/username.
	Search string
}

// AddKBMemberRequest is the body of POST /knowledge-bases/:id/members.
type AddKBMemberRequest struct {
	// UserID is the workspace user to grant the KB role to.
	UserID string `json:"user_id" binding:"required"`
	// Role is the stored KB role: viewer, editor or admin.
	Role OrgMemberRole `json:"role" binding:"required"`
}

// UpdateKBVisibilityRequest is the body of PUT
// /knowledge-bases/:id/visibility.
type UpdateKBVisibilityRequest struct {
	// Visibility is the target state: tenant (whole workspace) or members
	// (creator + explicit members only).
	Visibility KBVisibility `json:"visibility" binding:"required"`
}

// UpdateKBMemberRoleRequest is the body of PUT
// /knowledge-bases/:id/members/:user_id.
type UpdateKBMemberRoleRequest struct {
	// Role is the new stored KB role: viewer, editor or admin.
	Role OrgMemberRole `json:"role" binding:"required"`
}

// KBMemberView is the API projection of one logical member row. It carries the
// user display fields the management UI needs and never exposes the raw row's
// soft-delete bookkeeping.
type KBMemberView struct {
	// UserID is the member's user ID.
	UserID string `json:"user_id"`
	// Username is the member's display name.
	Username string `json:"username"`
	// Email is the member's email.
	Email string `json:"email"`
	// Avatar is the member's avatar URL when available.
	Avatar string `json:"avatar,omitempty"`
	// Role is the stored KB role.
	Role OrgMemberRole `json:"role"`
	// Source is "creator" for the KB creator row and "member" for explicit
	// kb_members rows.
	Source string `json:"source"`
	// TenantRole is the member's tenant role; omitted for callers that cannot
	// manage members (design Q1).
	TenantRole TenantRole `json:"tenant_role,omitempty"`
	// CreatedBy is the user ID that granted the membership.
	CreatedBy string `json:"created_by"`
	// CreatedAt is when the membership was granted.
	CreatedAt time.Time `json:"created_at"`
}

// KBMemberViewSourceCreator marks the synthetic creator row in KBMemberView.
const KBMemberViewSourceCreator = "creator"

// KBMemberViewSourceMember marks explicit kb_members rows in KBMemberView.
const KBMemberViewSourceMember = "member"

// KBVisibilityWarning is one non-blocking notice returned by the visibility
// switch (design §9.4). The only defined warning today is
// "shared_agent_all_scope": the switch does not fail for an `all`-scope shared
// agent, but that agent silently loses access to the KB at runtime because
// members-only KBs are excluded from every sharing surface (D10).
type KBVisibilityWarning struct {
	// Reason is the machine-readable warning code.
	Reason string `json:"reason"`
	// AgentID names the shared agent the warning is about, when applicable.
	AgentID string `json:"agent_id,omitempty"`
}

// KBVisibilityWarningSharedAgentAllScope is the warning emitted for every
// shared agent whose KB scope is "all": the agent keeps working for its other
// KBs but stops exposing this one.
const KBVisibilityWarningSharedAgentAllScope = "shared_agent_all_scope"

// KBSharedSurfaceRefs enumerates every sharing surface that still references a
// knowledge base (design §7.2). It is produced by the visibility probe before
// a tenant→members switch: any entry in the conflict fields blocks the switch
// with 409, while AllScopeSharedAgents are reported as non-blocking warnings.
type KBSharedSurfaceRefs struct {
	// OrgShares is the number of kb_shares rows (organization sharing).
	OrgShares int `json:"org_shares"`
	// SharedAgents lists shared agents whose `selected` scope contains the KB.
	SharedAgents []string `json:"shared_agents"`
	// AllScopeSharedAgents lists shared agents whose scope is "all"; they lose
	// the KB at runtime but do not block the switch (design §9.4 warning).
	AllScopeSharedAgents []string `json:"all_scope_shared_agents"`
	// EmbedChannels lists enabled embed channels whose agent selects the KB.
	EmbedChannels []string `json:"embed_channels"`
	// IMChannels lists IM channels that explicitly reference the KB, either by
	// binding it as their ingestion KB or through their agent's selected scope.
	IMChannels []string `json:"im_channels"`
	// Automations lists automations whose run configuration explicitly names
	// the KB. The current schema has no KB reference on automations, so this is
	// always empty; the field is part of the contract for a future schema
	// extension (design §7.2).
	Automations []string `json:"automations"`
}

// HasConflict reports whether any blocking sharing surface references the KB.
func (r *KBSharedSurfaceRefs) HasConflict() bool {
	return r != nil && (r.OrgShares > 0 || len(r.SharedAgents) > 0 ||
		len(r.EmbedChannels) > 0 || len(r.IMChannels) > 0 || len(r.Automations) > 0)
}

// Reasons returns the blocking conflict categories in the deterministic order
// the API details use (design §9.3): kb_shared_to_org, shared_agent_conflict,
// embed_channel_conflict, im_channel_conflict, automation_conflict.
func (r *KBSharedSurfaceRefs) Reasons() []string {
	if r == nil {
		return nil
	}
	reasons := make([]string, 0, 5)
	if r.OrgShares > 0 {
		reasons = append(reasons, "kb_shared_to_org")
	}
	if len(r.SharedAgents) > 0 {
		reasons = append(reasons, "shared_agent_conflict")
	}
	if len(r.EmbedChannels) > 0 {
		reasons = append(reasons, "embed_channel_conflict")
	}
	if len(r.IMChannels) > 0 {
		reasons = append(reasons, "im_channel_conflict")
	}
	if len(r.Automations) > 0 {
		reasons = append(reasons, "automation_conflict")
	}
	return reasons
}

// Warnings returns the non-blocking warnings of a successful switch.
func (r *KBSharedSurfaceRefs) Warnings() []KBVisibilityWarning {
	if r == nil || len(r.AllScopeSharedAgents) == 0 {
		return nil
	}
	warnings := make([]KBVisibilityWarning, 0, len(r.AllScopeSharedAgents))
	for _, agentID := range r.AllScopeSharedAgents {
		warnings = append(warnings, KBVisibilityWarning{
			Reason:  KBVisibilityWarningSharedAgentAllScope,
			AgentID: agentID,
		})
	}
	return warnings
}

// KBMemberCaller describes the caller's own relationship to the KB in a member
// list response.
type KBMemberCaller struct {
	// TenantRole is the caller's workspace role; omitted for callers that
	// cannot manage members.
	TenantRole TenantRole `json:"tenant_role,omitempty"`
	// MyKBRole is the caller's stored KB role when they are an explicit member,
	// "admin" for the creator/tenant-admin override, and empty otherwise.
	MyKBRole OrgMemberRole `json:"my_kb_role,omitempty"`
	// CanManageMembers reports the effective member-management ability.
	CanManageMembers bool `json:"can_manage_members"`
}

// KBMemberPage is the paginated member list response.
type KBMemberPage struct {
	// Members is the current page of logical member rows.
	Members []*KBMemberView `json:"members"`
	// Total is the number of logical rows (creator included when present).
	Total int64 `json:"total"`
	// Page is the 1-based page number that was served.
	Page int `json:"page"`
	// PageSize is the page size that was served.
	PageSize int `json:"page_size"`
	// Caller describes the caller's own relationship to the KB.
	Caller KBMemberCaller `json:"caller"`
}
