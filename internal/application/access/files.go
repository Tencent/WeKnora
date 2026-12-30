package access

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// FileAccess is a request-local result, produced before storage is opened.
// Physical locators are not a substitute for KB/message authorization.
type FileAccess struct {
	OwnerTenantID    uint64
	Path             string
	Filename         string
	StorageBackendID string
}

// FileCatalog resolves logical references to their stored owner and locator.
type FileCatalog interface {
	ResolvePath(context.Context, string) (string, *types.StoredResource, error)
}

func resolveFile(
	ctx context.Context,
	catalog FileCatalog,
	reference string,
) (FileAccess, *types.StoredResource, error) {
	file := FileAccess{Path: reference, Filename: reference}
	if catalog == nil {
		if _, resource := types.ParseResourcePath(reference); resource {
			return file, nil, ErrNotFound
		}
		return file, nil, nil
	}
	path, resource, err := catalog.ResolvePath(ctx, reference)
	if err != nil {
		return file, nil, ErrNotFound
	}
	file.Path = path
	file.Filename = path
	if resource != nil {
		file.OwnerTenantID = resource.TenantID
		file.StorageBackendID = resource.StorageBackendID
		if strings.TrimSpace(resource.OriginalName) != "" {
			file.Filename = resource.OriginalName
		}
	}
	return file, resource, nil
}

// ResolveKBFile requires the route's exact KB grant and an independent live
// explicit binding check. Rewriting the execution tenant is insufficient.
func ResolveKBFile(
	ctx context.Context,
	grant *KBAccess,
	kbID, reference string,
	catalog FileCatalog,
	bindings interfaces.KBResourceLookup,
) (FileAccess, error) {
	var empty FileAccess
	if grant == nil || grant.KnowledgeBase == nil || grant.KnowledgeBase.ID != kbID ||
		grant.Caller != types.CallerFromContext(ctx) || !grant.Permission.HasPermission(types.OrgRoleViewer) {
		return empty, ErrForbidden
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID); err != nil {
		return empty, err
	}
	file, resource, err := resolveFile(ctx, catalog, reference)
	if err != nil {
		return empty, err
	}
	owner := grant.EffectiveTenantID
	if owner == 0 || (resource != nil && resource.TenantID != owner) {
		return empty, ErrForbidden
	}
	if err := secutils.ValidateKBScopedStoragePath(file.Path, owner); err != nil {
		return empty, ErrForbidden
	}
	if bindings == nil {
		return empty, ErrForbidden
	}
	bound, err := bindings.IsReferencedByKnowledgeBase(ctx, owner, kbID, reference)
	if err != nil {
		return empty, fmt.Errorf("check KB file binding: %w", err)
	}
	if !bound {
		return empty, ErrForbidden
	}
	file.OwnerTenantID = owner
	return file, nil
}

// ResolveEmbedFile authorizes a file requested through the anonymous embed
// proxy. The embed token only proves "this visitor may talk to this channel";
// it says nothing about which stored object the visitor may read. A file is
// therefore served only when the resource catalog binds it to a live knowledge
// document of a KB the channel's agent can retrieve from — the same scope the
// chunk proxy applies — and it is always executed under the resource-owning
// tenant.
func ResolveEmbedFile(
	ctx context.Context,
	tenantID uint64,
	scope types.EmbedFileScope,
	reference string,
	catalog FileCatalog,
	bindings interfaces.KBResourceLookup,
	tenantBindings interfaces.TenantKBResourceLookup,
) (FileAccess, error) {
	// Refuse before touching storage: a channel that may serve nothing must
	// not even reveal whether a reference exists.
	if !scope.Allowed || catalog == nil {
		return FileAccess{}, ErrForbidden
	}
	file, resource, err := resolveFile(ctx, catalog, reference)
	if err != nil {
		return FileAccess{}, err
	}
	// The owner is the registered resource's workspace; embed visitors never
	// choose it. Falling back to the channel tenant would re-create the
	// cross-object read this guard exists to stop.
	if resource == nil || resource.TenantID == 0 || resource.TenantID != tenantID {
		return FileAccess{}, ErrNotFound
	}
	// A live knowledge binding is the access decision here, so the path only
	// has to belong to the same workspace. Unlike the KB proxy this surface
	// also serves registered knowledge uploads (not only exports/), which is
	// safe precisely because the binding names the document.
	if err := secutils.ValidateStoragePathTenant(file.Path, tenantID); err != nil {
		return FileAccess{}, ErrForbidden
	}
	if bindings == nil {
		return FileAccess{}, ErrForbidden
	}
	if len(scope.KnowledgeBaseIDs) == 0 {
		// Without the tenant-wide lookup the caller cannot prove a KB binding,
		// so deny rather than fall back to "same workspace is enough".
		if tenantBindings == nil {
			return FileAccess{}, ErrForbidden
		}
		bound, err := tenantBindings.IsReferencedByTenantKnowledgeBase(ctx, tenantID, reference)
		if err != nil {
			return FileAccess{}, fmt.Errorf("check embed file binding: %w", err)
		}
		if !bound {
			return FileAccess{}, ErrForbidden
		}
	} else {
		bound := false
		for _, kbID := range scope.KnowledgeBaseIDs {
			ok, err := bindings.IsReferencedByKnowledgeBase(ctx, tenantID, kbID, reference)
			if err != nil {
				return FileAccess{}, fmt.Errorf("check embed file binding: %w", err)
			}
			if ok {
				bound = true
				break
			}
		}
		if !bound {
			return FileAccess{}, ErrForbidden
		}
	}
	file.OwnerTenantID = tenantID
	return file, nil
}

