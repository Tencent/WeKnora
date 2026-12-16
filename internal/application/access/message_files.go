package access

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// MessageFileLookup is the narrow message-service surface needed by the
// message-scoped file proxy. Keeping it small makes the authorization boundary
// independently testable.
type MessageFileLookup interface {
	GetMessage(ctx context.Context, sessionID, messageID string) (*types.Message, error)
}

// SharedAgentFileLookup verifies that a source workspace's agent is still
// shared to the caller. Revoking the share therefore also revokes historical
// message-file access.
type SharedAgentFileLookup interface {
	GetSharedAgentForTenant(
		ctx context.Context,
		tenantID uint64,
		callerTenantRole types.TenantRole,
		agentID string,
		sourceTenantID ...uint64,
	) (*types.CustomAgent, error)
}

// KBSharePermissionGuard is the org-share surface the message-scoped proxy
// needs for its shared-KB fallback.
type KBSharePermissionGuard = KBShareLookup

// KBTenantLookup resolves knowledge bases without a tenant filter, so a
// message's persisted retrieval evidence can be mapped back to the knowledge
// bases the chunks were retrieved from.
type KBTenantLookup interface {
	GetKnowledgeBasesByIDsOnly(ctx context.Context, ids []string) ([]*types.KnowledgeBase, error)
}

// KnowledgeOwnerLookup resolves a knowledge entry to its knowledge base for
// message references that predate the denormalized knowledge_base_id field.
type KnowledgeOwnerLookup interface {
	GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error)
}

// MessageKBShareAuthorizer bundles the read-only lookups behind the
// message proxy's org-shared-KB fallback. A nil ShareGuard or KBs lookup
// disables the fallback. A live Bindings lookup is also required and can
// be supplied by the resource catalog. A nil Knowledges lookup only disables the
// pre-denormalization KnowledgeID path.
//
// Members is the KB ACL lookup used to keep members-only KBs off every shared
// fallback (D10) and to enforce the same-tenant KB binding rule for message
// files (review P1-5). A nil lookup keeps pre-ACL behaviour for unit-test
// callers; the production container always wires it.
type MessageKBShareAuthorizer struct {
	ShareGuard KBSharePermissionGuard
	KBs        KBTenantLookup
	Knowledges KnowledgeOwnerLookup
	Bindings   interfaces.KBResourceLookup
	Members    KBMemberLookup
}

// resourceAccessibleViaSharedKB reports whether the message's persisted
// retrieval evidence proves the resource came from an org-shared KB the
// caller may read. This is the fallback for replies whose agent belongs to
// the caller's own workspace while the retrieved resources belong to the
// workspace that shared the knowledge base (#3022).
//
// Evidence required from one retrieval record: a canonical resource://
// handle (not a prefix of a longer token) appears in the chunk text or
// image_info, its knowledge base belongs to the resource's tenant, and
// that KB is org-shared to the caller with at least viewer permission, and
// an independent live resource binding confirms the file still belongs to it.
// Smart-reasoning turns persist that evidence on AgentSteps when
// KnowledgeReferences was never filled. Any lookup failure fails closed.
func (a MessageKBShareAuthorizer) resourceAccessibleViaSharedKB(
	ctx context.Context,
	message *types.Message,
	resource *types.StoredResource,
	callerTenantID uint64,
	callerTenantRole types.TenantRole,
) bool {
	if a.ShareGuard == nil || a.KBs == nil || a.Bindings == nil || message == nil || resource == nil {
		return false
	}
	handle, ok := types.ParseResourcePath(types.BuildResourcePath(resource.Handle))
	if !ok {
		return false
	}

	kbIDs := a.collectSharedKBEvidenceIDs(ctx, message, handle)
	if len(kbIDs) == 0 {
		return false
	}

	kbs, err := a.KBs.GetKnowledgeBasesByIDsOnly(ctx, kbIDs)
	if err != nil {
		return false
	}
	permissions := NewKBSharePermissions(ctx, a.ShareGuard, callerTenantID, callerTenantRole)
	for _, kb := range kbs {
		if kb == nil || kb.TenantID != resource.TenantID {
			continue
		}
		if types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID) != nil {
			continue
		}
		// D10 defence in depth: organization sharing must never re-expose a
		// members-only KB, even when stale share rows still reference it.
		if membersOnly, err := a.kbMembersOnly(ctx, kb.ID); err != nil || membersOnly {
			continue
		}
		shared, err := permissions.Check(kb.ID, types.OrgRoleViewer)
		if err == nil && shared {
			bound, bindingErr := a.Bindings.IsReferencedByKnowledgeBase(
				ctx, resource.TenantID, kb.ID, types.BuildResourcePath(handle))
			if bindingErr == nil && bound {
				return true
			}
		}
	}
	return false
}

// kbMembersOnly reports whether a KB is restricted to explicit members. A
// lookup failure is reported as an error so every fallback skips (denies) it.
func (a MessageKBShareAuthorizer) kbMembersOnly(ctx context.Context, kbID string) (bool, error) {
	if a.Members == nil {
		return false, nil
	}
	return MembersOnlyKB(ctx, a.Members, kbID)
}

