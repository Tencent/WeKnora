package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestResolveKnowledgeBasesFiltersImplicitAgentDefaultsForRestrictedAPIKey(t *testing.T) {
	ctx := types.WithTenantAPIKeyScope(context.Background(), types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
	})
	svc := &sessionService{}

	kbIDs, knowledgeIDs, err := svc.resolveKnowledgeBases(ctx, &types.QARequest{
		Session: &types.Session{TenantID: 10000},
		CustomAgent: &types.CustomAgent{
			TenantID: 10000,
			Config: types.CustomAgentConfig{
				KBSelectionMode: "selected",
				KnowledgeBases:  []string{"kb-allowed", "kb-blocked"},
			},
		},
	})
	if err != nil {
		t.Fatalf("resolveKnowledgeBases returned error: %v", err)
	}
	if len(kbIDs) != 1 || kbIDs[0] != "kb-allowed" {
		t.Fatalf("kbIDs = %#v, want only kb-allowed", kbIDs)
	}
	if len(knowledgeIDs) != 0 {
		t.Fatalf("knowledgeIDs = %#v, want empty", knowledgeIDs)
	}
}

func TestResolveKnowledgeBasesRejectsExplicitOutOfScopeKBForRestrictedAPIKey(t *testing.T) {
	ctx := types.WithTenantAPIKeyScope(context.Background(), types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
	})
	svc := &sessionService{}

	_, _, err := svc.resolveKnowledgeBases(ctx, &types.QARequest{
		Session:          &types.Session{TenantID: 10000},
		KnowledgeBaseIDs: []string{"kb-blocked"},
		CustomAgent: &types.CustomAgent{
			TenantID: 10000,
			Config: types.CustomAgentConfig{
				KBSelectionMode: "selected",
				KnowledgeBases:  []string{"kb-allowed", "kb-blocked"},
			},
		},
	})
	if err == nil {
		t.Fatal("expected forbidden for explicit out-of-scope knowledge_base_ids")
	}
}

func TestResolveKnowledgeBasesUsesOnlyChannelDefaultsForEmbed(t *testing.T) {
	ctx := types.WithPrincipalAuthSource(context.Background(), types.AuthSourceEmbed)
	svc := &sessionService{}
	session := &types.Session{TenantID: 7}
	agent := &types.CustomAgent{TenantID: 7, Config: types.CustomAgentConfig{
		KBSelectionMode: "selected", KnowledgeBases: []string{"channel"},
	}}
	for _, req := range []*types.QARequest{
		{KnowledgeBaseIDs: []string{"other"}},
		{KnowledgeIDs: []string{"doc"}},
		{TagScopes: []types.TagScope{{}}},
	} {
		req.CustomAgent, req.Session = agent, session
		if _, _, err := svc.resolveKnowledgeBases(ctx, req); err == nil {
			t.Fatal("embed accepted visitor-selected targets")
		}
	}

	kbs, _, err := svc.resolveKnowledgeBases(ctx, &types.QARequest{CustomAgent: agent, Session: session})
	if err != nil || len(kbs) != 1 || kbs[0] != "channel" {
		t.Fatalf("unexpected channel defaults %v, err: %v", kbs, err)
	}
}