// MessageArtifactIndex returns the matching artifact slot, including a
// tombstone when all matching slots were deleted, or -1 for a non-artifact.
// A live row anywhere in the list wins over a tombstone: the same file can be
// attached twice at different positions, and one of them still being there
// means the message really does still offer it.
func MessageArtifactIndex(message *types.Message, reference string) int {
	index := -1
	for i, artifact := range message.Artifacts {
		if artifact.URL != reference {
			continue
		}
		if !artifact.Deleted() {
			return i
		}
		index = i
	}
	return index
}

// MessageReferencesFile examines only persisted rendering/output fields. Tool
// arguments and request metadata are not evidence of a returned file.
func MessageReferencesFile(message *types.Message, reference string) bool {
	if message == nil {
		return false
	}
	// Artifacts are checked before the answer text, and a deleted one is a hard
	// no. Deleting a generated file does not rewrite the answer that produced
	// it, so its `resource://` handle is still sitting in message.Content; if
	// the text were consulted first, the message-scoped file proxy would keep
	// serving a file the user deleted — including to a shared-agent visitor,
	// and including the case where the bytes survived because a knowledge entry
	// still holds them. Those other owners have their own access paths.
	if i := MessageArtifactIndex(message, reference); i >= 0 {
		return !message.Artifacts[i].Deleted()
	}
	if types.ContainsStorageReference(message.Content, reference) {
		return true
	}
	for _, value := range []interface{}{message.KnowledgeReferences, message.Images} {
		data, _ := json.Marshal(value)
		if types.ContainsStorageReference(string(data), reference) {
			return true
		}
	}
	for _, step := range message.AgentSteps {
		for _, call := range step.ToolCalls {
			if call.Result == nil {
				continue
			}
			data, _ := json.Marshal(call.Result)
			if types.ContainsStorageReference(string(data), reference) {
				return true
			}
		}
	}
	return false
}

// ResolveMessageFile loads the session-authorized message using the original
// caller and rechecks its current sharing relationships on every request.
func ResolveMessageFile(ctx context.Context, sessionID, messageID, reference string, messages MessageFileLookup,
	agents SharedAgentFileLookup, catalog FileCatalog, kbShares MessageKBShareAuthorizer,
) (FileAccess, error) {
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return FileAccess{}, ErrUnauthorized
	}
	if messages == nil {
		return FileAccess{}, ErrNotFound
	}
	ctx = types.WithExecutionTenant(ctx, caller.TenantID)
	message, err := messages.GetMessage(ctx, sessionID, messageID)
	if err != nil || message == nil {
		return FileAccess{}, ErrNotFound
	}
	return AuthorizeMessageFile(ctx, message, reference, agents, catalog, kbShares)
}

// A persisted reference proves what the message displayed. For a scoped
// caller, the live binding also has to grant access to those bytes.
func messageBindingAllowed(
	ctx context.Context, catalog FileCatalog, owner uint64, reference, messageID string,
	agent *types.SharedAgentKBScope,
) bool {
	key, ok := types.TenantAPIKeyScopeFromContext(ctx)
	if agent == nil && (!ok || !key.IsKnowledgeBaseRestricted()) {
		return true
	}
	bindings, ok := catalog.(interfaces.MessageFileBindingLookup)
	if !ok {
		return false
	}
	origins, err := bindings.GetMessageFileBindings(ctx, owner, reference, messageID)
	if err != nil || origins == nil {
		return false
	}
	if origins.MessageArtifact && messageID != "" {
		return true
	}
	for _, kbID := range origins.KnowledgeBaseIDs {
		if kbID != "" && (agent == nil || agent.Allows(kbID, owner)) && key.AllowsKnowledgeBase(kbID) {
			return true
		}
	}
	return false
}

