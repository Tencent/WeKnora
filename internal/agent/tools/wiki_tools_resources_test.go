package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	sharedWikiKBA      = "11111111-1111-4111-8111-111111111111"
	sharedWikiKBB      = "22222222-2222-4222-8222-222222222222"
	sharedWikiImageA   = "resource://WkImAgEa00000000000001"
	sharedWikiImageB   = "resource://WkImAgEb00000000000002"
	sharedWikiImageMid = "resource://WkImAgEmId000000000003"
)

type multiKBWikiLookups struct {
	sharedKBs  map[string]bool
	kbTenants  map[string]uint64
	refTenants map[string]uint64
	boundByKB  map[string]map[string]bool
}

func (l multiKBWikiLookups) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return types.OrgRoleViewer, l.sharedKBs[kbID], nil
}

func (l multiKBWikiLookups) GetKnowledgeBasesByIDsOnly(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	kbs := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		if tenantID, ok := l.kbTenants[id]; ok {
			kbs = append(kbs, &types.KnowledgeBase{ID: id, TenantID: tenantID})
		}
	}
	return kbs, nil
}

func (l multiKBWikiLookups) IsReferencedByKnowledgeBase(
	_ context.Context, tenantID uint64, kbID, reference string,
) (bool, error) {
	if l.kbTenants[kbID] != tenantID {
		return false, nil
	}
	return l.boundByKB[kbID][reference], nil
}

func (l multiKBWikiLookups) ResolvePath(
	_ context.Context, reference string,
) (string, *types.StoredResource, error) {
	handle, ok := types.ParseResourcePath(reference)
	if !ok {
		return reference, nil, nil
	}
	tenantID := l.refTenants[reference]
	if tenantID == 0 {
		return "", nil, access.ErrNotFound
	}
	path := "local://2/wiki/" + handle + ".png"
	return path, &types.StoredResource{
		Handle:       handle,
		TenantID:     tenantID,
		PhysicalPath: path,
	}, nil
}

