package service

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

// ErrManagementDenied reports that the caller cannot manage the requested policy.
var ErrManagementDenied = errors.New("document ACL management denied")

// ManagementStore loads and updates tenant- and knowledge-base-bound document policies.
type ManagementStore interface {
	LookupInKnowledgeBase(context.Context, int64, string, string) (store.State, error)
	ReplaceLocalForKnowledgeBaseAudited(
		context.Context,
		int64,
		string,
		string,
		int64,
		policy.Mode,
		[]policy.Subject,
		string,
		store.AuditWriter,
	) (int64, error)
}

// ManagementGate must resolve the actor from the authenticated server context,
// verify native management permission and the document creator/admin rules.
type ManagementGate interface {
	Authorize(context.Context, int64, string, string) (actorID string, err error)
}

// ManagementAudit supplies the transactional audit writer for a local policy update.
type ManagementAudit func(context.Context, string) (store.AuditWriter, error)

// Manager authorizes policy reads and versioned local updates.
type Manager struct {
	store ManagementStore
	gate  ManagementGate
	audit ManagementAudit
}

// NewManager wires the authorization gate, policy store and transactional audit writer.
func NewManager(repository ManagementStore, gate ManagementGate, audit ManagementAudit) *Manager {
	return &Manager{store: repository, gate: gate, audit: audit}
}

// ManageUpdate carries a replacement policy and the version it must supersede.
type ManageUpdate struct {
	TenantID        int64
	KnowledgeBaseID string
	KnowledgeID     string
	ExpectedVersion int64
	Mode            policy.Mode
	Grants          []policy.Subject
}

func (m *Manager) authorize(ctx context.Context, tenant int64, kb, document string) (string, error) {
	if m == nil || m.store == nil || m.gate == nil || tenant <= 0 || strings.TrimSpace(kb) == "" ||
		strings.TrimSpace(document) == "" {
		return "", ErrInvalidRequest
	}
	actor, err := m.gate.Authorize(ctx, tenant, kb, document)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(actor) == "" {
		return "", ErrManagementDenied
	}
	return actor, nil
}

func (m *Manager) Read(ctx context.Context, tenant int64, kb, document string) (store.State, error) {
	if _, err := m.authorize(ctx, tenant, kb, document); err != nil {
		return store.State{}, err
	}
	return m.store.LookupInKnowledgeBase(ctx, tenant, document, kb)
}

// Update authorizes and audits a versioned replacement of the local policy.
func (m *Manager) Update(ctx context.Context, request ManageUpdate) (int64, error) {
	actor, err := m.authorize(ctx, request.TenantID, request.KnowledgeBaseID, request.KnowledgeID)
	if err != nil {
		return 0, err
	}
	if m.audit == nil {
		return 0, ErrInvalidRequest
	}
	writer, err := m.audit(ctx, request.KnowledgeBaseID)
	if err != nil {
		return 0, err
	}
	if writer == nil {
		return 0, ErrInvalidRequest
	}
	return m.store.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		request.TenantID,
		request.KnowledgeID,
		request.KnowledgeBaseID,
		request.ExpectedVersion,
		request.Mode,
		request.Grants,
		actor,
		writer,
	)
}
