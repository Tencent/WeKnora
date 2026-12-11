package tapd

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

var (
	_ datasource.Connector                     = (*Connector)(nil)
	_ datasource.FullStreamingConnector        = (*Connector)(nil)
	_ datasource.ItemFailureIsolatingConnector = (*Connector)(nil)
)

// Connector keeps no credentials or sync state between data sources.
type Connector struct{}

// NewConnector creates a TAPD data source connector.
func NewConnector() *Connector { return &Connector{} }

// Type returns the registered connector type.
func (*Connector) Type() string { return types.ConnectorTypeTAPD }

// IsolatesItemIngestFailures reports that TAPD tracks every item's fingerprint
// independently, so one failed page does not block the rest of the project.
func (*Connector) IsolatesItemIngestFailures() bool { return true }

// Validate verifies credentials and that the account can reach at least one
// TAPD project. It performs a single API call.
func (*Connector) Validate(ctx context.Context, ds *types.DataSourceConfig) error {
	cfg, err := parseConfig(ds)
	if err != nil {
		return err
	}
	for _, raw := range ds.ResourceIDs {
		if _, err := parseResourceRef(raw); err != nil {
			return err
		}
	}
	c := newClient(cfg)
	defer c.close()
	projects, err := c.listWorkspaces(ctx)
	if err != nil {
		return err
	}
	if len(projects) == 0 {
		return fmt.Errorf(
			"%w: the TAPD account can access no projects; check the API account permissions, nick, or company_id",
			datasource.ErrInvalidCredentials,
		)
	}
	return nil
}

// ListResources exposes the TAPD project tree:
//
//	""                      -> projects
//	ws:<id>                 -> Wiki / 需求 / 缺陷 / 任务 / 项目文档
//	ws:<id>:wiki            -> root wiki nodes
//	ws:<id>:wiki:<wiki_id>  -> child wiki nodes
func (*Connector) ListResources(
	ctx context.Context, ds *types.DataSourceConfig, parentID string,
) ([]types.Resource, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	c := newClient(cfg)
	defer c.close()

	if strings.TrimSpace(parentID) == "" {
		projects, err := c.listWorkspaces(ctx)
		if err != nil {
			return nil, err
		}
		resources := make([]types.Resource, 0, len(projects))
		for _, project := range projects {
			resources = append(resources, types.Resource{
				ExternalID:  projectResourceID(project.ID),
				Name:        project.Name,
				Type:        kindProject,
				HasChildren: true,
			})
		}
		return resources, nil
	}

	ref, err := parseResourceRef(parentID)
	if err != nil {
		return nil, err
	}
	switch ref.Kind {
	case kindProject:
		return moduleResources(ref.WorkspaceID), nil
	case kindWiki:
		parent := ref.WikiID
		if parent == "" {
			parent = "0"
		}
		var resources []types.Resource
		err := c.listWikis(ctx, ref.WorkspaceID, parent, timeZero(), wikiMetaFields, func(node wiki) error {
			resources = append(resources, types.Resource{
				ExternalID:  wikiNodeResourceID(ref.WorkspaceID, node.ID),
				Name:        node.Name,
				Type:        "document",
				URL:         wikiWebURL(cfg.baseURL, ref.WorkspaceID, node.ID),
				ParentID:    parentID,
				HasChildren: true,
				ModifiedAt:  parseTAPDTime(node.Modified),
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
		return resources, nil
	default:
		return nil, nil
	}
}

func moduleResources(workspaceID string) []types.Resource {
	projectID := projectResourceID(workspaceID)
	return []types.Resource{
		{
			ExternalID:  moduleResourceID(workspaceID, kindWiki),
			Name:        "Wiki 文档",
			Type:        "wiki",
			ParentID:    projectID,
			HasChildren: true,
		},
		{
			ExternalID: moduleResourceID(workspaceID, kindStories),
			Name:       "需求",
			Type:       "workitems",
			ParentID:   projectID,
		},
		{
			ExternalID: moduleResourceID(workspaceID, kindBugs),
			Name:       "缺陷",
			Type:       "workitems",
			ParentID:   projectID,
		},
		{
			ExternalID: moduleResourceID(workspaceID, kindTasks),
			Name:       "任务",
			Type:       "workitems",
			ParentID:   projectID,
		},
		{
			ExternalID: moduleResourceID(workspaceID, kindDocuments),
			Name:       "项目文档",
			Type:       "documents",
			ParentID:   projectID,
		},
	}
}

// ResolveResourceAncestors walks the parent_wiki_id chain so a lazily loaded
// picker can reveal deep selections.
func (*Connector) ResolveResourceAncestors(
	ctx context.Context, ds *types.DataSourceConfig, resourceIDs []string,
) ([]string, error) {
	if len(resourceIDs) == 0 {
		return nil, nil
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	c := newClient(cfg)
	defer c.close()

	ancestors := map[string]bool{}
	parentCache := map[string]string{}
	for _, raw := range resourceIDs {
		ref, err := parseResourceRef(raw)
		if err != nil {
			continue
		}
		ancestors[projectResourceID(ref.WorkspaceID)] = true
		if ref.Kind == kindProject {
			continue
		}
		if ref.Kind == kindWiki {
			ancestors[moduleResourceID(ref.WorkspaceID, kindWiki)] = true
		}
		if ref.Kind != kindWiki || ref.WikiID == "" {
			continue
		}
		current := ref.WikiID
		for depth := 0; depth < 64; depth++ {
			key := ref.WorkspaceID + ":" + current
			parent, cached := parentCache[key]
			if !cached {
				node, err := c.getWiki(ctx, ref.WorkspaceID, current, wikiNameFields)
				if err != nil {
					break
				}
				parent = node.ParentWikiID
				parentCache[key] = parent
			}
			if parent == "" || parent == "0" {
				break
			}
			ancestors[wikiNodeResourceID(ref.WorkspaceID, parent)] = true
			current = parent
		}
	}
	out := make([]string, 0, len(ancestors))
	for id := range ancestors {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

type collector struct{ items []types.FetchedItem }

func (h *collector) Emit(_ context.Context, item types.FetchedItem) error {
	h.items = append(h.items, item)
	return nil
}

func (*collector) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

// FetchAll collects a fresh sync of the selected resources.
func (c *Connector) FetchAll(
	ctx context.Context, ds *types.DataSourceConfig, ids []string,
) ([]types.FetchedItem, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	configCopy := *ds
	configCopy.ResourceIDs = ids
	items, _, err := c.FetchIncremental(ctx, &configCopy, nil)
	return items, err
}

// FetchIncremental collects changed items and deletions using the old cursor.
func (c *Connector) FetchIncremental(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	h := &collector{}
	next, err := c.FetchStream(ctx, ds, old, h)
	return h.items, next, err
}

// FetchStream walks changed TAPD content and checkpoints resumable progress.
func (c *Connector) FetchStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return c.runSync(ctx, ds, old, h, false)
}

// FetchFullStream re-fetches all content while retaining the previous inventory
// as the deletion baseline.
func (c *Connector) FetchFullStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return c.runSync(ctx, ds, old, h, true)
}

// timeZero avoids importing time in this file for one call site.
func timeZero() time.Time { return time.Time{} }
