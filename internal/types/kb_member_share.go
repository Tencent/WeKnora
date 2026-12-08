package types

import "time"

// KBMemberShare is one invitation and, once accepted, the member's grant.
// ExpiresAt limits use of the invitation. An accepted grant lasts until revoked.
type KBMemberShare struct {
	ID              string        `json:"id" gorm:"primaryKey;type:varchar(36)"`
	KnowledgeBaseID string        `json:"-" gorm:"not null"`
	UserID          string        `json:"user_id" gorm:"not null"`
	Permission      OrgMemberRole `json:"permission" gorm:"not null"`
	TokenHash       string        `json:"-" gorm:"not null"`
	ExpiresAt       time.Time     `json:"expires_at" gorm:"not null"`
	AcceptedAt      *time.Time    `json:"accepted_at"`
	RevokedAt       *time.Time    `json:"-"`
	Email           string        `json:"email,omitempty" gorm:"->;-:migration"`
	Username        string        `json:"username,omitempty" gorm:"->;-:migration"`
}

func (KBMemberShare) TableName() string { return "kb_member_shares" }

// KBMemberView is the projection for a live invitation or grant.
type KBMemberView struct {
	KBMemberShare
	Status string `json:"status"`
}

func (m KBMemberShare) View() KBMemberView {
	status := "pending"
	m.ExpiresAt = m.ExpiresAt.UTC()
	if m.AcceptedAt != nil {
		status = "accepted"
		accepted := m.AcceptedAt.UTC()
		m.AcceptedAt = &accepted
	}
	return KBMemberView{KBMemberShare: m, Status: status}
}

type KBMemberInviteRequest struct {
	UserID         string        `json:"user_id" binding:"omitempty,max=36"`
	RecipientEmail string        `json:"recipient_email" binding:"omitempty,max=255"`
	Permission     OrgMemberRole `json:"permission"`
}

type KBMemberShareList struct {
	Members           []KBMemberView `json:"members"`
	DefaultPermission OrgMemberRole  `json:"default_permission"`
}

type KBMemberInviteResult struct {
	Member      KBMemberView `json:"member"`
	InviteToken string       `json:"invite_token"`
}

type KBMemberInvitationView struct {
	KnowledgeBaseID   string       `json:"knowledge_base_id"`
	KnowledgeBaseName string       `json:"knowledge_base_name"`
	Member            KBMemberView `json:"member"`
}

type OutgoingKnowledgeBaseShare struct {
	KnowledgeBaseID     string `json:"knowledge_base_id"`
	KnowledgeBaseName   string `json:"knowledge_base_name"`
	ReadyKnowledgeCount int64  `json:"ready_knowledge_count"`
	Active              bool   `json:"active"`
}

func IsKBMemberPermission(permission OrgMemberRole) bool {
	return permission == OrgRoleViewer || permission == OrgRoleEditor
}