func (a MessageKBShareAuthorizer) collectSharedKBEvidenceIDs(
	ctx context.Context,
	message *types.Message,
	handle string,
) []string {
	seenKB := make(map[string]bool)
	seenKnowledge := make(map[string]bool)
	var kbIDs, knowledgeIDs []string
	addKB := func(id string) {
		if id == "" || seenKB[id] {
			return
		}
		seenKB[id] = true
		kbIDs = append(kbIDs, id)
	}
	addKnowledge := func(id string) {
		if id == "" || seenKnowledge[id] {
			return
		}
		seenKnowledge[id] = true
		knowledgeIDs = append(knowledgeIDs, id)
	}

	want := types.BuildResourcePath(handle)
	for _, ref := range message.KnowledgeReferences {
		if ref == nil {
			continue
		}
		if searchResultHasResourceHandle(ref, handle) {
			if ref.KnowledgeBaseID != "" {
				addKB(ref.KnowledgeBaseID)
			} else {
				addKnowledge(ref.KnowledgeID)
			}
		}
		for _, img := range ref.MatchedImages {
			if img.URL != want {
				continue
			}
			if kbID := firstNonEmptyString(img.KnowledgeBaseID, ref.KnowledgeBaseID); kbID != "" {
				addKB(kbID)
			} else {
				addKnowledge(ref.KnowledgeID)
			}
		}
	}
	collectKBEvidenceFromValue(message.AgentSteps, handle, "", "", addKB, addKnowledge)

	if a.Knowledges != nil {
		for _, knowledgeID := range knowledgeIDs {
			knowledge, err := a.Knowledges.GetKnowledgeByIDOnly(ctx, knowledgeID)
			if err != nil || knowledge == nil {
				continue
			}
			addKB(knowledge.KnowledgeBaseID)
		}
	}
	return kbIDs
}

func searchResultHasResourceHandle(ref *types.SearchResult, handle string) bool {
	if ref == nil {
		return false
	}
	if textHasResourceHandle(ref.Content, handle) ||
		textHasResourceHandle(ref.MatchedContent, handle) ||
		textHasResourceHandle(ref.ImageInfo, handle) {
		return true
	}
	// EvidenceHandles carries storage references a citation source exposed to
	// the model after merge scoping kept them out of the text fields above.
	// Entries are canonical ScanResourceReferences output, so exact equality
	// keeps the match fail-closed.
	want := types.BuildResourcePath(handle)
	for _, evidence := range ref.EvidenceHandles {
		if evidence == want {
			return true
		}
	}
	return false
}

func textHasResourceHandle(text, handle string) bool {
	if text == "" || handle == "" {
		return false
	}
	want := types.BuildResourcePath(handle)
	for _, ref := range types.ScanResourceReferences(text) {
		if ref == want {
			return true
		}
	}
	return false
}

func collectKBEvidenceFromValue(
	v interface{},
	handle, kbID, knowledgeID string,
	addKB, addKnowledge func(string),
) {
	switch val := v.(type) {
	case string:
		if !textHasResourceHandle(val, handle) {
			return
		}
		if kbID != "" {
			addKB(kbID)
			return
		}
		addKnowledge(knowledgeID)
	case types.AgentSteps:
		for _, step := range val {
			collectKBEvidenceFromValue(step, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	case types.AgentStep:
		collectKBEvidenceFromValue(val.ToolCalls, handle, kbID, knowledgeID, addKB, addKnowledge)
	case []types.ToolCall:
		for _, call := range val {
			collectKBEvidenceFromValue(call, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	case types.ToolCall:
		if val.Result != nil {
			collectKBEvidenceFromValue(val.Result.Output, handle, kbID, knowledgeID, addKB, addKnowledge)
			collectKBEvidenceFromValue(val.Result.Data, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	case map[string]interface{}:
		nextKB := firstNonEmptyString(
			stringFromAnyMap(val, "knowledge_base_id"),
			stringFromAnyMap(val, "knowledge_base"),
			kbID,
		)
		nextKnowledge := firstNonEmptyString(stringFromAnyMap(val, "knowledge_id"), knowledgeID)
		for _, nested := range val {
			collectKBEvidenceFromValue(nested, handle, nextKB, nextKnowledge, addKB, addKnowledge)
		}
	case map[string]string:
		nextKB := firstNonEmptyString(val["knowledge_base_id"], val["knowledge_base"], kbID)
		nextKnowledge := firstNonEmptyString(val["knowledge_id"], knowledgeID)
		for _, nested := range val {
			collectKBEvidenceFromValue(nested, handle, nextKB, nextKnowledge, addKB, addKnowledge)
		}
	case []interface{}:
		for _, item := range val {
			collectKBEvidenceFromValue(item, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	case []string:
		for _, item := range val {
			collectKBEvidenceFromValue(item, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	case []map[string]interface{}:
		for _, item := range val {
			collectKBEvidenceFromValue(item, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	case []map[string]string:
		for _, item := range val {
			collectKBEvidenceFromValue(item, handle, kbID, knowledgeID, addKB, addKnowledge)
		}
	}
}

func stringFromAnyMap(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
