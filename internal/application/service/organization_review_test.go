package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestReviewJoinRequestUsesReviewerRole(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		current, assigned, want types.OrgMemberRole
		approve                 bool
		wantErr                 error
	}{
		{"join without assignment", "", "", types.OrgRoleViewer, true, nil},
		{"explicit editor", "", types.OrgRoleEditor, types.OrgRoleEditor, true, nil},
		{"upgrade needs explicit role", types.OrgRoleViewer, "", types.OrgRoleViewer, true, ErrInvalidRole},
		{
			"upgrade cannot demote",
			types.OrgRoleAdmin, types.OrgRoleEditor, types.OrgRoleAdmin, true, ErrCannotUpgradeToSameRole,
		},
		{
			"upgrade cannot repeat",
			types.OrgRoleEditor, types.OrgRoleEditor, types.OrgRoleEditor, true, ErrCannotUpgradeToSameRole,
		},
		{"explicit promotion", types.OrgRoleViewer, types.OrgRoleEditor, types.OrgRoleEditor, true, nil},
		{"promote editor", types.OrgRoleEditor, types.OrgRoleAdmin, types.OrgRoleAdmin, true, nil},
		{"reject needs no role", types.OrgRoleViewer, "", types.OrgRoleViewer, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
			require.NoError(t, err)
			require.NoError(t, db.AutoMigrate(
				&types.Organization{}, &types.OrganizationTenantMember{}, &types.OrganizationJoinRequest{},
			))
			repo := repository.NewOrganizationRepository(db)
			require.NoError(t, repo.Create(ctx, &types.Organization{ID: "org", OwnerTenantID: 1}))
			req := &types.OrganizationJoinRequest{
				ID:             "request",
				OrganizationID: "org",
				TenantID:       2,
				RequestType:    types.JoinRequestTypeJoin,
				RequestedRole:  types.OrgRoleAdmin,
				Status:         types.JoinRequestStatusPending,
			}
			if tc.current != "" {
				req.RequestType = types.JoinRequestTypeUpgrade
				req.PrevRole = types.OrgRoleViewer
				require.NoError(t, repo.AddTenantMember(ctx, &types.OrganizationTenantMember{
					ID: "member", OrganizationID: "org", TenantID: 2, Role: tc.current,
				}, 0))
			}
			require.NoError(t, repo.CreateJoinRequest(ctx, req))
			var assigned *types.OrgMemberRole
			if tc.assigned != "" {
				assigned = &tc.assigned
			}
			s := NewOrganizationService(repo, nil, nil, nil)
			err = s.ReviewJoinRequest(ctx, "org", "request", tc.approve, "admin", 1, "", assigned)
			require.ErrorIs(t, err, tc.wantErr)
			member, err := repo.GetTenantMember(ctx, "org", 2)
			require.NoError(t, err)
			require.Equal(t, tc.want, member.Role)
			got, err := repo.GetJoinRequestByID(ctx, "request")
			require.NoError(t, err)
			status := types.JoinRequestStatusApproved
			if tc.wantErr != nil {
				status = types.JoinRequestStatusPending
			} else if !tc.approve {
				status = types.JoinRequestStatusRejected
			}
			require.Equal(t, status, got.Status)
		})
	}
}
