package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRerankAutoDefaultsContract(t *testing.T) {
	active := func(id string) *types.Model {
		return &types.Model{ID: id, Type: types.ModelTypeRerank, Status: types.ModelStatusActive}
	}
	deployment := active("deployment")
	deployment.IsDefault = true
	workspace := active("workspace")
	workspace.DefaultFor = []string{string(types.ModelTypeRerank)}
	inactive := &types.Model{
		ID: "inactive", Type: types.ModelTypeRerank, Status: types.ModelStatusDownloading, IsDefault: true,
		DefaultFor: []string{string(types.ModelTypeRerank)},
	}
	wrongType := &types.Model{
		ID: "chat", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, IsDefault: true,
		DefaultFor: []string{string(types.ModelTypeRerank)},
	}
	otherPurpose := active("other-purpose")
	otherPurpose.DefaultFor = []string{string(types.ModelTypeEmbedding)}
	for _, tc := range []struct {
		name   string
		models []*types.Model
		want   string
	}{
		{"workspace_purpose", []*types.Model{active("first"), deployment, workspace}, "workspace"},
		{"deployment_default", []*types.Model{active("first"), deployment}, "deployment"},
		{"inactive_default", []*types.Model{inactive, active("usable")}, "usable"},
		{"inactive_purpose", []*types.Model{inactive, workspace}, "workspace"},
		{"no_active", []*types.Model{nil, wrongType, inactive}, ""},
		{"first_active", []*types.Model{active("first"), active("second")}, "first"},
		{"wrong_type", []*types.Model{nil, wrongType, active("usable")}, "usable"},
		{"other_purpose", []*types.Model{active("first"), otherPurpose}, "first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubModelService{availableModels: tc.models}
			id, source, err := resolveRerankModelID(t.Context(), svc, "", nil)
			require.NoError(t, err)
			require.Equal(t, tc.want, id)
			if tc.want == "" {
				require.Empty(t, source)
			} else {
				require.Equal(t, types.RerankModelSourceAuto, source)
			}
		})
	}
}

// Exercise actual enterprise/workspace projection through ListModels, rather
// than assuming the HTTP caller is handed correctly preselected rows.
func TestRerankActualPolicyProjectionContract(t *testing.T) {
	for _, name := range []string{"enterprise", "workspace", "stale_workspace"} {
		t.Run(name, func(t *testing.T) {
			first := &types.Model{
				ID: "first", TenantID: 7, Type: types.ModelTypeRerank, Status: types.ModelStatusActive,
			}
			system := activeBuiltin("enterprise", types.ModelTypeRerank)
			own := &types.Model{
				ID: "workspace", TenantID: 7, Type: types.ModelTypeRerank, Status: types.ModelStatusActive,
			}
			policy, settings, repository := newPolicyTestService(first, system, own)
			settings.values[settingDefaultRerank] = system.ID
			repo := &workspacePolicyModels{repository}
			policy.models = repo
			tenant := &types.Tenant{ID: 7}
			want := system.ID
			if name != "enterprise" {
				tenant.DefaultSettings = &types.DefaultSettings{RerankModelID: own.ID}
				if name == "workspace" {
					want = own.ID
				} else {
					own.Status = types.ModelStatusDownloading
				}
			}
			policy.tenants = &workspacePolicyTenants{tenant: tenant}
			svc := &modelService{repo: repo, modelPolicy: policy}
			id, source, err := resolveRerankModelID(workspacePolicyContext(7), svc, "", nil)
			require.NoError(t, err)
			require.Equal(t, want, id)
			require.Equal(t, types.RerankModelSourceAuto, source)
			for _, row := range repository.listed {
				require.Empty(t, row.DefaultFor, "projection and selection must not mutate repository rows")
				require.False(t, row.IsDefault)
			}
		})
	}
}
