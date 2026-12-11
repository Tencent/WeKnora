package access

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/searchutil"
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
type MessageKBShareAuthorizer struct {
	ShareGuard KBSharePermissionGuard
	KBs        KBTenantLookup
	Knowledges KnowledgeOwnerLookup
	Bindings   interfaces.KBResourceLookup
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
	if message == nil || resource == nil {
		return false
	}
	handle, ok := types.ParseResourcePath(types.BuildResourcePath(resource.Handle))
	if !ok {
		return false
	}
	return a.referenceAccessibleViaSharedKB(
		ctx, message, types.BuildResourcePath(handle), resource.TenantID, callerTenantID, callerTenantRole)
}

// referenceAccessibleViaSharedKB authorizes either a canonical resource://
// handle or an exact legacy provider path (for example
// local://7/exports/chart.png) that predates the resource catalog. Legacy
// paths still need a live resource binding, so a raw string copied into the
// answer alone never grants access.
func (a MessageKBShareAuthorizer) referenceAccessibleViaSharedKB(
	ctx context.Context,
	message *types.Message,
	reference string,
	ownerTenantID, callerTenantID uint64,
	callerTenantRole types.TenantRole,
) bool {
	reference = strings.TrimSpace(reference)
	if a.ShareGuard == nil || a.KBs == nil || a.Bindings == nil ||
		message == nil || ownerTenantID == 0 || reference == "" {
		return false
	}

	kbIDs := a.collectSharedKBEvidenceIDs(ctx, message, reference)
	if len(kbIDs) == 0 {
		return false
	}

	kbs, err := a.KBs.GetKnowledgeBasesByIDsOnly(ctx, kbIDs)
	if err != nil {
		return false
	}
	permissions := NewKBSharePermissions(ctx, a.ShareGuard, callerTenantID, callerTenantRole)
	for _, kb := range kbs {
		if kb == nil || kb.TenantID != ownerTenantID {
			continue
		}
		if types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID) != nil {
			continue
		}
		shared, err := permissions.Check(kb.ID, types.OrgRoleViewer)
		if err == nil && shared {
			bound, bindingErr := a.Bindings.IsReferencedByKnowledgeBase(
				ctx, ownerTenantID, kb.ID, reference)
			if bindingErr == nil && bound {
				return true
			}
		}
	}
	return false
}

