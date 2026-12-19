package wiki

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// Connector implements the datasource.Connector interface for Feishu and, with
// the same code, for Lark: the two clouds expose an identical wiki/docx/drive
// API surface. A core.Region picks the cloud — see region.go.
type Connector struct {
	region core.Region
}

// NewConnector creates a connector for the given region (RegionFeishu or RegionLark).
func NewConnector(region core.Region) *Connector {
	return &Connector{region: region}
}

// Feishu supports resumable streaming sync; the service prefers FetchStream over
// FetchAll/FetchIncremental when a connector implements StreamingConnector.
var (
	_ datasource.StreamingConnector            = (*Connector)(nil)
	_ datasource.FullStreamingConnector        = (*Connector)(nil)
	_ datasource.ItemFailureIsolatingConnector = (*Connector)(nil)
)

// IsolatesItemIngestFailures reports that the wiki connector tracks each node's
// edit time independently and can skip advancing a single failed node without
// aborting the rest of the sync.
func (c *Connector) IsolatesItemIngestFailures() bool { return true }

// Type returns the connector type identifier.
func (c *Connector) Type() string {
	return c.region.ConnectorType
}

// Validate verifies that the Feishu configuration is valid by testing connectivity.
func (c *Connector) Validate(ctx context.Context, config *types.DataSourceConfig) error {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return err
	}

	client := core.NewClient(feishuConfig)
	if err := client.Ping(ctx); err != nil {
		return fmt.Errorf("feishu connection failed: %w", err)
	}

	return nil
}

// ListResources lists Feishu Wiki resources for selection, loading the tree
// lazily one level at a time to avoid traversing the entire wiki up front.
//
//   - parentID == ""        → list all accessible wiki spaces.
//   - parentID == spaceID   → list the top-level nodes of that space.
//   - parentID == "spaceID:nodeToken" → list the direct children of that node.
//
// Eagerly recursing the whole tree here used to time out for large wikis
// (Tencent/WeKnora#1672); the recursive walk now happens only at sync time.
func (c *Connector) ListResources(
	ctx context.Context, config *types.DataSourceConfig, parentID string,
) ([]types.Resource, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, err
	}

	client := core.NewClient(feishuConfig)

	if parentID == "" {
		spaces, err := client.ListWikiSpaces(ctx)
		if err != nil {
			return nil, fmt.Errorf("list feishu wiki spaces: %w", err)
		}

		resources := make([]types.Resource, 0, len(spaces))
		accessible := make(map[string]bool, len(spaces))
		for _, space := range spaces {
			accessible[space.SpaceID] = true
			resources = append(resources, types.Resource{
				ExternalID:  space.SpaceID,
				Name:        space.Name,
				Type:        "wiki_space",
				Description: space.Description,
				URL:         c.region.WikiURL(space.SpaceID),
				HasChildren: true,
				Metadata: map[string]interface{}{
					"visibility": space.Visibility,
					"space_id":   space.SpaceID,
				},
			})
		}
		resources = append(resources, c.implicitRootResources(ctx, client, config, accessible)...)
		return resources, nil
	}

	// Lazy load: list only the direct children of the given space / node.
	spaceID, nodeToken := parseWikiResourceID(parentID)
	nodes, err := client.ListWikiNodes(ctx, spaceID, nodeToken)
	if err != nil {
		return nil, fmt.Errorf("list feishu wiki nodes under %s: %w", parentID, err)
	}

	resources := make([]types.Resource, 0, len(nodes))
	for _, node := range nodes {
		resources = append(resources, c.wikiNodeToResource(spaceID, node))
	}
	return resources, nil
}

