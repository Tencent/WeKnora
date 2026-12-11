package access

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/types"
)

// KBTransferOperation selects the source and destination permission contract.
type KBTransferOperation string

// Supported knowledge-base transfer operations.
const (
	KBTransferClone KBTransferOperation = "clone"
	KBTransferMove  KBTransferOperation = "move"
)

// Transfer visibility errors carry the stable §9.3/§9.5 reasons the API maps to
// 403. They are plain sentinels so both the HTTP entry points and the worker
// checkpoints can recognise them.
var (
	// ErrKBTransferVisibilityMismatch means a members-only source is being
	// copied or moved onto a workspace-visible destination (design §2.3 rules
	// 2–3): that would widen the audience without an explicit member grant.
	ErrKBTransferVisibilityMismatch = errors.New("kb_transfer_visibility_mismatch")
	// ErrKBCopyRequiresOwner means a members-only source is being copied onto
	// an existing destination by someone other than its creator or a workspace
	// Owner/Admin (design §2.3 rule 2, reason kb_copy_requires_owner).
	ErrKBCopyRequiresOwner = errors.New("kb_copy_requires_owner")
	// ErrKBTransferRequiresOwner means a move would need source-owner authority
	// (creator or workspace Owner/Admin) that the caller does not have.
	ErrKBTransferRequiresOwner = errors.New("kb_transfer_requires_owner")
)

type kbTransferGrant struct {
	caller                            types.Caller
	tenant                            uint64
	source, target, taskID, creatorID string
	operation                         KBTransferOperation
	create                            bool
}

// WithKBTransfer admits a pair of resources after the entry point has resolved
// the source and destination grants and applied its creator/role policy. A new
// clone destination must be a server-reserved ID; it is not an existing KB.
func WithKBTransfer(
	ctx context.Context,
	source, target *types.KnowledgeBase,
	operation KBTransferOperation,
	taskID string,
	create bool,
) (context.Context, error) {
	caller := types.CallerFromContext(ctx)
	if taskID == "" {
		return ctx, ErrForbidden
	}
	if err := validateTransferPair(source, target, caller.TenantID, operation, create); err != nil {
		return ctx, err
	}
	if err := ValidateTransferVisibility(ctx, source, target, operation, create); err != nil {
		return ctx, err
	}
	if err := transferAPIScope(ctx, source.ID, target.ID, operation, create); err != nil {
		return ctx, err
	}
	required := types.OrgRoleViewer
	if operation == KBTransferMove {
		required = types.OrgRoleEditor
	}
	if !HasKBGrant(ctx, source.ID, source.TenantID, required) ||
		(!create && !HasKBGrant(ctx, target.ID, target.TenantID, types.OrgRoleEditor)) {
		return ctx, ErrForbidden
	}
	return withTransferGrant(ctx, source, target, operation, taskID, create, false), nil
}

// WithKBTransferTask continues an admitted task. Both KBs must first be loaded
// with their persisted owners (or a reserved new clone destination). This scope
// cannot authorize a different pair or upgrade the worker into a tenant user.
func WithKBTransferTask(
	ctx context.Context,
	source, target *types.KnowledgeBase,
	expectedTenant uint64,
	operation KBTransferOperation,
	taskID string,
	create bool,
) (context.Context, error) {
	if taskID == "" {
		return ctx, ErrForbidden
	}
	if err := validateTransferPair(source, target, expectedTenant, operation, create); err != nil {
		return ctx, err
	}
	if err := ValidateTransferVisibility(ctx, source, target, operation, create); err != nil {
		return ctx, err
	}
	ctx = types.WithExecutionTenant(ctx, expectedTenant)
	return withTransferGrant(ctx, source, target, operation, taskID, create, true), nil
}

func withTransferGrant(
	ctx context.Context,
	source, target *types.KnowledgeBase,
	operation KBTransferOperation,
	taskID string,
	create, task bool,
) context.Context {
	caller := types.CallerFromContext(ctx)
	grant := kbTransferGrant{
		caller:    caller,
		tenant:    source.TenantID,
		source:    source.ID,
		target:    target.ID,
		taskID:    taskID,
		creatorID: target.CreatorID,
		operation: operation,
		create:    create,
	}
	required := types.OrgRoleViewer
	if operation == KBTransferMove {
		required = types.OrgRoleEditor
	}
	ctx = context.WithValue(ctx, types.KBGrantsContextKey, []kbGrant{
		{caller: caller, kbID: source.ID, tenantID: source.TenantID, permission: required, task: task},
		{caller: caller, kbID: target.ID, tenantID: target.TenantID, permission: types.OrgRoleEditor, task: task},
	})
	return context.WithValue(ctx, types.KBTransferContextKey, grant)
}

