package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func TestApplyRetrievalModeToChatManage(t *testing.T) {
	cm := &types.ChatManage{}
	applyRetrievalModeToChatManage(cm, types.RetrievalModeVector)
	if !cm.DisableKeywordsMatch || cm.DisableVectorMatch {
		t.Fatalf("vector: keywords=%v vector=%v, want keywords disabled only",
			cm.DisableKeywordsMatch, cm.DisableVectorMatch)
	}

	cm = &types.ChatManage{}
	applyRetrievalModeToChatManage(cm, types.RetrievalModeKeyword)
	if cm.DisableKeywordsMatch || !cm.DisableVectorMatch {
		t.Fatalf("keyword: keywords=%v vector=%v, want vector disabled only",
			cm.DisableKeywordsMatch, cm.DisableVectorMatch)
	}

	for _, mode := range []types.RetrievalMode{"", types.RetrievalModeHybrid, types.RetrievalModeMultimodal} {
		cm = &types.ChatManage{}
		applyRetrievalModeToChatManage(cm, mode)
		if cm.DisableKeywordsMatch || cm.DisableVectorMatch {
			t.Fatalf("mode %q must keep both recall paths on", mode)
		}
	}
}

type multimodalKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *multimodalKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return s.kbs[id], nil
}

type multimodalKnowledgeService struct {
	interfaces.KnowledgeService
	matched   []*types.Knowledge
	mentioned []*types.Knowledge
	gotScopes []types.KnowledgeSearchScope
	gotTypes  []string
}

func (s *multimodalKnowledgeService) GetKnowledgeBatchWithSharedAccess(
	_ context.Context, _ uint64, ids []string,
) ([]*types.Knowledge, error) {
	byID := make(map[string]*types.Knowledge, len(s.mentioned))
	for _, k := range s.mentioned {
		byID[k.ID] = k
	}
	out := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		if k, ok := byID[id]; ok {
			out = append(out, k)
		}
	}
	return out, nil
}

func (s *multimodalKnowledgeService) SearchKnowledgeForScopes(
	_ context.Context, scopes []types.KnowledgeSearchScope, _ string, _, _ int, fileTypes []string,
) ([]*types.Knowledge, bool, int64, error) {
	s.gotScopes = scopes
	s.gotTypes = fileTypes
	return s.matched, false, int64(len(s.matched)), nil
}

func newMultimodalTestService(knowledge []*types.Knowledge) (*sessionService, *multimodalKnowledgeService) {
	ks := &multimodalKnowledgeService{matched: knowledge}
	return &sessionService{
		knowledgeBaseService: &multimodalKBService{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 42},
		}},
		knowledgeService: ks,
	}, ks
}

func TestRestrictToMultimodalKnowledgeAllMatched(t *testing.T) {
	svc, ks := newMultimodalTestService([]*types.Knowledge{{ID: "img-1"}, {ID: "audio-1"}})
	ids, err := svc.restrictToMultimodalKnowledge(context.Background(), []string{"kb-1"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v, want 2 entries", ids)
	}
	if len(ks.gotScopes) != 1 || ks.gotScopes[0].TenantID != 42 || ks.gotScopes[0].KBID != "kb-1" {
		t.Fatalf("scopes = %+v", ks.gotScopes)
	}
	if len(ks.gotTypes) != len(multimodalRetrievalFileTypes) {
		t.Fatalf("file types = %v", ks.gotTypes)
	}
}

func TestRestrictToMultimodalKnowledgeIntersectsExplicitIDs(t *testing.T) {
	svc, _ := newMultimodalTestService([]*types.Knowledge{{ID: "img-1"}, {ID: "audio-1"}})
	ids, err := svc.restrictToMultimodalKnowledge(context.Background(), []string{"kb-1"}, []string{"img-1", "doc-9"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ids) != 1 || ids[0] != "img-1" {
		t.Fatalf("ids = %v, want [img-1]", ids)
	}
}

func TestRestrictToMultimodalKnowledgeFileOnlyMention(t *testing.T) {
	svc, ks := newMultimodalTestService([]*types.Knowledge{{ID: "img-1"}})
	ks.mentioned = []*types.Knowledge{{ID: "img-1", TenantID: 42, KnowledgeBaseID: "kb-9"}}
	ids, err := svc.restrictToMultimodalKnowledge(context.Background(), nil, []string{"img-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ids) != 1 || ids[0] != "img-1" {
		t.Fatalf("ids = %v, want [img-1]", ids)
	}
	if len(ks.gotScopes) != 1 || ks.gotScopes[0].KBID != "kb-9" {
		t.Fatalf("scopes = %+v, want kb-9 from the mentioned file", ks.gotScopes)
	}
}

func TestRestrictToMultimodalKnowledgeEmptyIsBadRequest(t *testing.T) {
	svc, _ := newMultimodalTestService(nil)
	_, err := svc.restrictToMultimodalKnowledge(context.Background(), []string{"kb-1"}, nil)
	if err == nil {
		t.Fatal("expected error when nothing matches")
	}
	// Explicit IDs that match nothing in the multimodal set error too.
	svc, _ = newMultimodalTestService([]*types.Knowledge{{ID: "img-1"}})
	_, err = svc.restrictToMultimodalKnowledge(context.Background(), []string{"kb-1"}, []string{"doc-9"})
	if err == nil {
		t.Fatal("expected error when explicit IDs match nothing")
	}
}