// AuthorizeSharedAgentFile checks a live agent share and an object binding
// for both streaming and persisted output. The message must come from the
// authorized session, never a client-supplied agent or artifact identifier.
func AuthorizeSharedAgentFile(ctx context.Context, message *types.Message, owner uint64, reference string,
	agents SharedAgentFileLookup, catalog FileCatalog,
) error {
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 || owner == 0 || agents == nil || message == nil ||
		message.Role == "user" || message.AgentID == "" ||
		(message.AgentTenantID != 0 && message.AgentTenantID != owner) {
		return ErrForbidden
	}
	agent, err := agents.GetSharedAgentForTenant(ctx, caller.TenantID, caller.Role, message.AgentID, owner)
	if err != nil || agent == nil || agent.TenantID != owner {
		return ErrForbidden
	}
	scope := types.NewSharedAgentKBScope(agent)
	if !messageBindingAllowed(ctx, catalog, owner, reference, message.ID, &scope) {
		return ErrForbidden
	}
	return nil
}

// AuthorizeMessageFile also serves index-based artifact downloads after their
// session/message lookup. It never accepts an unchecked client message.
func AuthorizeMessageFile(ctx context.Context, message *types.Message, reference string, agents SharedAgentFileLookup,
	catalog FileCatalog, kbShares MessageKBShareAuthorizer,
) (FileAccess, error) {
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return FileAccess{}, ErrUnauthorized
	}
	if !MessageReferencesFile(message, reference) {
		return FileAccess{}, ErrForbidden
	}
	file, resource, err := resolveFile(ctx, catalog, reference)
	if err != nil {
		return FileAccess{}, err
	}
	owner := message.AgentTenantID
	if resource != nil {
		owner = resource.TenantID
	}
	if owner == 0 {
		return FileAccess{}, ErrForbidden
	}
	if message.Role == "user" && owner != caller.TenantID {
		return FileAccess{}, ErrForbidden
	}
	if owner == caller.TenantID && !messageBindingAllowed(ctx, catalog, owner, reference, message.ID, nil) {
		return FileAccess{}, ErrForbidden
	}
	if kbShares.Bindings == nil {
		kbShares.Bindings, _ = catalog.(interfaces.KBResourceLookup)
	}
	kbAuthorized := false
	if resource != nil && message.AgentTenantID != 0 && message.AgentTenantID != owner {
		kbAuthorized = kbShares.resourceAccessibleViaSharedKB(ctx, message, resource, caller.TenantID, caller.Role)
		if !kbAuthorized {
			return FileAccess{}, ErrForbidden
		}
	}
	if owner != caller.TenantID && !kbAuthorized {
		if message.AgentTenantID == 0 {
			kbAuthorized = kbShares.resourceAccessibleViaSharedKB(ctx, message, resource, caller.TenantID, caller.Role)
		}
		if !kbAuthorized {
			if err := AuthorizeSharedAgentFile(ctx, message, owner, reference, agents, catalog); err != nil {
				return FileAccess{}, err
			}
		}
	}
	if resource == nil {
		if err := secutils.ValidateStoragePathTenant(file.Path, owner); err != nil {
			return FileAccess{}, ErrForbidden
		}
	}
	file.OwnerTenantID = owner
	return file, nil
}

// ResolveMessageArtifact selects a persisted artifact after session ownership
// was checked. Session-owned output stays downloadable independently of the
// agent; source-owned output still requires its current sharing permission.
func ResolveMessageArtifact(ctx context.Context, message *types.Message, index int, agents SharedAgentFileLookup,
	catalog FileCatalog, kbShares MessageKBShareAuthorizer,
) (FileAccess, error) {
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return FileAccess{}, ErrUnauthorized
	}
	if message == nil || index < 0 || index >= len(message.Artifacts) {
		return FileAccess{}, ErrNotFound
	}
	artifact := message.Artifacts[index]
	// Tombstones keep their slot so the indices of later artifacts stay put;
	// they are not downloadable through any path, shared or owned.
	if artifact.Deleted() {
		return FileAccess{}, ErrNotFound
	}
	file, resource, err := resolveFile(ctx, catalog, artifact.URL)
	if err != nil {
		return FileAccess{}, err
	}
	if (resource != nil && resource.TenantID == caller.TenantID) ||
		(resource == nil && secutils.ValidateStoragePathTenant(file.Path, caller.TenantID) == nil) {
		if !messageBindingAllowed(ctx, catalog, caller.TenantID, artifact.URL, message.ID, nil) {
			return FileAccess{}, ErrForbidden
		}
		file.OwnerTenantID = caller.TenantID
		file.Filename = artifact.FileName
		return file, nil
	}
	file, err = AuthorizeMessageFile(ctx, message, artifact.URL, agents, catalog, kbShares)
	file.Filename = artifact.FileName
	return file, err
}