func (a MessageKBShareAuthorizer) collectSharedKBEvidenceIDs(
	ctx context.Context,
	message *types.Message,
	reference string,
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

	for _, ref := range message.KnowledgeReferences {
		if ref == nil {
			continue
		}
		if searchResultHasReference(ref, reference) {
			if ref.KnowledgeBaseID != "" {
				addKB(ref.KnowledgeBaseID)
			} else {
				addKnowledge(ref.KnowledgeID)
			}
		}
		for _, img := range ref.MatchedImages {
			if img.URL != reference {
				continue
			}
			if kbID := firstNonEmptyString(img.KnowledgeBaseID, ref.KnowledgeBaseID); kbID != "" {
				addKB(kbID)
			} else {
				addKnowledge(ref.KnowledgeID)
			}
		}
	}
	collectKBEvidenceFromValue(message.AgentSteps, reference, "", "", addKB, addKnowledge)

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

func searchResultHasReference(ref *types.SearchResult, reference string) bool {
	if ref == nil || reference == "" {
		return false
	}
	if textHasReference(ref.Content, reference) ||
		textHasReference(ref.MatchedContent, reference) ||
		imageInfoHasReference(ref.ImageInfo, reference) {
		return true
	}
	// EvidenceHandles carries storage references a citation source exposed to
	// the model after merge scoping kept them out of the text fields above.
	// Entries are canonical storage references, so exact equality keeps the
	// match fail-closed.
	for _, evidence := range ref.EvidenceHandles {
		if evidence == reference {
			return true
		}
	}
	return false
}

// imageInfoHasReference reads the structured URL fields rather than scanning
// caption/OCR prose, so a path merely mentioned inside an image description
// cannot authorize another file.
func imageInfoHasReference(imageInfo, reference string) bool {
	if textHasReference(imageInfo, reference) {
		return true
	}
	var infos []types.ImageInfo
	if json.Unmarshal([]byte(imageInfo), &infos) != nil {
		return false
	}
	for _, info := range infos {
		if strings.TrimSpace(info.URL) == reference ||
			strings.TrimSpace(info.OriginalURL) == reference {
			return true
		}
	}
	return false
}

func textHasReference(text, reference string) bool {
	if text == "" || reference == "" {
		return false
	}
	if _, resource := types.ParseResourcePath(reference); resource {
		for _, ref := range types.ScanResourceReferences(text) {
			if ref == reference {
				return true
			}
		}
		return false
	}
	// Legacy provider paths are only evidence when the whole structured value
	// or an exact Markdown image destination names them.
	if text == reference {
		return true
	}
	for _, image := range searchutil.MarkdownImageRegex.FindAllStringSubmatch(text, -1) {
		if strings.TrimSpace(image[2]) == reference {
			return true
		}
	}
	return false
}

func collectKBEvidenceFromValue(
	v interface{},
	reference, kbID, knowledgeID string,
	addKB, addKnowledge func(string),
) {
	switch val := v.(type) {
	case string:
		if !textHasReference(val, reference) {
			return
		}
		if kbID != "" {
			addKB(kbID)
			return
		}
		addKnowledge(knowledgeID)
	case types.AgentSteps:
		for _, step := range val {
			collectKBEvidenceFromValue(step, reference, kbID, knowledgeID, addKB, addKnowledge)
		}
	case types.AgentStep:
		collectKBEvidenceFromValue(val.ToolCalls, reference, kbID, knowledgeID, addKB, addKnowledge)
	case []types.ToolCall:
		for _, call := range val {
			collectKBEvidenceFromValue(call, reference, kbID, knowledgeID, addKB, addKnowledge)
		}
	case types.ToolCall:
		if val.Result != nil {
			collectKBEvidenceFromValue(val.Result.Output, reference, kbID, knowledgeID, addKB, addKnowledge)
			collectKBEvidenceFromValue(val.Result.Data, reference, kbID, knowledgeID, addKB, addKnowledge)
		}
	case map[string]interface{}:
		nextKB := firstNonEmptyString(
			stringFromAnyMap(val, "knowledge_base_id"),
			stringFromAnyMap(val, "knowledge_base"),
			kbID,
		)
		nextKnowledge := firstNonEmptyString(stringFromAnyMap(val, "knowledge_id"), knowledgeID)
		for _, nested := range val {
			collectKBEvidenceFromValue(nested, reference, nextKB, nextKnowledge, addKB, addKnowledge)
		}
	case map[string]string:
		nextKB := firstNonEmptyString(val["knowledge_base_id"], val["knowledge_base"], kbID)
		nextKnowledge := firstNonEmptyString(val["knowledge_id"], knowledgeID)
		for _, nested := range val {
			collectKBEvidenceFromValue(nested, reference, nextKB, nextKnowledge, addKB, addKnowledge)
		}
	case []interface{}:
		for _, item := range val {
			collectKBEvidenceFromValue(item, reference, kbID, knowledgeID, addKB, addKnowledge)
		}
	case []string:
		for _, item := range val {
			collectKBEvidenceFromValue(item, reference, kbID, knowledgeID, addKB, addKnowledge)
		}
	case []map[string]interface{}:
		for _, item := range val {
			collectKBEvidenceFromValue(item, reference, kbID, knowledgeID, addKB, addKnowledge)
		}
	case []map[string]string:
		for _, item := range val {
			collectKBEvidenceFromValue(item, reference, kbID, knowledgeID, addKB, addKnowledge)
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