// implicitRootResources resolves selected wiki nodes whose space is not in the
// accessible space list into top-level resources. The app may have been
// granted such a node directly (as a cloud document collaborator) without
// being a member of its wiki space, so the space listing never shows it;
// emitting the selection as a root keeps it visible and toggleable when the
// picker is reopened, without persisting a second source of truth.
func (c *Connector) implicitRootResources(
	ctx context.Context, client *core.Client, config *types.DataSourceConfig, accessible map[string]bool,
) []types.Resource {
	if config == nil || len(config.ResourceIDs) == 0 {
		return nil
	}
	out := make([]types.Resource, 0)
	seen := make(map[string]bool)
	for _, rid := range config.ResourceIDs {
		spaceID, nodeToken := parseWikiResourceID(rid)
		if spaceID == "" || nodeToken == "" || accessible[spaceID] || seen[rid] {
			continue
		}
		seen[rid] = true
		node, err := client.GetWikiNode(ctx, spaceID, nodeToken)
		if err != nil {
			logger.Warnf(ctx, "[Feishu] implicit root %s could not be resolved: %v", rid, err)
			continue
		}
		res := c.wikiNodeToResource(spaceID, node)
		res.ParentID = ""
		out = append(out, res)
	}
	return out
}

// ResolveResources turns user-supplied document links or tokens into
// selectable resources. It is the entry for nodes authorised to the app
// directly (added as a cloud document collaborator) without the app being a
// member of the node's wiki space: get_node only needs node read permission
// and node listing only needs parent-node read permission, so the selected
// node and its readable descendants both sync through the existing engine.
func (c *Connector) ResolveResources(
	ctx context.Context, config *types.DataSourceConfig, refs []string,
) ([]types.ResolvedResource, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, err
	}
	client := core.NewClient(feishuConfig)

	results := make([]types.ResolvedResource, 0, len(refs))
	seen := make(map[string]bool)
	var spaces []core.WikiSpace
	spacesLoaded := false

	fail := func(ref string, cause error) {
		code, msg := core.FeishuResolveFailure(cause)
		results = append(results, types.ResolvedResource{
			Ref:   ref,
			Error: &types.ResourceError{Code: code, Message: msg},
		})
	}

	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		parsed, perr := core.ParseFeishuDocRef(ref)
		if perr != nil {
			fail(ref, perr)
			continue
		}

		if parsed.IsSpace {
			if !spacesLoaded {
				var serr error
				spaces, serr = client.ListWikiSpaces(ctx)
				spacesLoaded = true
				if serr != nil {
					fail(ref, serr)
					continue
				}
			}
			var found *core.WikiSpace
			for i := range spaces {
				if spaces[i].SpaceID == parsed.Token {
					found = &spaces[i]
					break
				}
			}
			if found == nil {
				fail(ref, fmt.Errorf("wiki space %s permission denied for this app", parsed.Token))
				continue
			}
			if seen[found.SpaceID] {
				continue
			}
			seen[found.SpaceID] = true
			res := types.Resource{
				ExternalID:  found.SpaceID,
				Name:        found.Name,
				Type:        "wiki_space",
				Description: found.Description,
				URL:         c.region.WikiURL(found.SpaceID),
				HasChildren: true,
				Metadata: map[string]interface{}{
					"visibility": found.Visibility,
					"space_id":   found.SpaceID,
				},
			}
			results = append(results, types.ResolvedResource{Ref: ref, Resource: &res})
			continue
		}

		node, gerr := client.GetWikiNodeByToken(ctx, parsed.Token, parsed.ObjType)
		if gerr != nil {
			fail(ref, gerr)
			continue
		}
		if node.SpaceID == "" || node.NodeToken == "" {
			fail(ref, fmt.Errorf("feishu returned an incomplete node for %s", parsed.Token))
			continue
		}

		// A resolved document is a root in the picker: it may not be reachable
		// through any enumerable space, so it must not hang off one.
		res := c.wikiNodeToResource(node.SpaceID, node)
		res.ParentID = ""
		if seen[res.ExternalID] {
			continue
		}
		seen[res.ExternalID] = true
		results = append(results, types.ResolvedResource{Ref: ref, Resource: &res})
	}

	return results, nil
}