// Exercise wiki_read_page Execute -> SanitizeAgentStepsForStorage -> JSON
// persistence -> access.AuthorizeMessageFile, including multi-KB isolation
// and output-budget truncation/omission boundaries.
func TestWikiReadPageSharedImageEvidenceSurvivesPersistence(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleContributor,
	})
	svc := &fakeWikiPageService{
		pages: map[string]*types.WikiPage{
			wikiPageKey(sharedWikiKBA, "arch/overview"): {
				KnowledgeBaseID: sharedWikiKBA,
				Slug:            "arch/overview",
				Title:           "系统架构概览",
				PageType:        types.WikiPageTypeConcept,
				Summary:         "核心拓扑说明",
				Content:         "中文架构说明 ![核心拓扑](" + sharedWikiImageA + ")\n以及重复引用 ![图2](" + sharedWikiImageA + ")",
			},
			wikiPageKey(sharedWikiKBB, "arch/other"): {
				KnowledgeBaseID: sharedWikiKBB,
				Slug:            "arch/other",
				Title:           "另一个空间的页面",
				PageType:        types.WikiPageTypeConcept,
				Summary:         "另一张图",
				Content:         "外部页面 ![外图](" + sharedWikiImageB + ")",
			},
		},
	}

	tool := NewWikiReadPageTool(svc, nil, []WikiScope{
		{KnowledgeBaseID: sharedWikiKBA},
		{KnowledgeBaseID: sharedWikiKBB},
	}, nil)
	res, err := tool.Execute(ctx, json.RawMessage(`{"slugs":["arch/overview","arch/other"]}`))
	if err != nil || !res.Success {
		t.Fatalf("wiki_read_page failed: err=%v res=%+v", err, res)
	}

	steps := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{Name: ToolWikiReadPage, Result: res}},
	}})
	msg := &types.Message{
		ID:            "msg-wiki-1",
		Role:          "assistant",
		AgentID:       "builtin-smart-reasoning",
		AgentTenantID: 1,
		Content:       "![核心拓扑](" + sharedWikiImageA + ") ![外图](" + sharedWikiImageB + ")",
		AgentSteps:    steps,
	}

	lookups := multiKBWikiLookups{
		sharedKBs:  map[string]bool{sharedWikiKBA: true, sharedWikiKBB: false},
		kbTenants:  map[string]uint64{sharedWikiKBA: 2, sharedWikiKBB: 2},
		refTenants: map[string]uint64{sharedWikiImageA: 2, sharedWikiImageB: 2},
		boundByKB: map[string]map[string]bool{
			sharedWikiKBA: {sharedWikiImageA: true},
			sharedWikiKBB: {sharedWikiImageB: true},
		},
	}
	auth := access.MessageKBShareAuthorizer{
		ShareGuard: lookups, KBs: lookups, Bindings: lookups,
	}

	// Both before and after JSON reload, the shared KB's image must authorize
	// while the sibling unshared KB's image in the same batch must stay denied.
	for _, candidate := range []*types.Message{msg, roundTripImageEvidenceMessage(t, msg)} {
		if _, err := access.AuthorizeMessageFile(ctx, candidate, sharedWikiImageA, nil, lookups, auth); err != nil {
			t.Fatalf("shared wiki image must authorize: %v", err)
		}
		if _, err := access.AuthorizeMessageFile(
			ctx, candidate, sharedWikiImageB, nil, lookups, auth,
		); !errors.Is(err, access.ErrForbidden) {
			t.Fatalf("unshared sibling KB image must deny: %v", err)
		}
	}

	// Cross-KB attribution check: even if sharedWikiImageB were bound to
	// sharedWikiKBA in storage, wiki_read_page recorded it only under
	// sharedWikiKBB, so an unshared KBB still denies.
	crossBound := lookups
	crossBound.boundByKB = map[string]map[string]bool{
		sharedWikiKBA: {sharedWikiImageA: true, sharedWikiImageB: true},
		sharedWikiKBB: {sharedWikiImageB: true},
	}
	crossAuth := access.MessageKBShareAuthorizer{
		ShareGuard: crossBound, KBs: crossBound, Bindings: crossBound,
	}
	reloaded := roundTripImageEvidenceMessage(t, msg)
	if _, err := access.AuthorizeMessageFile(
		ctx, reloaded, sharedWikiImageB, nil, crossBound, crossAuth,
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("image from KB B must not inherit KB A share: %v", err)
	}

	// Revoking share or removing binding must fail closed.
	revoked := lookups
	revoked.sharedKBs = map[string]bool{}
	if _, err := access.AuthorizeMessageFile(
		ctx, reloaded, sharedWikiImageA, nil, revoked,
		access.MessageKBShareAuthorizer{ShareGuard: revoked, KBs: revoked, Bindings: revoked},
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("revoked wiki share must deny: %v", err)
	}
	unbound := lookups
	unbound.boundByKB = map[string]map[string]bool{}
	if _, err := access.AuthorizeMessageFile(
		ctx, reloaded, sharedWikiImageA, nil, unbound,
		access.MessageKBShareAuthorizer{ShareGuard: unbound, KBs: unbound, Bindings: unbound},
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("missing resource binding must deny: %v", err)
	}
}

