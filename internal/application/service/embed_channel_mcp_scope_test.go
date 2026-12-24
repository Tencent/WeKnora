package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestEmbedMCPServiceAllowedFollowsAgentSelection(t *testing.T) {
	const tenant = uint64(5)
	cases := []struct {
		name    string
		agent   *types.CustomAgent
		service string
		want    bool
	}{
		{
			name: "all mode allows any service",
			agent: &types.CustomAgent{
				ID: "agent-1", TenantID: tenant,
				Config: types.CustomAgentConfig{MCPSelectionMode: "all"},
			},
			service: "mcp-any",
			want:    true,
		},
		{
			name: "selected mode allows a chosen service",
			agent: &types.CustomAgent{
				ID: "agent-1", TenantID: tenant,
				Config: types.CustomAgentConfig{
					MCPSelectionMode: "selected",
					MCPServices:      []string{"mcp-1", "mcp-2"},
				},
			},
			service: "mcp-2",
			want:    true,
		},
		{
			name: "selected mode denies another agent's service",
			agent: &types.CustomAgent{
				ID: "agent-1", TenantID: tenant,
				Config: types.CustomAgentConfig{
					MCPSelectionMode: "selected",
					MCPServices:      []string{"mcp-1"},
				},
			},
			service: "mcp-foreign",
			want:    false,
		},
		{
			name: "none mode denies everything",
			agent: &types.CustomAgent{
				ID: "agent-1", TenantID: tenant,
				Config: types.CustomAgentConfig{MCPSelectionMode: "none"},
			},
			service: "mcp-1",
			want:    false,
		},
		{
			name: "unset mode is none",
			agent: &types.CustomAgent{
				ID: "agent-1", TenantID: tenant,
			},
			service: "mcp-1",
			want:    false,
		},
		{
			name: "agent from another workspace never authorizes",
			agent: &types.CustomAgent{
				ID: "agent-1", TenantID: 99,
				Config: types.CustomAgentConfig{MCPSelectionMode: "all"},
			},
			service: "mcp-1",
			want:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &embedChannelService{agentService: &stubAgentForEmbed{agent: tc.agent}}
			ch := &types.EmbedChannel{ID: "ch-1", TenantID: tenant, AgentID: "agent-1"}
			got, err := svc.EmbedMCPServiceAllowed(context.Background(), ch, tc.service)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("EmbedMCPServiceAllowed(%q) = %v, want %v", tc.service, got, tc.want)
			}
		})
	}
}

func TestEmbedMCPServiceAllowedEmptyInput(t *testing.T) {
	svc := &embedChannelService{agentService: &stubAgentForEmbed{
		agent: &types.CustomAgent{ID: "agent-1", TenantID: 5, Config: types.CustomAgentConfig{MCPSelectionMode: "all"}},
	}}
	channel := &types.EmbedChannel{ID: "ch", TenantID: 5, AgentID: "agent-1"}
	allowed, err := svc.EmbedMCPServiceAllowed(context.Background(), channel, "  ")
	if err != nil || allowed {
		t.Fatalf("blank service id must be denied, got allowed=%v err=%v", allowed, err)
	}
	allowed, err = svc.EmbedMCPServiceAllowed(context.Background(), nil, "mcp-1")
	if err != nil || allowed {
		t.Fatalf("nil channel must be denied, got allowed=%v err=%v", allowed, err)
	}
}

func TestEmbedMCPServiceAllowedPropagatesLookupError(t *testing.T) {
	boom := errors.New("agent store unavailable")
	svc := &embedChannelService{agentService: &stubAgentForEmbed{err: boom}}
	_, err := svc.EmbedMCPServiceAllowed(context.Background(),
		&types.EmbedChannel{ID: "ch", TenantID: 5, AgentID: "agent-1"}, "mcp-1")
	if !errors.Is(err, boom) {
		t.Fatalf("want %v, got %v", boom, err)
	}
}