// ResolveResourceAncestors returns the resource IDs of every parent that has to
// be expanded so the lazily-loaded picker can reveal each given selection. For a
// selected node "spaceID:nodeToken" that is its space plus every intermediate
// node up the tree; the walk uses GetWikiNode (parent_node_token) and is O(depth)
// per selection, so it never re-traverses the whole wiki.
func (c *Connector) ResolveResourceAncestors(
	ctx context.Context, config *types.DataSourceConfig, resourceIDs []string,
) ([]string, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, err
	}
	client := core.NewClient(feishuConfig)

	seen := make(map[string]bool)
	ancestors := make([]string, 0)
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ancestors = append(ancestors, id)
		}
	}

	for _, rid := range resourceIDs {
		spaceID, nodeToken := parseWikiResourceID(rid)
		if spaceID == "" || nodeToken == "" {
			// A space-level selection is already a top-level node in the picker;
			// there is nothing above it to reveal.
			continue
		}

		// Walk up from the selection to the top, collecting each intermediate
		// parent. Commit spaceID and the parent chain only once the selection
		// resolves cleanly up to the space root, so a deleted node or an
		// inaccessible space never returns an unexpandable ancestor in Step 2.
		var chain []string
		current := nodeToken
		broken := false
		visited := make(map[string]bool)
		for current != "" {
			if visited[current] {
				broken = true
				break
			}
			visited[current] = true
			node, err := client.GetWikiNode(ctx, spaceID, current)
			if err != nil {
				// Best-effort: a broken path just stays collapsed, the rest of
				// the selections are still revealed.
				logger.Warnf(ctx, "[Feishu] resolve ancestors: get node %s:%s: %v", spaceID, current, err)
				broken = true
				break
			}
			if node.SpaceID != "" && node.SpaceID != spaceID {
				logger.Warnf(ctx, "[Feishu] resolve ancestors: node %s moved from space %s to %s",
					current, spaceID, node.SpaceID)
				broken = true
				break
			}
			if node.ParentNodeID == "" {
				break
			}
			chain = append(chain, makeWikiNodeResourceID(spaceID, node.ParentNodeID))
			current = node.ParentNodeID
		}
		if broken {
			continue
		}
		add(spaceID)
		for i := len(chain) - 1; i >= 0; i-- {
			add(chain[i])
		}
	}

	return ancestors, nil
}

// FetchAll performs a full sync of all documents from the specified wiki spaces.
// Defensive fallback path - the service prefers FetchStream when the connector
// implements StreamingConnector.
func (c *Connector) FetchAll(ctx context.Context, config *types.DataSourceConfig, resourceIDs []string) ([]types.FetchedItem, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, err
	}
	client := core.NewClient(feishuConfig)
	return core.FetchAllEngine(ctx, client, config, resourceIDs,
		&wikiOps{region: c.region, parseMode: feishuConfig.ParseMode})
}

// FetchIncremental performs an incremental sync by comparing node edit times
// against the previously recorded state. Defensive fallback path - the service
// prefers FetchStream. Routed through the same engine, so the #2136
// failure-doesn't-advance-cursor semantics apply here too (previously this path
// advanced the cursor before fetching, a latent #2136 bug).
func (c *Connector) FetchIncremental(ctx context.Context, config *types.DataSourceConfig, cursor *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, nil, err
	}
	client := core.NewClient(feishuConfig)
	ops := &wikiOps{region: c.region, parseMode: feishuConfig.ParseMode}
	if len(config.ResourceIDs) == 0 {
		return nil, nil, errors.New(ops.EmptyResourceIDsError())
	}
	return core.FetchIncrementalEngine(ctx, client, config, cursor, ops)
}

// FetchStream performs a resumable, memory-bounded sync. It unifies the full
// and incremental paths: with cursor == nil it fetches everything, and with a
// cursor it skips nodes whose recorded edit time is unchanged - the same
// mechanism that lets a sync which timed out mid-traversal resume from the last
// checkpoint instead of restarting (Tencent/WeKnora#2136).
//
// The per-node loop lives in the shared engine (engine.go); this shell only
// wires the wiki NodeOps adapter.
func (c *Connector) FetchStream(
	ctx context.Context, config *types.DataSourceConfig,
	cursor *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, err
	}
	client := core.NewClient(feishuConfig)
	ops := &wikiOps{region: c.region, parseMode: feishuConfig.ParseMode}
	if len(config.ResourceIDs) == 0 {
		return nil, errors.New(ops.EmptyResourceIDsError())
	}
	return core.FetchStreamEngine(ctx, client, config, cursor, h, ops)
}

