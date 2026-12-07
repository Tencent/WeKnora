package types

import "strings"

// Invitation candidate lifecycle states, as seen from one workspace.
const (
	// InvitationCandidateStatusAvailable means the account may be invited.
	InvitationCandidateStatusAvailable = "available"
	// InvitationCandidateStatusPending means a pending (non share-link)
	// invitation already exists for this workspace; selecting it again is
	// forbidden.
	InvitationCandidateStatusPending = "pending"
)

// Batch invitation per-user outcome codes.
const (
	// InvitationBatchStatusInvited — a pending invitation was created.
	InvitationBatchStatusInvited = "invited"
	// InvitationBatchStatusAdded — auto-accept is on, the user joined directly.
	InvitationBatchStatusAdded = "added"
	// InvitationBatchStatusAlreadyMember — duplicate: already a member.
	InvitationBatchStatusAlreadyMember = "already_member"
	// InvitationBatchStatusAlreadyInvited — duplicate: pending invitation exists.
	InvitationBatchStatusAlreadyInvited = "already_invited"
	// InvitationBatchStatusNotFound — no such registered account.
	InvitationBatchStatusNotFound = "not_found"
	// InvitationBatchStatusIneligible — account is disabled or otherwise not invitable.
	InvitationBatchStatusIneligible = "ineligible"
	// InvitationBatchStatusFailed — transient/unknown failure; safe to retry.
	InvitationBatchStatusFailed = "failed"
)

// InvitationCandidateQuery is the repository filter for the candidate
// directory. Keyword is matched case-insensitively as an escaped substring.
type InvitationCandidateQuery struct {
	TenantID uint64
	Keyword  string
	Offset   int
	Limit    int
}

// InvitationCandidateRow is the repository projection used to build
// InvitationCandidate. It deliberately carries only identity fields.
type InvitationCandidateRow struct {
	UserID     string `json:"user_id"`
	Username   string `json:"username"`
	Email      string `json:"email"`
	RealName   string `json:"real_name"`
	RJName     string `json:"rj_name"`
	EmployeeNo string `json:"employee_no"`
	Department string `json:"department"`
	// Pending is true when a pending per-user invitation exists in the tenant.
	Pending bool `json:"pending"`
}

// InvitationCandidate is the DTO returned by
// GET /tenants/:id/invitation-candidates. It is intentionally separate from
// types.User and types.EnterpriseUser: no roles, tenant ids, admin flags,
// avatar, organisation raw values or timestamps are exposed.
type InvitationCandidate struct {
	UserID string `json:"user_id"`
	// Name is the OA real name (XM) when known; empty for local accounts.
	Name string `json:"name,omitempty"`
	// CompanyName is the in-company display name (RJXM) when known.
	CompanyName string `json:"company_name,omitempty"`
	// Username is the account name (OA account for OA-provisioned users).
	Username string `json:"username"`
	// EmployeeNo is the SID work number when the account is linked.
	EmployeeNo string `json:"employee_no,omitempty"`
	Email      string `json:"email"`
	// Department is populated only when a human-readable org unit name exists.
	Department string `json:"department,omitempty"`
	// Status is one of InvitationCandidateStatus*.
	Status string `json:"status"`
}

// NewInvitationCandidate projects a repository row into the public DTO.
func NewInvitationCandidate(r InvitationCandidateRow) InvitationCandidate {
	status := InvitationCandidateStatusAvailable
	if r.Pending {
		status = InvitationCandidateStatusPending
	}
	return InvitationCandidate{
		UserID:      r.UserID,
		Name:        strings.TrimSpace(r.RealName),
		CompanyName: strings.TrimSpace(r.RJName),
		Username:    r.Username,
		EmployeeNo:  strings.TrimSpace(r.EmployeeNo),
		Email:       r.Email,
		Department:  strings.TrimSpace(r.Department),
		Status:      status,
	}
}

// InvitationBatchResult is the per-user outcome of a batch invitation.
type InvitationBatchResult struct {
	UserID string `json:"user_id"`
	// Status is one of InvitationBatchStatus*.
	Status string `json:"status"`
	// Retryable reports whether re-submitting this user alone may succeed.
	Retryable    bool   `json:"retryable"`
	Message      string `json:"message,omitempty"`
	InvitationID uint64 `json:"invitation_id,omitempty"`
}

// InvitationBatchSummary aggregates InvitationBatchResult values.
type InvitationBatchSummary struct {
	Total int `json:"total"`
	// Succeeded counts invited + added.
	Succeeded int `json:"succeeded"`
	// Duplicate counts already_member + already_invited.
	Duplicate int `json:"duplicate"`
	// Failed counts everything else.
	Failed int `json:"failed"`
}

// SummarizeInvitationBatch folds results into a summary.
func SummarizeInvitationBatch(results []InvitationBatchResult) InvitationBatchSummary {
	s := InvitationBatchSummary{Total: len(results)}
	for _, r := range results {
		switch r.Status {
		case InvitationBatchStatusInvited, InvitationBatchStatusAdded:
			s.Succeeded++
		case InvitationBatchStatusAlreadyMember, InvitationBatchStatusAlreadyInvited:
			s.Duplicate++
		default:
			s.Failed++
		}
	}
	return s
}
