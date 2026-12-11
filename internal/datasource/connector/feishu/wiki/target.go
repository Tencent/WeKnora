package wiki

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

// maxWikiTargetDepth bounds the parent-chain walk used to confirm that a node
// belongs to a selected target. Wiki trees are shallow; a chain longer than this
// is a malformed provider response, not a legitimate hierarchy.
const maxWikiTargetDepth = 64

var _ datasource.ResourceTargetResolver = (*Connector)(nil)

// ResolveResourceTargets resolves the wiki targets a user explicitly named.
//
// Two mutually exclusive modes are supported:
//   - req.Input: a pasted wiki space/node link or bare token. Only that target is
//     read (one space-detail or node-detail request); nothing is enumerated.
//   - req.ResourceIDs: saved resource IDs restored while editing. Each ID is
//     re-validated individually and unavailable IDs are reported back with their
//     original ID instead of being dropped.
//
// The platform-managed Feishu app is a tenant-wide identity, so resolving a
// target proves the application can read it — not that the requesting user
// personally can. Callers must not present this as user-level permission
// isolation.
func (c *Connector) ResolveResourceTargets(
	ctx context.Context,
	config *types.DataSourceConfig,
	req types.ResourceTargetRequest,
) (*types.ResourceTargetResolution, error) {
	if config == nil {
		return nil, datasource.ErrInvalidConfig
	}
	if !config.UsesSystemFeishu(c.region.ConnectorType) {
		return nil, datasource.ErrResourceTargetModeUnsupported
	}
	input := strings.TrimSpace(req.Input)
	hasInput := input != ""
	hasIDs := len(req.ResourceIDs) > 0
	if hasInput == hasIDs {
		return nil, datasource.ErrResourceTargetQueryAmbiguous
	}
	// Bound both modes here, not only in the HTTP handler, so a direct service
	// or connector call cannot submit an unbounded batch.
	if len(input) > datasource.MaxResolveResourceInputLength ||
		len(req.ResourceIDs) > datasource.MaxResolveResourceTargets {
		return nil, &datasource.ResourceTargetError{
			Reason: "invalid",
			Err:    datasource.ErrResourceTargetInvalid,
		}
	}

	feishuConfig, err := c.parseConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	client := core.NewClient(feishuConfig)

	if hasInput {
		return c.resolveSingleTarget(ctx, client, input)
	}
	return c.resolveSavedTargets(ctx, client, req.ResourceIDs)
}

func (c *Connector) resolveSingleTarget(
	ctx context.Context, client *core.Client, input string,
) (*types.ResourceTargetResolution, error) {
	target, err := core.ParseWikiTarget(input)
	if err != nil {
		return nil, &datasource.ResourceTargetError{
			Reason: "invalid",
			Err:    fmt.Errorf("%w: %v", datasource.ErrResourceTargetInvalid, err),
		}
	}
	// A link from the other cloud can never resolve here (and the mainland
	// platform app is never valid on Lark), so reject it before any request.
	if target.Cloud != "" && target.Cloud != cloudOf(c.region) {
		return nil, &datasource.ResourceTargetError{
			Reason: "invalid",
			Err:    fmt.Errorf("%w: link belongs to another cloud", datasource.ErrResourceTargetInvalid),
		}
	}
	resolved, err := client.ResolveWikiTarget(ctx, target)
	if err != nil {
		return nil, mapWikiResolveError(err)
	}
	return &types.ResourceTargetResolution{
		Resources: []types.Resource{c.resolvedTargetResource(resolved)},
	}, nil
}

func (c *Connector) resolveSavedTargets(
	ctx context.Context, client *core.Client, resourceIDs []string,
) (*types.ResourceTargetResolution, error) {
	if len(resourceIDs) > datasource.MaxResolveResourceTargets {
		return nil, &datasource.ResourceTargetError{
			Reason: "invalid",
			Err:    datasource.ErrResourceTargetInvalid,
		}
	}

	resolution := &types.ResourceTargetResolution{Resources: []types.Resource{}}
	seen := make(map[string]bool, len(resourceIDs))
	for _, resourceID := range resourceIDs {
		resourceID = strings.TrimSpace(resourceID)
		if resourceID == "" || seen[resourceID] {
			continue
		}
		seen[resourceID] = true

		resource, err := c.resolveSavedTarget(ctx, client, resourceID)
		if err != nil {
			reason := datasource.ResourceTargetReason(err)
			if reason == "" {
				// A provider/transport failure is not a verdict about the target:
				// fail the request instead of reporting the selection as gone.
				return nil, err
			}
			resolution.Unresolved = append(resolution.Unresolved, types.UnresolvedResourceTarget{
				ResourceID: resourceID,
				Reason:     reason,
			})
			continue
		}
		resolution.Resources = append(resolution.Resources, resource)
	}
	return resolution, nil
}

