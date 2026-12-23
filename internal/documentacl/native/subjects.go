package native

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// SubjectMembers supplies eligible workspace members for the grant picker.
type SubjectMembers interface {
	ListMembersPage(context.Context, uint64, string, int, int) ([]*types.TenantMember, int64, error)
}

// SubjectUsers resolves user details for eligible workspace members.
type SubjectUsers interface {
	GetUsersByIDs(context.Context, []string) (map[string]*types.User, error)
}

// SubjectAPIKeys lists native API keys available for document grants.
type SubjectAPIKeys interface {
	ListAPIKeys(context.Context, uint64) ([]*types.TenantAPIKey, error)
}

// SubjectMCPEndpoints lists native MCP endpoints available for document grants.
type SubjectMCPEndpoints interface {
	List(context.Context, uint64) ([]*types.MCPEndpoint, error)
}

type subjectCandidate struct {
	apiSubject
	Label string `json:"label"`
}

func (h *ManagementHTTP) listSubjects(c *gin.Context) {
	documentID := strings.TrimSpace(c.Query("document_id"))
	query := strings.TrimSpace(c.Query("q"))
	kind := policy.SubjectType(c.DefaultQuery("type", string(policy.User)))
	external := kind == policy.ExternalUser || kind == policy.ExternalGroup || kind == policy.ExternalOrg
	if documentID == "" || len(documentID) > 36 || len(query) > 200 ||
		(!external && kind != policy.User && kind != policy.APIKey && kind != policy.MCPEndpoint) {
		respondError(c, store.ErrInvalid)
		return
	}
	page, pageErr := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, sizeErr := strconv.Atoi(c.DefaultQuery("page_size", "30"))
	if pageErr != nil || sizeErr != nil || page < 1 || page > 1000000 || size < 1 || size > 100 {
		respondError(c, store.ErrInvalid)
		return
	}
	tenant, kb, id, ok := h.locateDocument(c, documentID)
	if !ok {
		return
	}
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL subject directory unavailable"})
		return
	}
	ctx := c.Request.Context()
	state, err := h.manager.Read(ctx, tenant, kb, id)
	if err != nil {
		respondError(c, err)
		return
	}
	if state.Policy != nil && state.Policy.Mode == policy.External {
		respondError(c, store.ErrExternalManaged)
		return
	}

	if external {
		if h.IdentityStore == nil {
			respondError(c, store.ErrPolicyInconsistent)
			return
		}
		subjects, more, err := h.IdentityStore.ListExternalSubjects(ctx, tenant, kind, query, page, size)
		if err != nil {
			respondError(c, err)
			return
		}
		candidates := make([]subjectCandidate, 0, len(subjects))
		for _, subject := range subjects {
			candidates = append(candidates, subjectCandidate{
				apiSubject: apiSubject{Type: subject.Type, ID: subject.ID, Namespace: subject.Namespace},
				Label:      subject.ID,
			})
		}
		c.JSON(http.StatusOK, gin.H{"subjects": candidates, "has_more": more})
		return
	}

	if kind != policy.User {
		candidates, err := h.machineSubjects(ctx, uint64(tenant), kb, kind, query)
		if err != nil {
			respondError(c, err)
			return
		}
		start := min((page-1)*size, len(candidates))
		end := min(start+size, len(candidates))
		c.JSON(http.StatusOK, gin.H{"subjects": candidates[start:end], "has_more": end < len(candidates)})
		return
	}
	if h.SubjectMembers == nil || h.SubjectUsers == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL subject directory unavailable"})
		return
	}

	members, total, err := h.SubjectMembers.ListMembersPage(ctx, uint64(tenant), query, page, size)
	if err != nil {
		respondError(c, err)
		return
	}
	ids := make([]string, 0, len(members))
	for _, member := range members {
		if member != nil && member.TenantID == uint64(tenant) && member.Status == types.TenantMemberStatusActive &&
			member.UserID != "" {
			ids = append(ids, member.UserID)
		}
	}
	candidates := make([]subjectCandidate, 0, len(ids))
	if len(ids) > 0 {
		users, err := h.SubjectUsers.GetUsersByIDs(ctx, ids)
		if err != nil {
			respondError(c, err)
			return
		}
		for _, id := range ids {
			if user := users[id]; user != nil && user.ID == id {
				candidates = append(
					candidates,
					subjectCandidate{apiSubject: apiSubject{Type: policy.User, ID: id}, Label: user.Username},
				)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"subjects": candidates, "has_more": int64(page)*int64(size) < total})
}

func (h *ManagementHTTP) machineSubjects(
	ctx context.Context,
	tenant uint64,
	kb string,
	kind policy.SubjectType,
	query string,
) ([]subjectCandidate, error) {
	query = strings.ToLower(query)
	candidates := make([]subjectCandidate, 0)
	add := func(id, label string) {
		if id != "" &&
			(strings.Contains(strings.ToLower(label), query) || strings.Contains(strings.ToLower(id), query)) {
			candidates = append(candidates, subjectCandidate{apiSubject: apiSubject{Type: kind, ID: id}, Label: label})
		}
	}
	switch kind {
	case policy.APIKey:
		if h.SubjectAPIKeys == nil {
			return nil, store.ErrPolicyInconsistent
		}
		keys, err := h.SubjectAPIKeys.ListAPIKeys(ctx, tenant)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		for _, key := range keys {
			if key == nil || key.ID == 0 || key.TenantIDValue() != tenant || key.IsPlatform() ||
				key.RevokedAt != nil || (key.ExpiresAt != nil && !now.Before(*key.ExpiresAt)) {
				continue
			}
			scope := types.TenantAPIKeyScope{FullAccess: key.FullAccess, KnowledgeBaseIDs: key.KnowledgeBaseIDs}
			if scope.AllowsKnowledgeBase(kb) {
				add(strconv.FormatUint(key.ID, 10), key.Name)
			}
		}
	case policy.MCPEndpoint:
		if h.SubjectMCPEndpoints == nil {
			return nil, store.ErrPolicyInconsistent
		}
		endpoints, err := h.SubjectMCPEndpoints.List(ctx, tenant)
		if err != nil {
			return nil, err
		}
		for _, endpoint := range endpoints {
			if endpoint != nil && endpoint.TenantID == tenant && endpoint.Enabled && !endpoint.DeletedAt.Valid &&
				endpoint.AllowsKnowledgeBase(kb) {
				add(endpoint.ID, endpoint.Name)
			}
		}
	default:
		return nil, store.ErrInvalid
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Label == candidates[j].Label {
			return candidates[i].ID < candidates[j].ID
		}
		return candidates[i].Label < candidates[j].Label
	})
	return candidates, nil
}