// RequireKBTransfer consumes the exact caller, operation and resource-pair grant.
func RequireKBTransfer(ctx context.Context, source, target *types.KnowledgeBase, operation KBTransferOperation) error {
	grant, ok := ctx.Value(types.KBTransferContextKey).(kbTransferGrant)
	if !ok || grant.caller != types.CallerFromContext(ctx) || grant.operation != operation {
		return ErrForbidden
	}
	if err := validateTransferPair(source, target, grant.tenant, operation, grant.create); err != nil {
		return err
	}
	if err := ValidateTransferVisibility(ctx, source, target, operation, grant.create); err != nil {
		return err
	}
	if grant.source != source.ID || grant.target != target.ID {
		return ErrForbidden
	}
	return transferAPIScope(ctx, source.ID, target.ID, operation, grant.create)
}

// CloneDestination exposes only the destination already admitted by the
// request/worker; CopyKnowledgeBase cannot turn an empty ID into ambient write.
func CloneDestination(ctx context.Context, sourceID string) (id string, create bool, creatorID string, err error) {
	g, ok := ctx.Value(types.KBTransferContextKey).(kbTransferGrant)
	if !ok || g.caller != types.CallerFromContext(ctx) || g.operation != KBTransferClone || g.source != sourceID {
		return "", false, "", ErrForbidden
	}
	return g.target, g.create, g.creatorID, nil
}

// TransferTaskID returns the admitted operation identity for retry checkpoints.
func TransferTaskID(ctx context.Context) string {
	g, ok := ctx.Value(types.KBTransferContextKey).(kbTransferGrant)
	if !ok || g.caller != types.CallerFromContext(ctx) {
		return ""
	}
	return g.taskID
}

func validateTransferPair(
	source, target *types.KnowledgeBase,
	tenant uint64,
	operation KBTransferOperation,
	create bool,
) error {
	if source == nil || target == nil || tenant == 0 || source.ID == "" || target.ID == "" ||
		source.TenantID != tenant ||
		target.TenantID != tenant {
		return ErrForbidden
	}
	if source.ID == target.ID {
		return fmt.Errorf("source and target knowledge bases must differ")
	}
	if operation != KBTransferClone && operation != KBTransferMove || create && operation != KBTransferClone {
		return ErrForbidden
	}
	return nil
}

func transferAPIScope(
	ctx context.Context,
	sourceID, targetID string,
	operation KBTransferOperation,
	create bool,
) error {
	ids := []string{sourceID}
	if !create {
		ids = append(ids, targetID)
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, ids...); err != nil {
		return err
	}
	capability := types.APIKeyCapabilityManageKnowledgeBases
	if operation == KBTransferMove {
		capability = types.APIKeyCapabilityIngest
	}
	if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok && !scope.FullAccess &&
		!scope.HasCapability(capability) {
		return ErrForbidden
	}
	return nil
}