// FetchFullStream refetches content without discarding the deletion baseline.
func (c *Connector) FetchFullStream(
	ctx context.Context, config *types.DataSourceConfig,
	cursor *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	feishuConfig, err := core.ParseFeishuConfig(config, c.region)
	if err != nil {
		return nil, err
	}
	client := core.NewClient(feishuConfig)
	ops := &wikiOps{region: c.region, parseMode: feishuConfig.ParseMode}
	if len(config.ResourceIDs) == 0 {
		return nil, errors.New(ops.EmptyResourceIDsError())
	}
	return core.FetchFullStreamEngine(ctx, client, config, cursor, h, ops)
}

// wikiOps adapts the wiki Connector to the generic sync engine. It carries the
// region (for URL rendering), encodes/decodes the wiki cursor wire format
// (core.FeishuCursor / space_node_times), and holds the per-run directory
// mapping state (P1): dirPaths maps node token → cleaned directory prefix
// rooted at the space's own name, so every synced space lands in a top-level
// KB folder named after the space. List builds the state for the resource
// being synced; Fetch reads it. runSync processes one resource at a time, so
// the mutation is race-free.
type wikiOps struct {
	region    core.Region
	parseMode string
	dirPaths  map[string]string
	// spacePrefixes caches spaceID → sanitized folder prefix for the run, so
	// syncing K selected spaces costs one ListWikiSpaces paging pass total
	// instead of one per space (failures cache "" and do not retry mid-run).
	spacePrefixes map[string]string
}

// spaceDirPrefix resolves the synced space's display name (sanitized) as the
// top-level KB folder for this run, cached per space for the whole run.
// An unresolved name yields "" and the documents fall back to landing at the
// KB root (pre-mirror behaviour) rather than failing the sync.
func (o *wikiOps) spaceDirPrefix(ctx context.Context, client *core.Client, spaceID string) string {
	if o.spacePrefixes == nil {
		o.spacePrefixes = make(map[string]string)
	}
	if prefix, ok := o.spacePrefixes[spaceID]; ok {
		return prefix
	}
	prefix := ""
	spaces, err := client.ListWikiSpaces(ctx)
	if err != nil {
		logger.Warnf(ctx, "[Feishu] list wiki spaces for space folder prefix %s: %v", spaceID, err)
	} else {
		for _, s := range spaces {
			if s.SpaceID == spaceID && s.Name != "" {
				prefix = core.SanitizeFileName(s.Name)
				break
			}
		}
	}
	o.spacePrefixes[spaceID] = prefix
	return prefix
}

func (o *wikiOps) List(ctx context.Context, client *core.Client, resourceID string) ([]core.WikiNode, error, error) {
	spaceID, nodeToken := parseWikiResourceID(resourceID)
	nodes, err := client.ListWikiNodesWithShortcuts(ctx, spaceID, nodeToken)
	if err != nil {
		if nodeToken != "" && errors.Is(err, datasource.ErrResourceNotFound) {
			logger.Warnf(ctx, "[Feishu] selected wiki node %s has been deleted, skipping: %v", resourceID, err)
			return nil, &core.SelectedResourceDeletedError{Token: nodeToken, Cause: err}, nil
		}
		var partial *core.PartialWikiNodeListError
		if !errors.As(err, &partial) {
			// Total listing failure: nothing usable — abort the sync.
			return nodes, nil, err
		}
		// Partial listing: nodes are still usable; the failed sub-trees are
		// surfaced via ListFailureItems, and the sync continues.
	}
	// On a partial listing the original's descendants may be missing even
	// when the original node itself is present. Keep the accessible shortcut.
	if err == nil {
		nodes = filterShortcutSubtrees(nodes)
	}
	prefix := o.spaceDirPrefix(ctx, client, spaceID)
	if prefix == "" && nodeToken != "" {
		// The app may not be able to enumerate the space at all (node-level
		// authorisation only). Use the selected root node's own title as the
		// top-level KB folder, mirroring the Drive connector's root folder name.
		for _, n := range nodes {
			if n.NodeToken == nodeToken {
				if n.Title != "" {
					prefix = core.SanitizeFileName(n.Title)
				}
				break
			}
		}
	}
	o.prepareDirPaths(nodes, prefix)
	if err != nil {
		return nodes, err, nil
	}
	return nodes, nil, nil
}

func (o *wikiOps) Token(n core.WikiNode) string   { return n.NodeToken }
func (o *wikiOps) Title(n core.WikiNode) string   { return n.Title }
func (o *wikiOps) ObjType(n core.WikiNode) string { return n.ObjType }
func (o *wikiOps) DirPath(n core.WikiNode) string { return o.dirPaths[n.NodeToken] }

