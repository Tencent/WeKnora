package storageurl

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
)

// RequestAccess supplies the same file and sharing lookups as the file proxies.
// A reference in Markdown or a model response is never an access grant.
type RequestAccess struct {
	Catalog interfaces.ResourceCatalog
	Tenants interfaces.TenantService
	Agents  access.SharedAgentFileLookup
	Shares  access.MessageKBShareAuthorizer
}

// NewRequestAccess wires the API handlers to the file proxy lookups.
func NewRequestAccess(
	catalog interfaces.ResourceCatalog, tenants interfaces.TenantService, agents interfaces.AgentShareService,
	shares interfaces.KBShareService, kbs interfaces.KnowledgeBaseService, knowledge interfaces.KnowledgeService,
) RequestAccess {
	return RequestAccess{
		Catalog: catalog, Tenants: tenants, Agents: agents,
		Shares: access.MessageKBShareAuthorizer{ShareGuard: shares, KBs: kbs, Knowledges: knowledge},
	}
}

func (a RequestAccess) authorize(
	ctx context.Context, ref string, message *types.Message, streaming bool,
) error {
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return access.ErrUnauthorized
	}
	if message != nil {
		// Keep session-owned artifacts readable even when produced by a
		// shared agent, and honor deletions just like the download handler.
		if i := access.MessageArtifactIndex(message, ref); i >= 0 {
			return checkSigningPath(access.ResolveMessageArtifact(ctx, message, i, a.Agents, a.Catalog, a.Shares))
		}
	}
	if _, registered := types.ParseResourcePath(ref); !registered {
		// Legacy paths have no trusted owner record or backend routing.
		return utils.ValidateStoragePathTenant(ref, caller.TenantID)
	}
	if a.Catalog == nil {
		return access.ErrForbidden
	}
	if message != nil && !streaming {
		// Historical output has persisted retrieval evidence, artifact
		// tombstones and an exact message ID. Apply the file proxy's policy.
		return checkSigningPath(access.AuthorizeMessageFile(ctx, message, ref, a.Agents, a.Catalog, a.Shares))
	}
	path, resource, err := a.Catalog.ResolvePath(ctx, ref)
	if err != nil || resource == nil || !utils.ValidSignedStoragePath(path, resource.TenantID) {
		return access.ErrForbidden
	}
	if resource.TenantID == caller.TenantID {
		return nil
	}
	// Search results and in-flight deltas need a live object binding. Neither
	// the execution tenant nor an agent's workspace alone authorizes a file.
	if message != nil && message.AgentID != "" && message.AgentTenantID == resource.TenantID {
		return access.AuthorizeSharedAgentFile(ctx, message, resource.TenantID, ref, a.Agents, a.Catalog)
	}
	lookup, ok := a.Catalog.(interfaces.MessageFileBindingLookup)
	if !ok || utils.ValidateKBScopedStoragePath(path, resource.TenantID) != nil {
		return access.ErrForbidden
	}
	bindings, err := lookup.GetMessageFileBindings(ctx, resource.TenantID, ref, "")
	if err != nil || bindings == nil {
		return access.ErrForbidden
	}
	permissions := access.NewKBPermissions(ctx, a.Shares.ShareGuard)
	for _, kbID := range bindings.KnowledgeBaseIDs {
		if ok, err := permissions.Check(kbID, resource.TenantID, types.OrgRoleViewer); err == nil && ok {
			return nil
		}
	}
	return access.ErrForbidden
}

func checkSigningPath(file access.FileAccess, err error) error {
	if err != nil {
		return err
	}
	if !utils.ValidSignedStoragePath(file.Path, file.OwnerTenantID) {
		return access.ErrForbidden
	}
	return nil
}
