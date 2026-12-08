package handler

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type memberCopyShares struct {
	interfaces.KBShareService
	permissions map[string]types.OrgMemberRole
}

func (s memberCopyShares) CheckMemberKB(_ context.Context, id string, _ types.Caller) (types.OrgMemberRole, bool, error) {
	permission, scoped := s.permissions[id]
	return permission, scoped, nil
}

func TestCopyAdmissionRequiresMemberOwnerOnBothSides(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		permission map[string]types.OrgMemberRole
		status     int
	}{
		{"source viewer", `{"source_id":"source"}`, map[string]types.OrgMemberRole{"source": types.OrgRoleViewer}, http.StatusForbidden},
		{"target editor", `{"source_id":"source","target_id":"target"}`, map[string]types.OrgMemberRole{"target": types.OrgRoleEditor}, http.StatusForbidden},
		{"missing permission", `{"source_id":"source"}`, map[string]types.OrgMemberRole{"source": ""}, http.StatusForbidden},
		{"owner of both", `{"source_id":"source","target_id":"target"}`, map[string]types.OrgMemberRole{"source": types.OrgRoleAdmin, "target": types.OrgRoleAdmin}, http.StatusOK},
		{"legacy source and target", `{"source_id":"source","target_id":"target"}`, nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enforce := false
			queue := &documentDeleteEnqueuer{}
			h := &KnowledgeBaseHandler{
				cfg: &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}},
				service: &stubKBService{get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
					permission, scoped := tc.permission[id]
					owner := "other-user"
					if permission == types.OrgRoleAdmin {
						owner = "user"
					}
					return &types.KnowledgeBase{ID: id, TenantID: 7, CreatorID: owner, MemberSharingEnabled: scoped}, nil
				}},
				kbShareService:   memberCopyShares{permissions: tc.permission},
				knowledgeService: &transferHandlerKnowledge{},
				asynqClient:      queue,
			}
			r := transferHandlerRouter(nil)
			r.POST("/transfer", h.CopyKnowledgeBase)
			w := transferRequest(r, tc.body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.status == http.StatusOK, queue.task != nil)
		})
	}
}

type organizationCountKBShares struct{ interfaces.KBShareService }

func (organizationCountKBShares) ListSharedKnowledgeBaseIDsByOrganizations(
	context.Context, []string, uint64,
) (map[string][]string, error) {
	return map[string][]string{"org": {"direct"}}, nil
}

type organizationCountAgentShares struct {
	interfaces.AgentShareService
	items map[string][]*types.OrganizationSharedAgentItem
}

func (organizationCountAgentShares) CountByOrganizations(context.Context, []string) (map[string]int64, error) {
	return map[string]int64{"org": 3}, nil
}

func (s organizationCountAgentShares) ListSharedAgentsInOrganizations(
	context.Context, []string, uint64, types.TenantRole,
) (map[string][]*types.OrganizationSharedAgentItem, error) {
	return s.items, nil
}

type organizationCountKBs struct {
	interfaces.KnowledgeBaseService
	rows []*types.KnowledgeBase
	err  error
}

func (s *organizationCountKBs) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return s.rows, s.err
}

func (s *organizationCountKBs) ListKnowledgeBasesByTenantID(context.Context, uint64) ([]*types.KnowledgeBase, error) {
	return s.rows[:3], nil
}

func TestOrganizationSidebarCountsOnlyLegacyAgentLibraries(t *testing.T) {
	kbs := &organizationCountKBs{rows: []*types.KnowledgeBase{
		{ID: "direct", TenantID: 2},
		{ID: "legacy", TenantID: 2},
		{ID: "private", TenantID: 2, MemberSharingEnabled: true},
		{ID: "wrong-tenant", TenantID: 3},
	}}
	agent := func(mode string, ids ...string) *types.OrganizationSharedAgentItem {
		return &types.OrganizationSharedAgentItem{SharedAgentInfo: types.SharedAgentInfo{
			Agent: &types.CustomAgent{
				TenantID: 2,
				Config:   types.CustomAgentConfig{KBSelectionMode: mode, KnowledgeBases: ids},
			},
		}}
	}
	shares := organizationCountAgentShares{items: map[string][]*types.OrganizationSharedAgentItem{"org": {
		agent("selected", "direct", "legacy", "private", "wrong-tenant", "missing"),
		agent("", "private"),
	}}}
	h := &OrganizationHandler{shareService: organizationCountKBShares{}, agentShareService: shares, kbService: kbs}
	orgs := []*types.Organization{{ID: "org"}}
	result := h.buildResourceCountsByOrg(context.Background(), orgs, "user", 1)
	require.NotNil(t, result)
	require.Equal(t, 2, result.KnowledgeBases.ByOrganization["org"])

	shares.items["org"] = append(shares.items["org"], agent("all"))
	result = h.buildResourceCountsByOrg(context.Background(), orgs, "user", 1)
	require.NotNil(t, result)
	require.Equal(t, 2, result.KnowledgeBases.ByOrganization["org"])

	kbs.err = errors.New("KB lookup unavailable")
	require.Nil(t, h.buildResourceCountsByOrg(context.Background(), orgs, "user", 1))
}