// EditTime is an opaque change key including the effective destination path.
// An ancestor rename/move changes that path without touching this node's times.
// Timestamp-only legacy cursors refresh once; source_updated_at still uses
// contentEditTime and never contains the path fingerprint.
func (o *wikiOps) EditTime(n core.WikiNode) string {
	timestamp := core.DocxChangeKey(wikiNodeEditTime(n), n.ObjType, o.parseMode)
	if dir, ok := o.dirPaths[n.NodeToken]; ok {
		pathHash := sha256.Sum256([]byte(dir + "\x00" + core.SanitizeFileName(n.Title)))
		return fmt.Sprintf("%s:%x", timestamp, pathHash)
	}
	return timestamp
}

func wikiNodeEditTime(n core.WikiNode) string {
	obj, objErr := strconv.ParseInt(n.ObjEditTime, 10, 64)
	node, nodeErr := strconv.ParseInt(n.NodeEditTime, 10, 64)
	switch {
	case objErr != nil && nodeErr != nil:
		return n.ObjEditTime
	case objErr != nil:
		return n.NodeEditTime
	case nodeErr != nil:
		return n.ObjEditTime
	case node > obj:
		return n.NodeEditTime
	default:
		return n.ObjEditTime
	}
}

func (o *wikiOps) Fetch(
	ctx context.Context, client *core.Client, n core.WikiNode, resourceID string,
) ([]*types.FetchedItem, error) {
	spaceID, _ := parseWikiResourceID(resourceID)
	if n.SpaceID != "" {
		spaceID = n.SpaceID
	}
	items, err := fetchNodeContent(ctx, client, n, spaceID, resourceID, o.region, o.parseMode)
	if err != nil {
		return nil, err
	}
	// P1 directory mapping: prefix the FileName with the node's cleaned
	// directory path so ingestion derives the KB folder_path from it.
	qualifyItemFileNames(items, o.dirPaths[n.NodeToken])
	return items, nil
}

// ConfirmDeleted asks Feishu whether a node missing from the listing is really
// gone. The node listing is permission-filtered: a node the app lost read
// access to (or that was moved out of the synced subtree) disappears from the
// listing while the document still exists, so absence alone must not delete
// its knowledge.
func (o *wikiOps) ConfirmDeleted(
	ctx context.Context, client *core.Client, resourceID string, token string,
) (bool, error) {
	spaceID, _ := parseWikiResourceID(resourceID)
	node, err := client.GetWikiNode(ctx, spaceID, token)
	if err == nil && node.NodeToken != "" {
		logger.Infof(ctx,
			"[Feishu] node %s (%s) is no longer listed but still exists; keeping it",
			token, resourceID)
		return false, nil
	}
	if errors.Is(err, datasource.ErrResourceNotFound) {
		return true, nil
	}
	if core.IsFeishuPermissionDenied(err) {
		logger.Infof(ctx,
			"[Feishu] node %s (%s) is no longer listed and no longer readable; keeping it",
			token, resourceID)
		return false, nil
	}
	if err == nil {
		// Empty node payload: treat as still present rather than deleting.
		return false, nil
	}
	return false, err
}

func (o *wikiOps) ListFailureItems(resourceID string, partial error) []types.FetchedItem {
	spaceID, _ := parseWikiResourceID(resourceID)
	var pe *core.PartialWikiNodeListError
	if errors.As(partial, &pe) {
		return appendWikiNodeListFailureItems(nil, spaceID, resourceID, pe.Failures)
	}
	return nil
}

func (o *wikiOps) ResourceNoun() string { return "nodes" }
func (o *wikiOps) EmptyResourceIDsError() string {
	return "no resource IDs (wiki space IDs or wiki node IDs) configured"
}
func (o *wikiOps) LogTag() string { return "[Feishu]" }

func (o *wikiOps) DecodeCursorTimes(m map[string]interface{}) map[string]map[string]string {
	var prev core.FeishuCursor
	b, _ := json.Marshal(m)
	_ = json.Unmarshal(b, &prev)
	return prev.SpaceNodeTimes
}