func TestWikiReadPageBudgetExcludesOmittedAndTrimmedResources(t *testing.T) {
	ctx := WithOutputBudget(types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleContributor,
	}), 900)
	longPad := strings.Repeat("段落正文填充内容。", 60)
	svc := &fakeWikiPageService{
		pages: map[string]*types.WikiPage{
			wikiPageKey(sharedWikiKBA, "first"): {
				KnowledgeBaseID: sharedWikiKBA,
				Slug:            "first",
				Title:           "First",
				PageType:        types.WikiPageTypeConcept,
				Content: "头部图 ![](" + sharedWikiImageA + ")\n" +
					longPad + "\n中间被截断的图 ![](" + sharedWikiImageMid + ")\n" + longPad,
			},
			wikiPageKey(sharedWikiKBA, "second"): {
				KnowledgeBaseID: sharedWikiKBA,
				Slug:            "second",
				Title:           "Second",
				PageType:        types.WikiPageTypeConcept,
				Content:         "被整页省略的图 ![](" + sharedWikiImageB + ")\n" + longPad,
			},
		},
	}

	tool := NewWikiReadPageTool(svc, nil, []WikiScope{{KnowledgeBaseID: sharedWikiKBA}}, nil)
	res, err := tool.Execute(ctx, json.RawMessage(`{"slugs":["first","second"]}`))
	if err != nil || !res.Success {
		t.Fatalf("wiki_read_page failed: err=%v res=%+v", err, res)
	}
	if strings.Contains(res.Output, sharedWikiImageMid) {
		t.Fatalf("expected middle image to be truncated out of output")
	}
	if strings.Contains(res.Output, sharedWikiImageB) {
		t.Fatalf("expected second page image to be omitted from output")
	}

	steps := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{Name: ToolWikiReadPage, Result: res}},
	}})
	msg := roundTripImageEvidenceMessage(t, &types.Message{
		ID:            "msg-wiki-budget",
		Role:          "assistant",
		AgentID:       "builtin-smart-reasoning",
		AgentTenantID: 1,
		Content:       "![](" + sharedWikiImageA + ") ![](" + sharedWikiImageMid + ") ![](" + sharedWikiImageB + ")",
		AgentSteps:    steps,
	})
	lookups := multiKBWikiLookups{
		sharedKBs:  map[string]bool{sharedWikiKBA: true},
		kbTenants:  map[string]uint64{sharedWikiKBA: 2},
		refTenants: map[string]uint64{sharedWikiImageA: 2, sharedWikiImageMid: 2, sharedWikiImageB: 2},
		boundByKB: map[string]map[string]bool{
			sharedWikiKBA: {sharedWikiImageA: true, sharedWikiImageMid: true, sharedWikiImageB: true},
		},
	}
	auth := access.MessageKBShareAuthorizer{ShareGuard: lookups, KBs: lookups, Bindings: lookups}

	if _, err := access.AuthorizeMessageFile(ctx, msg, sharedWikiImageA, nil, lookups, auth); err != nil {
		t.Fatalf("visible head image must authorize: %v", err)
	}
	if _, err := access.AuthorizeMessageFile(
		ctx, msg, sharedWikiImageMid, nil, lookups, auth,
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("truncated-away middle image must deny: %v", err)
	}
	if _, err := access.AuthorizeMessageFile(
		ctx, msg, sharedWikiImageB, nil, lookups, auth,
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("omitted page image must deny: %v", err)
	}
}

func TestWikiSearchSharedImageEvidenceSurvivesPersistence(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleContributor,
	})
	farPadding := strings.Repeat("无关背景文本。", 200)
	svc := &fakeWikiPageService{
		searchResults: map[string][]*types.WikiPage{
			sharedWikiKBA: {{
				KnowledgeBaseID: sharedWikiKBA,
				Slug:            "net/topology",
				Title:           "网络拓扑",
				PageType:        types.WikiPageTypeConcept,
				Summary:         "概要见图 ![](" + sharedWikiImageA + ")",
				Content:         "关键词命中附近" + farPadding + "正文深处未展示图 ![](" + sharedWikiImageMid + ")",
			}},
		},
	}

	tool := NewWikiSearchTool(svc, nil, []WikiScope{{KnowledgeBaseID: sharedWikiKBA}}, nil)
	res, err := tool.Execute(ctx, json.RawMessage(`{"query":"关键词"}`))
	if err != nil || !res.Success {
		t.Fatalf("wiki_search failed: err=%v res=%+v", err, res)
	}
	if strings.Contains(res.Output, sharedWikiImageMid) {
		t.Fatalf("expected unshown body image to remain outside search snippet")
	}

	steps := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{Name: ToolWikiSearch, Result: res}},
	}})
	msg := roundTripImageEvidenceMessage(t, &types.Message{
		ID:            "msg-wiki-search",
		Role:          "assistant",
		AgentID:       "builtin-smart-reasoning",
		AgentTenantID: 1,
		Content:       "![](" + sharedWikiImageA + ") ![](" + sharedWikiImageMid + ")",
		AgentSteps:    steps,
	})
	lookups := multiKBWikiLookups{
		sharedKBs:  map[string]bool{sharedWikiKBA: true},
		kbTenants:  map[string]uint64{sharedWikiKBA: 2},
		refTenants: map[string]uint64{sharedWikiImageA: 2, sharedWikiImageMid: 2},
		boundByKB: map[string]map[string]bool{
			sharedWikiKBA: {sharedWikiImageA: true, sharedWikiImageMid: true},
		},
	}
	auth := access.MessageKBShareAuthorizer{ShareGuard: lookups, KBs: lookups, Bindings: lookups}

	if _, err := access.AuthorizeMessageFile(ctx, msg, sharedWikiImageA, nil, lookups, auth); err != nil {
		t.Fatalf("summary image returned by wiki_search must authorize: %v", err)
	}
	if _, err := access.AuthorizeMessageFile(
		ctx, msg, sharedWikiImageMid, nil, lookups, auth,
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("unshown body image outside snippet must deny: %v", err)
	}
}

