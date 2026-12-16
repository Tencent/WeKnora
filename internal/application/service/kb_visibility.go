package service

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// errKBVisibilityProbeUnconfigured is returned by the probe when one of its
// dependencies is missing. The switch must fail closed: an unconfigured probe
// can never be read as "no sharing surface references this KB".
var errKBVisibilityProbeUnconfigured = errors.New("kb visibility: sharing-surface probe is not configured")

// KBVisibilityProbe enumerates every sharing surface that explicitly references
// a knowledge base (design §7.2, D10). A tenant→members switch runs it before
// mutating knowledge_bases.visibility; any conflict blocks the switch with 409
// so the D10 invariant "a members-only KB is exposed by no sharing surface"
// holds from the moment the visibility flips.
//
// The probe reads through the existing repositories (no new SQL dialect
// surface) except for im_channels, which has no repository interface; that one
// query is a plain GORM read so it stays dialect-neutral.
type KBVisibilityProbe struct {
	shares      interfaces.KBShareRepository
	agents      interfaces.CustomAgentRepository
	agentShares interfaces.AgentShareRepository
	embeds      interfaces.EmbedChannelRepository
	db          *gorm.DB
}

// NewKBVisibilityProbe builds the D10 probe. Every dependency is provided by
// the container in production; unit tests may pass nil for categories they do
// not exercise, and the probe then fails closed for those categories.
func NewKBVisibilityProbe(
	shares interfaces.KBShareRepository,
	agents interfaces.CustomAgentRepository,
	agentShares interfaces.AgentShareRepository,
	embeds interfaces.EmbedChannelRepository,
	db *gorm.DB,
) *KBVisibilityProbe {
	return &KBVisibilityProbe{
		shares:      shares,
		agents:      agents,
		agentShares: agentShares,
		embeds:      embeds,
		db:          db,
	}
}

// imChannelKBReference is the projection of one im_channels row the probe
// needs: the explicit ingestion KB binding and the agent (whose selected KB
// scope is the other way an IM channel can reference a KB).
type imChannelKBReference struct {
	ID              string `gorm:"column:id"`
	AgentID         string `gorm:"column:agent_id"`
	KnowledgeBaseID string `gorm:"column:knowledge_base_id"`
	Enabled         bool   `gorm:"column:enabled"`
}

// Probe returns the sharing surfaces that still reference kb. It never treats
// a lookup failure as "no reference": errors are returned to the caller, which
// must answer 503 (design §7.2 "失败方向一律拒绝").
func (p *KBVisibilityProbe) Probe(
	ctx context.Context, kb *types.KnowledgeBase,
) (*types.KBSharedSurfaceRefs, error) {
	if p == nil {
		return nil, errKBVisibilityProbeUnconfigured
	}
	if kb == nil || kb.ID == "" || kb.TenantID == 0 {
		return nil, errors.New("kb visibility: probe requires an authoritative KB row")
	}
	refs := &types.KBSharedSurfaceRefs{
		SharedAgents:         []string{},
		AllScopeSharedAgents: []string{},
		EmbedChannels:        []string{},
		IMChannels:           []string{},
		Automations:          []string{},
	}

	// 1. Organization shares (kb_shares).
	if p.shares == nil {
		return nil, fmt.Errorf("%w: kb share repository", errKBVisibilityProbeUnconfigured)
	}
	shares, err := p.shares.ListByKnowledgeBase(ctx, kb.ID)
	if err != nil {
		return nil, fmt.Errorf("kb visibility: list kb shares: %w", err)
	}
	refs.OrgShares = len(shares)

	// 2. Shared agents: a shared agent whose explicit `selected` scope names
	// the KB is a conflict; an `all`-scope shared agent keeps working for its
	// other KBs but silently loses this one (non-blocking warning, §9.4).
	if p.agents == nil {
		return nil, fmt.Errorf("%w: custom agent repository", errKBVisibilityProbeUnconfigured)
	}
	if p.agentShares == nil {
		return nil, fmt.Errorf("%w: agent share repository", errKBVisibilityProbeUnconfigured)
	}
	agents, err := p.agents.ListAgentsByTenantID(ctx, kb.TenantID)
	if err != nil {
		return nil, fmt.Errorf("kb visibility: list agents: %w", err)
	}
	agentScopes := make(map[string]types.SharedAgentKBScope, len(agents))
	for _, agent := range agents {
		if agent == nil || agent.TenantID != kb.TenantID || isBuiltinAgent(agent) {
			continue
		}
		scope := types.NewSharedAgentKBScope(agent)
		if scope.IsEmpty() {
			continue
		}
		agentScopes[agent.ID] = scope
		shares, err := p.agentShares.ListByAgent(ctx, agent.ID)
		if err != nil {
			return nil, fmt.Errorf("kb visibility: list agent shares for %s: %w", agent.ID, err)
		}
		if len(shares) == 0 {
			continue
		}
		if scope.IsAll() {
			refs.AllScopeSharedAgents = append(refs.AllScopeSharedAgents, agent.ID)
			continue
		}
		if scope.Allows(kb.ID, kb.TenantID) {
			refs.SharedAgents = append(refs.SharedAgents, agent.ID)
		}
	}

	// 3. Enabled embed channels: the anonymous internet surface. A channel's
	// agent scope is what it can serve, so a selected scope naming the KB is an
	// explicit reference regardless of agent_shares (§7.1 invariant 1).
	if p.embeds == nil {
		return nil, fmt.Errorf("%w: embed channel repository", errKBVisibilityProbeUnconfigured)
	}
	embeds, err := p.embeds.ListByTenant(ctx, kb.TenantID)
	if err != nil {
		return nil, fmt.Errorf("kb visibility: list embed channels: %w", err)
	}
	for _, channel := range embeds {
		if channel == nil || !channel.Enabled {
			continue
		}
		if scope, ok := agentScopes[channel.AgentID]; ok && scope.Allows(kb.ID, kb.TenantID) {
			refs.EmbedChannels = append(refs.EmbedChannels, channel.ID)
		}
	}

	// 4. IM channels: either the channel's explicit ingestion KB
	// (im_channels.knowledge_base_id) or its enabled agent's selected scope.
	if p.db == nil {
		return nil, fmt.Errorf("%w: database handle", errKBVisibilityProbeUnconfigured)
	}
	var imRows []imChannelKBReference
	if err := p.db.WithContext(ctx).
		Table("im_channels").
		Select("id, agent_id, knowledge_base_id, enabled").
		Where("tenant_id = ? AND deleted_at IS NULL", kb.TenantID).
		Scan(&imRows).Error; err != nil {
		return nil, fmt.Errorf("kb visibility: list im channels: %w", err)
	}
	for _, row := range imRows {
		if row.KnowledgeBaseID == kb.ID {
			refs.IMChannels = append(refs.IMChannels, row.ID)
			continue
		}
		if !row.Enabled {
			continue
		}
		if scope, ok := agentScopes[row.AgentID]; ok && scope.Allows(kb.ID, kb.TenantID) {
			refs.IMChannels = append(refs.IMChannels, row.ID)
		}
	}

	// 5. Automations: the current automation schema has no knowledge-base
	// reference (types/automation.go), so this category can never fire today.
	// TODO(kb-acl): extend the automation run configuration with an explicit KB
	// reference and probe it here; until then the empty list is the truthful
	// answer rather than a placeholder conflict.
	return refs, nil
}