func (o *wikiOps) EncodeCursor(times map[string]map[string]string, lastSync time.Time) *types.SyncCursor {
	fc := core.FeishuCursor{LastSyncTime: lastSync, SpaceNodeTimes: times}
	m := make(map[string]interface{})
	b, _ := json.Marshal(fc)
	_ = json.Unmarshal(b, &m)
	return &types.SyncCursor{LastSyncTime: lastSync, ConnectorCursor: m}
}

func appendWikiNodeListFailureItems(items []types.FetchedItem, spaceID string, resourceID string, failures []core.WikiNodeListFailure) []types.FetchedItem {
	for _, failure := range failures {
		node := failure.Node
		nodeSpaceID := node.SpaceID
		if nodeSpaceID == "" {
			nodeSpaceID = spaceID
		}
		title := node.Title
		if title == "" {
			title = node.NodeToken
		}
		items = append(items, types.FetchedItem{
			ExternalID:       node.NodeToken,
			Title:            title,
			SourceResourceID: resourceID,
			Metadata: core.FeishuErrorItemMeta(failure.Err, map[string]string{
				"channel":       types.ChannelFeishu,
				"node_token":    node.NodeToken,
				"space_id":      nodeSpaceID,
				"failure_stage": "list_children",
			}),
		})
	}
	return items
}

// fetchNodeContent fetches the content of a single wiki node and converts it to a
// slice of FetchedItems. For docx nodes it fans out into a main Markdown document
// plus optional attachment sub-items. Dispatches to different retrieval strategies
// based on obj_type:
//   - docx       → blocks API (Markdown) with export fallback; may return attachments
//   - doc/sheet/bitable → export API → binary file
//   - file       → drive download → original file (PDF/Word/image/etc.)
//   - mindnote   → Skip (no API)
//   - slides     → Skip (no API)
func fetchNodeContent(
	ctx context.Context, client *core.Client, node core.WikiNode,
	spaceID string, resourceID string, region core.Region, parseMode string,
) ([]*types.FetchedItem, error) {
	if !core.IsSupportedDocType(node.ObjType) {
		return nil, nil
	}

	editTime := contentEditTime(node)
	createTime := contentCreateTime(node)
	baseMeta := map[string]string{
		"obj_token":  node.ObjToken,
		"obj_type":   node.ObjType,
		"node_token": node.NodeToken,
		"space_id":   spaceID,
		"creator":    node.Creator,
		"owner":      node.Owner,
		"channel":    types.ChannelFeishu,
	}

	switch node.ObjType {
	case "docx":
		return core.FetchDocxWithBlocks(ctx, client, core.DocxFetchInput{
			DocToken:   node.NodeToken,
			ObjToken:   node.ObjToken,
			Title:      node.Title,
			URL:        region.WikiURL(node.NodeToken),
			ResourceID: resourceID,
			EditTime:   editTime,
			CreateTime: createTime,
			ParseMode:  parseMode,
			BaseMeta:   baseMeta,
		})
	case "doc", "sheet", "bitable":
		item, err := fetchViaExport(ctx, client, node, resourceID, editTime, baseMeta, region)
		if err != nil {
			return nil, err
		}
		item.CreatedAt = createTime
		return []*types.FetchedItem{item}, nil
	case "file":
		item, err := fetchDriveFile(ctx, client, node, resourceID, editTime, baseMeta, region)
		if err != nil {
			return nil, err
		}
		item.CreatedAt = createTime
		return []*types.FetchedItem{item}, nil
	default:
		return nil, nil
	}
}