func TestWikiSearchRegistryTruncationExcludesDiscardedMiddleHitEvidence(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleContributor,
	})
	const middleKB = "33333333-3333-4333-8333-333333333333"
	filler := strings.Repeat("共享知识库架构说明内容。", 60)
	svc := &fakeWikiPageService{
		searchResults: map[string][]*types.WikiPage{
			sharedWikiKBA: {{
				KnowledgeBaseID: sharedWikiKBA,
				Slug:            "hit/head",
				Title:           "头部命中",
				PageType:        types.WikiPageTypeConcept,
				Summary:         "首图 ![](" + sharedWikiImageA + ") " + filler,
				Content:         "关键词头部命中",
			}},
			middleKB: {{
				KnowledgeBaseID: middleKB,
				Slug:            "hit/middle",
				Title:           "中间被截断命中",
				PageType:        types.WikiPageTypeConcept,
				Summary:         filler + " 中间图 ![](" + sharedWikiImageMid + ") " + filler,
				Content:         "关键词中间命中",
			}},
			sharedWikiKBB: {{
				KnowledgeBaseID: sharedWikiKBB,
				Slug:            "hit/tail",
				Title:           "尾部命中",
				PageType:        types.WikiPageTypeConcept,
				Summary:         filler + " 尾图 ![](" + sharedWikiImageB + ")",
				Content:         "关键词尾部命中",
			}},
		},
	}

	reg := NewToolRegistry()
	reg.SetMaxToolOutputSize(700)
	reg.RegisterTool(NewWikiSearchTool(svc, nil, []WikiScope{
		{KnowledgeBaseID: sharedWikiKBA},
		{KnowledgeBaseID: middleKB},
		{KnowledgeBaseID: sharedWikiKBB},
	}, nil))

	res, err := reg.ExecuteTool(ctx, ToolWikiSearch, json.RawMessage(`{"query":"关键词"}`))
	if err != nil || !res.Success {
		t.Fatalf("registry ExecuteTool(wiki_search) failed: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, sharedWikiImageA) {
		t.Fatalf("expected head hit image to remain in truncated output, got:\n%s", res.Output)
	}
	if strings.Contains(res.Output, sharedWikiImageMid) {
		t.Fatalf("expected middle hit image to be removed by truncation, got:\n%s", res.Output)
	}

	steps := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{Name: ToolWikiSearch, Result: res}},
	}})
	msg := roundTripImageEvidenceMessage(t, &types.Message{
		ID:            "msg-wiki-search-trunc",
		Role:          "assistant",
		AgentID:       "builtin-smart-reasoning",
		AgentTenantID: 1,
		Content:       "![](" + sharedWikiImageA + ") ![](" + sharedWikiImageMid + ") ![](" + sharedWikiImageB + ")",
		AgentSteps:    steps,
	})
	lookups := multiKBWikiLookups{
		sharedKBs: map[string]bool{sharedWikiKBA: true, middleKB: true, sharedWikiKBB: true},
		kbTenants: map[string]uint64{sharedWikiKBA: 2, middleKB: 2, sharedWikiKBB: 2},
		refTenants: map[string]uint64{
			sharedWikiImageA: 2, sharedWikiImageMid: 2, sharedWikiImageB: 2,
		},
		boundByKB: map[string]map[string]bool{
			sharedWikiKBA: {sharedWikiImageA: true},
			middleKB:      {sharedWikiImageMid: true},
			sharedWikiKBB: {sharedWikiImageB: true},
		},
	}
	auth := access.MessageKBShareAuthorizer{ShareGuard: lookups, KBs: lookups, Bindings: lookups}

	if _, err := access.AuthorizeMessageFile(ctx, msg, sharedWikiImageA, nil, lookups, auth); err != nil {
		t.Fatalf("surviving head hit image must authorize: %v", err)
	}
	if _, err := access.AuthorizeMessageFile(
		ctx, msg, sharedWikiImageMid, nil, lookups, auth,
	); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("discarded middle hit image must deny: %v", err)
	}
}