// ValidateTransferVisibility enforces the members-only transfer rules of
// design §2.3 for both HTTP admission and worker checkpoints:
//
//   - a workspace-visible (tenant) source keeps the pre-ACL behaviour: any
//     copy/move the caller is otherwise allowed to perform stays allowed;
//   - copying a members-only source onto a NEW destination is allowed: the
//     destination inherits visibility=members and the members are snapshotted
//     (the snapshot is the worker's job, not this check);
//   - copying a members-only source onto an EXISTING destination requires that
//     destination to be members-only too and the caller to be the source
//     creator or a workspace Owner/Admin. Anything else would either widen the
//     audience (tenant destination) or republish another owner's restricted KB;
//   - moving a members-only source requires a members-only destination and
//     source-owner authority for the same reasons.
//
// The KB rows are the authoritative repository rows in both the handler and the
// worker, so visibility is read from the row without a second lookup. A caller
// without a human identity (worker/system executed task, API-key task
// initiator) passes the authority part: admission already applied the machine
// rules and the worker still re-checks the visibility pair against the
// persisted rows, closing the TOCTOU window that matters here.
func ValidateTransferVisibility(
	ctx context.Context, source, target *types.KnowledgeBase,
	operation KBTransferOperation, create bool,
) error {
	if source == nil || target == nil {
		return ErrForbidden
	}
	if source.Visibility.Normalize() != types.KBVisibilityMembers {
		return nil
	}
	switch operation {
	case KBTransferClone:
		if create {
			// A reserved destination may already exist on a retried task: it
			// must still be members-only, so a partially applied copy can never
			// turn into a workspace-visible one.
			if target.Visibility.IsValid() && target.Visibility != types.KBVisibilityMembers {
				return ErrKBTransferVisibilityMismatch
			}
			return nil
		}
		if target.Visibility.Normalize() != types.KBVisibilityMembers {
			return ErrKBTransferVisibilityMismatch
		}
		if !transferCallerOwnsSource(ctx, source) {
			return ErrKBCopyRequiresOwner
		}
	case KBTransferMove:
		if target.Visibility.Normalize() != types.KBVisibilityMembers {
			return ErrKBTransferVisibilityMismatch
		}
		if !transferCallerOwnsSource(ctx, source) {
			return ErrKBTransferRequiresOwner
		}
	default:
		return ErrForbidden
	}
	return nil
}

// transferCallerOwnsSource reports whether the caller may republish (copy onto
// an existing destination / move) another user's members-only KB: the creator
// itself, a workspace Owner/Admin, or a machine principal whose allow-list is
// an explicit KB grant (design §5.3). A context without a human identity is a
// worker checkpoint: admission already decided and the persisted visibility
// pair is still enforced by the caller.
func transferCallerOwnsSource(ctx context.Context, source *types.KnowledgeBase) bool {
	caller := types.CallerFromContext(ctx).Normalize()
	if caller.Role.HasPermission(types.TenantRoleAdmin) {
		return true
	}
	if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok {
		return scope.FullAccess || scope.IsKnowledgeBaseRestricted()
	}
	if caller.UserID == "" || types.IsSyntheticUserID(caller.UserID) {
		return true
	}
	return source.CreatorID != "" && source.CreatorID == caller.UserID
}

// ValidateKBTransferCompatibility is shared by synchronous admission and task
// execution, so invalid modes/configurations fail before resource mutations.
func ValidateKBTransferCompatibility(
	source, target *types.KnowledgeBase,
	operation KBTransferOperation,
	mode string,
	tenant *types.Tenant,
) error {
	if source == nil || target == nil {
		return ErrNotFound
	}
	if source.ID == target.ID {
		return fmt.Errorf("source and target knowledge bases must differ")
	}
	if source.Type != target.Type {
		return fmt.Errorf("source and target knowledge bases must have the same type")
	}
	if source.EmbeddingModelID != target.EmbeddingModelID {
		return fmt.Errorf("source and target knowledge bases use different embedding models")
	}
	if operation == KBTransferMove && mode != "reuse_vectors" && mode != "reparse" {
		return fmt.Errorf("unknown move mode: %s", mode)
	}
	if (operation == KBTransferClone || mode == "reuse_vectors") && !source.SharesStoreWith(target) {
		return fmt.Errorf("source and target knowledge bases use different vector stores; use reparse mode for moves")
	}
	// A move retains file paths in place, so resolving them through another
	// storage instance would make the document unreadable, even when vectors
	// are reparsed. A clone deep-copies both source files and extracted images
	// from source storage into destination storage, so cross-backend clones are
	// supported.
	if operation == KBTransferMove {
		defaultID, defaultProvider := "", ""
		if tenant != nil {
			if tenant.DefaultStorageBackendID != nil {
				defaultID = *tenant.DefaultStorageBackendID
			}
			if tenant.StorageEngineConfig != nil {
				defaultProvider = tenant.StorageEngineConfig.DefaultProvider
			}
		}
		if !source.SharesStorageBackendWith(target, defaultID, defaultProvider) {
			return fmt.Errorf("source and target knowledge bases use different storage instances")
		}
	}
	return nil
}