// fetchViaExport exports a doc/sheet/bitable node via the async export API and
// returns a single FetchedItem containing the exported binary.
func fetchViaExport(ctx context.Context, client *core.Client, node core.WikiNode, resourceID string, editTime time.Time, baseMeta map[string]string, region core.Region) (*types.FetchedItem, error) {
	// Export as a file via the async export API
	data, fileName, err := client.ExportAndDownload(ctx, node.ObjToken, node.ObjType)
	if err != nil {
		return nil, fmt.Errorf("export %s (%s): %w", node.Title, node.ObjType, err)
	}

	// Ensure a reasonable file name with correct extension
	ext := core.ExportFileExtToSuffix[core.ObjTypeToExportFileExtension[node.ObjType]]
	if fileName == "" {
		fileName = core.SanitizeFileName(node.Title) + ext
	} else if !strings.HasSuffix(strings.ToLower(fileName), ext) {
		// Feishu often returns the doc title without extension - append it
		fileName = core.SanitizeFileName(fileName) + ext
	}

	return &types.FetchedItem{
		ExternalID:       node.NodeToken,
		Title:            node.Title,
		Content:          data,
		ContentType:      "application/octet-stream",
		FileName:         fileName,
		URL:              region.WikiURL(node.NodeToken),
		UpdatedAt:        editTime,
		SourceResourceID: resourceID,
		Metadata:         baseMeta,
	}, nil
}

// fetchDriveFile downloads an original uploaded file from Drive and returns a
// single FetchedItem containing the raw bytes.
func fetchDriveFile(ctx context.Context, client *core.Client, node core.WikiNode, resourceID string, editTime time.Time, baseMeta map[string]string, region core.Region) (*types.FetchedItem, error) {
	// Download the original uploaded file from Drive
	data, err := client.DownloadDriveFile(ctx, node.ObjToken)
	if err != nil {
		return nil, fmt.Errorf("download file %s (%s): %w", node.Title, node.ObjToken, err)
	}

	// Use the node title as file name; it usually preserves the original extension
	fileName := core.SanitizeFileName(node.Title)
	if fileName == "" {
		fileName = node.ObjToken
	}

	return &types.FetchedItem{
		ExternalID:       node.NodeToken,
		Title:            node.Title,
		Content:          data,
		ContentType:      "application/octet-stream",
		FileName:         fileName,
		URL:              region.WikiURL(node.NodeToken),
		UpdatedAt:        editTime,
		SourceResourceID: resourceID,
		Metadata:         baseMeta,
	}, nil
}

// contentEditTime is the document's last content edit time (obj_edit_time),
// falling back to the node attribute edit time when Feishu omits it. It is
// what ingestion persists as source_updated_at; NodeEditTime alone would move
// on a rename or a move in the tree without any content change.
func contentEditTime(node core.WikiNode) time.Time {
	if t := core.ParseFeishuTimestamp(node.ObjEditTime); !t.IsZero() {
		return t
	}
	return core.ParseFeishuTimestamp(node.NodeEditTime)
}

// contentCreateTime is the document creation time (obj_create_time), falling
// back to the node creation time. Persisted as source_created_at.
func contentCreateTime(node core.WikiNode) time.Time {
	if t := core.ParseFeishuTimestamp(node.ObjCreateTime); !t.IsZero() {
		return t
	}
	return core.ParseFeishuTimestamp(node.NodeCreateTime)
}

// --- Helper functions ---

func makeWikiNodeResourceID(spaceID, nodeToken string) string {
	return spaceID + core.FeishuWikiNodeResourceSeparator + nodeToken
}

func parseWikiResourceID(resourceID string) (spaceID string, nodeToken string) {
	spaceID, nodeToken, _ = strings.Cut(resourceID, core.FeishuWikiNodeResourceSeparator)
	return spaceID, nodeToken
}

func (c *Connector) wikiNodeToResource(spaceID string, node core.WikiNode) types.Resource {
	parentID := spaceID
	if node.ParentNodeID != "" {
		parentID = makeWikiNodeResourceID(spaceID, node.ParentNodeID)
	}

	name := node.Title
	if name == "" {
		name = node.NodeToken
	}

	modifiedAt := core.ParseFeishuTimestamp(node.ObjEditTime)
	if modifiedAt.IsZero() {
		modifiedAt = core.ParseFeishuTimestamp(node.NodeEditTime)
	}

	return types.Resource{
		ExternalID:  makeWikiNodeResourceID(spaceID, node.NodeToken),
		Name:        name,
		Type:        "wiki_node",
		URL:         c.region.WikiURL(node.NodeToken),
		ParentID:    parentID,
		HasChildren: node.HasChild,
		ModifiedAt:  modifiedAt,
		Metadata: map[string]interface{}{
			"space_id":   spaceID,
			"node_token": node.NodeToken,
			"obj_token":  node.ObjToken,
			"obj_type":   node.ObjType,
		},
	}
}