// resolveSavedTarget re-validates one persisted resource ID.
//
// Space-level IDs are space_ids; node-level IDs are "spaceID:nodeToken". Both
// are verified against the provider so a stale ID (deleted target, access
// revoked) is reported rather than silently kept.
func (c *Connector) resolveSavedTarget(
	ctx context.Context, client *core.Client, resourceID string,
) (types.Resource, error) {
	spaceID, nodeToken := parseWikiResourceID(resourceID)
	if spaceID == "" {
		return types.Resource{}, &datasource.ResourceTargetError{
			Reason: "invalid",
			Err:    datasource.ErrResourceTargetInvalid,
		}
	}
	if nodeToken == "" {
		space, err := client.GetWikiSpace(ctx, spaceID)
		if err != nil {
			return types.Resource{}, mapWikiResolveError(err)
		}
		return c.wikiSpaceToScopedResource(space), nil
	}
	node, err := client.GetWikiNodeInSpace(ctx, spaceID, nodeToken)
	if err != nil {
		return types.Resource{}, mapWikiResolveError(err)
	}
	return c.scopedWikiNodeResource(spaceID, node), nil
}

func (c *Connector) resolvedTargetResource(t core.ResolvedWikiTarget) types.Resource {
	if t.Kind == core.WikiTargetSpace {
		return c.wikiSpaceToScopedResource(t.Space)
	}
	return c.scopedWikiNodeResource(t.Node.SpaceID, t.Node)
}

func (c *Connector) wikiSpaceToScopedResource(space core.WikiSpace) types.Resource {
	name := space.Name
	if name == "" {
		name = space.SpaceID
	}
	return types.Resource{
		ExternalID:  space.SpaceID,
		Name:        name,
		Type:        "wiki_space",
		Description: space.Description,
		URL:         c.region.WikiURL(space.SpaceID),
		HasChildren: true,
		ScopeType:   core.WikiTargetSpace,
		Metadata: map[string]interface{}{
			"visibility": space.Visibility,
			"space_id":   space.SpaceID,
		},
	}
}

func (c *Connector) scopedWikiNodeResource(spaceID string, node core.WikiNode) types.Resource {
	resource := c.wikiNodeToResource(spaceID, node)
	resource.ScopeType = core.WikiTargetNode
	return resource
}

// mapWikiResolveError converts a provider failure into the safe, stable reasons
// the API exposes. Anything unrecognised keeps its cause but reports "unknown".
func mapWikiResolveError(err error) error {
	if err == nil {
		return nil
	}
	reason := "unknown"
	switch {
	case core.IsInvalidWikiTarget(err), errors.Is(err, context.Canceled):
		reason = "invalid"
	case errors.Is(err, core.ErrNotFound), errors.Is(err, core.ErrPermission),
		errors.Is(err, core.ErrAppScope), errors.Is(err, core.ErrUserScope):
		reason = "forbidden"
	}
	// An unconfirmed provider identity is not a verdict about the target: the
	// target may exist and be readable, but the provider answered inconsistently.
	// Report it as an upstream failure (503) instead of "forbidden" or "invalid".
	if errors.Is(err, core.ErrWikiIdentityUnconfirmed) {
		return fmt.Errorf("%w: %w", core.ErrWikiIdentityUnconfirmed, err)
	}
	sentinel := datasource.ErrResourceTargetUnavailable
	if reason == "invalid" {
		sentinel = datasource.ErrResourceTargetInvalid
	}
	return &datasource.ResourceTargetError{
		Reason: reason,
		Err:    fmt.Errorf("%w: %v", sentinel, err),
	}
}

// cloudOf reports which cloud a connector region reads from.
func cloudOf(region core.Region) string {
	switch region.ConnectorType {
	case types.ConnectorTypeLark, types.ConnectorTypeLarkDrive:
		return core.WikiCloudLark
	default:
		return core.WikiCloudFeishu
	}
}
