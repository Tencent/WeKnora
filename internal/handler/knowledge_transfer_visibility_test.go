package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// transferVisibilityMembers is the minimal KBMemberLookup needed by the shared
// ResolveKB path: the caller is a viewer member of the members-only source KB.
type transferVisibilityMembers struct {
	sourceKB string
	member   string
}

func (m *transferVisibilityMembers) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	return &types.KBAccessRecord{ID: kbID, TenantID: 7, Visibility: types.KBVisibilityTenant}, nil
}

func (m *transferVisibilityMembers) MemberRole(_ context.Context, kbID, userID string) (types.OrgMemberRole, error) {
	if kbID == m.sourceKB && userID == m.member {
		return types.OrgRoleViewer, nil
	}
	return "", nil
}

func (m *transferVisibilityMembers) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}

// transferVisibilityKBs answers with fully authoritative rows so both the
// resolver and the transfer visibility check see the persisted visibility.
type transferVisibilityKBs struct {
	interfaces.KnowledgeBaseService
	rows map[string]*types.KnowledgeBase
}

func (s *transferVisibilityKBs) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	row, ok := s.rows[id]
	if !ok {
		return nil, nil
	}
	return row, nil
}

func transferVisibilityRow(id string, visibility types.KBVisibility, creator string) *types.KnowledgeBase {
	return &types.KnowledgeBase{
		ID: id, TenantID: 7, CreatorID: creator, Visibility: visibility, ACLLoaded: true,
	}
}

func TestCopyMembersOnlyKBToNewDestinationIsAdmitted(t *testing.T) {
	q := &documentDeleteEnqueuer{}
	// The caller is a viewer member of the restricted source — copying to a NEW
	// KB only needs reader access; the copy inherits members + snapshot.
	h := &KnowledgeBaseHandler{
		cfg: transferHandlerConfig(),
		service: &transferVisibilityKBs{rows: map[string]*types.KnowledgeBase{
			"source": transferVisibilityRow("source", types.KBVisibilityMembers, "creator"),
		}},
		knowledgeService: &transferHandlerKnowledge{},
		asynqClient:      q,
		kbMemberService:  &transferVisibilityMembers{sourceKB: "source", member: "user"},
	}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.CopyKnowledgeBase)
	w := transferRequest(r, `{"source_id":"source"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, q.task)
	var payload types.KBClonePayload
	require.NoError(t, json.Unmarshal(q.task.Payload(), &payload))
	require.True(t, payload.CreateTarget)
	require.Equal(t, "user", payload.CreatorID)
}

func TestCopyMembersOnlyKBToExistingTenantDestinationIsRejected(t *testing.T) {
	q := &documentDeleteEnqueuer{}
	h := &KnowledgeBaseHandler{
		cfg: transferHandlerConfig(),
		service: &transferVisibilityKBs{rows: map[string]*types.KnowledgeBase{
			// The caller is the destination creator (so the destination editor
			// check passes) but only a viewer member of the restricted source.
			"source": transferVisibilityRow("source", types.KBVisibilityMembers, "someone-else"),
			"target": transferVisibilityRow("target", types.KBVisibilityTenant, "user"),
		}},
		knowledgeService: &transferHandlerKnowledge{},
		asynqClient:      q,
		kbMemberService:  &transferVisibilityMembers{sourceKB: "source", member: "user"},
	}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.CopyKnowledgeBase)
	w := transferRequest(r, `{"source_id":"source","target_id":"target"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "kb_transfer_visibility_mismatch")
	require.Nil(t, q.task)
}

func TestCopyMembersOnlyKBToExistingDestinationRequiresSourceOwner(t *testing.T) {
	q := &documentDeleteEnqueuer{}
	h := &KnowledgeBaseHandler{
		cfg: transferHandlerConfig(),
		service: &transferVisibilityKBs{rows: map[string]*types.KnowledgeBase{
			"source": transferVisibilityRow("source", types.KBVisibilityMembers, "someone-else"),
			"target": transferVisibilityRow("target", types.KBVisibilityMembers, "user"),
		}},
		knowledgeService: &transferHandlerKnowledge{},
		asynqClient:      q,
		kbMemberService:  &transferVisibilityMembers{sourceKB: "source", member: "user"},
	}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.CopyKnowledgeBase)
	w := transferRequest(r, `{"source_id":"source","target_id":"target"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "kb_copy_requires_owner")
	require.Nil(t, q.task)
}

func TestCopyMembersOnlyKBToExistingDestinationByCreatorIsAdmitted(t *testing.T) {
	q := &documentDeleteEnqueuer{}
	h := &KnowledgeBaseHandler{
		cfg: transferHandlerConfig(),
		service: &transferVisibilityKBs{rows: map[string]*types.KnowledgeBase{
			"source": transferVisibilityRow("source", types.KBVisibilityMembers, "user"),
			"target": transferVisibilityRow("target", types.KBVisibilityMembers, "user"),
		}},
		knowledgeService: &transferHandlerKnowledge{},
		asynqClient:      q,
		kbMemberService:  &transferVisibilityMembers{},
	}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.CopyKnowledgeBase)
	w := transferRequest(r, `{"source_id":"source","target_id":"target"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, q.task)
}

func TestMoveMembersOnlyKBToTenantDestinationIsRejected(t *testing.T) {
	for _, targetVisibility := range []types.KBVisibility{
		types.KBVisibilityTenant,
		types.KBVisibilityMembers,
	} {
		t.Run(string(targetVisibility), func(t *testing.T) {
			q := &documentDeleteEnqueuer{}
			h := &KnowledgeHandler{
				cfg: transferHandlerConfig(),
				kbService: &transferVisibilityKBs{rows: map[string]*types.KnowledgeBase{
					"source": transferVisibilityRow("source", types.KBVisibilityMembers, "user"),
					"target": transferVisibilityRow("target", targetVisibility, "user"),
				}},
				kgService:       &transferHandlerKnowledge{},
				asynqClient:     q,
				kbMemberService: &transferVisibilityMembers{},
			}
			r := transferHandlerRouter(nil)
			r.POST("/transfer", h.MoveKnowledge)
			w := transferRequest(
				r,
				`{"source_kb_id":"source","target_kb_id":"target","knowledge_ids":["doc"],"mode":"reuse_vectors"}`,
			)
			if targetVisibility == types.KBVisibilityTenant {
				require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "kb_transfer_visibility_mismatch",
					"members→tenant move must be rejected with the stable reason")
				require.Nil(t, q.task)
				return
			}
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NotNil(t, q.task)
		})
	}
}
