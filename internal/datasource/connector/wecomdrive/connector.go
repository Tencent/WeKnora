package wecomdrive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Connector reads files through WeCom's application-scoped Drive API.
type Connector struct{ makeClient func(config) *client }

var (
	_ datasource.FullStreamingConnector        = (*Connector)(nil)
	_ datasource.ItemFailureIsolatingConnector = (*Connector)(nil)
)

// NewConnector creates a WeCom Drive connector.
func NewConnector() *Connector { return &Connector{makeClient: newClient} }

// Type returns the registry key.
func (*Connector) Type() string { return types.ConnectorTypeWecomDrive }

// IsolatesItemIngestFailures keeps individual failures unacknowledged for retry.
func (*Connector) IsolatesItemIngestFailures() bool { return true }

// Validate verifies credentials and access to the configured space.
func (c *Connector) Validate(ctx context.Context, ds *types.DataSourceConfig) error {
	cfg, err := parseConfig(ds)
	if err != nil {
		return err
	}
	cl := c.makeClient(cfg)
	defer cl.close()
	_, err = cl.spaceName(ctx)
	return err
}

// ListResources lists the configured space or one folder level.
func (c *Connector) ListResources(
	ctx context.Context, ds *types.DataSourceConfig, parent string,
) ([]types.Resource, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	cl := c.makeClient(cfg)
	defer cl.close()
	if parent == "" {
		name, err := cl.spaceName(ctx)
		if err != nil {
			return nil, err
		}
		return []types.Resource{{ExternalID: cfg.spaceID, Name: name, Type: "space", HasChildren: true}}, nil
	}
	if !validResource(parent, cfg.spaceID) {
		return nil, datasource.ErrInvalidConfig
	}
	files, err := cl.list(ctx, path.Base(parent))
	if err != nil {
		return nil, err
	}
	resources := make([]types.Resource, 0, len(files))
	for _, f := range files {
		if !supported(f) {
			continue
		}
		kind := "file"
		if f.Type == 1 {
			kind = "folder"
		}
		resources = append(resources, types.Resource{
			ExternalID: parent + "/" + f.ID, ParentID: parent, Name: f.Name, Type: kind,
			HasChildren: f.Type == 1, ModifiedAt: time.Unix(f.Modified, 0).UTC(),
		})
	}
	return resources, nil
}

// ResolveResourceAncestors restores picker expansion without network requests.
func (*Connector) ResolveResourceAncestors(
	_ context.Context, ds *types.DataSourceConfig, ids []string,
) ([]string, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validResource(id, cfg.spaceID) {
			return nil, datasource.ErrInvalidConfig
		}
		for id != cfg.spaceID {
			id = path.Dir(id)
			seen[id] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func supported(f fileInfo) bool {
	return f.Status == 1 && (f.Type == 1 || f.Type == 2 && utils.IsSupportedImportExtension(path.Ext(f.Name)))
}

type collector struct{ items []types.FetchedItem }

func (h *collector) Emit(_ context.Context, item types.FetchedItem) error {
	h.items = append(h.items, item)
	return nil
}
func (*collector) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

// FetchAll collects the selected ordinary files.
func (c *Connector) FetchAll(
	ctx context.Context, ds *types.DataSourceConfig, ids []string,
) ([]types.FetchedItem, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	copyDS := *ds
	copyDS.ResourceIDs = ids
	items, _, err := c.FetchIncremental(ctx, &copyDS, nil)
	return items, err
}

// FetchIncremental collects changed files with their acknowledged cursor.
func (c *Connector) FetchIncremental(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	h := &collector{}
	next, err := c.FetchStream(ctx, ds, old, h)
	return h.items, next, err
}

// FetchStream downloads and acknowledges one changed file at a time.
func (c *Connector) FetchStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return c.fetch(ctx, ds, old, h, false)
}

// FetchFullStream downloads all selected files regardless of their fingerprints.
func (c *Connector) FetchFullStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return c.fetch(ctx, ds, old, h, true)
}

type cursorState struct {
	Scope string            `json:"scope"`
	Files map[string]string `json:"files"`
}

func (c *Connector) fetch(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler, full bool,
) (*types.SyncCursor, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	cl := c.makeClient(cfg)
	defer cl.close()
	name, err := cl.spaceName(ctx)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(cfg.corpID + "\x00" + cfg.spaceID))
	scope := hex.EncodeToString(sum[:])
	cur := cursorState{Scope: scope, Files: map[string]string{}}
	if old != nil {
		data, err := json.Marshal(old.ConnectorCursor)
		if err != nil || json.Unmarshal(data, &cur) != nil || cur.Files == nil || cur.Scope != scope {
			return nil, fmt.Errorf("%w: invalid WeCom cursor scope; start a fresh sync", datasource.ErrInvalidConfig)
		}
	}
	pending := 0
	checkpoint := func() (*types.SyncCursor, error) {
		// Clone the map so a handler cannot observe later progress through it.
		files := make(map[string]string, len(cur.Files))
		for id, fp := range cur.Files {
			files[id] = fp
		}
		next := &types.SyncCursor{
			LastSyncTime: time.Now().UTC(), ConnectorCursor: map[string]interface{}{"scope": scope, "files": files},
		}
		err := h.Checkpoint(ctx, next)
		if err == nil {
			pending = 0
		}
		return next, err
	}
	selected := ds.ResourceIDs
	if len(selected) == 0 {
		selected = []string{cfg.spaceID}
	}
	intersects := func(id string, directory bool) bool {
		for _, root := range selected {
			if id == root || strings.HasPrefix(id, root+"/") || directory && strings.HasPrefix(root, id+"/") {
				return true
			}
		}
		return false
	}
	type folder struct {
		id, display string
		depth       int
	}
	stack := []folder{{cfg.spaceID, name, 0}}
	visited := map[string]bool{}
	seenFiles := map[string]bool{}
	foundSelections := map[string]bool{cfg.spaceID: true}
	count := 0
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if dir.depth >= 128 || visited[path.Base(dir.id)] {
			return nil, fmt.Errorf("%w: cyclic or excessively deep WeCom folder tree", datasource.ErrFetchFailed)
		}
		visited[path.Base(dir.id)] = true
		files, err := cl.list(ctx, path.Base(dir.id))
		if err != nil {
			if pending > 0 && ctx.Err() == nil {
				_, checkpointErr := checkpoint()
				return nil, errors.Join(err, checkpointErr)
			}
			return nil, err
		}
		count += len(files)
		if count > 1000000 {
			return nil, fmt.Errorf("%w: WeCom traversal limit exceeded", datasource.ErrFetchFailed)
		}
		for _, f := range files {
			id := dir.id + "/" + f.ID
			if !supported(f) || !intersects(id, f.Type == 1) {
				continue
			}
			foundSelections[id] = true
			if f.Type == 1 {
				stack = append(stack, folder{id, dir.display + "/" + f.Name, dir.depth + 1})
				continue
			}
			if seenFiles[f.ID] {
				continue
			}
			seenFiles[f.ID] = true
			fp := fmt.Sprintf("%d:%d:%s:%s", f.Modified, f.Size, f.SHA, dir.display+"/"+f.Name)
			if !full && cur.Files[f.ID] == fp {
				datasource.RecordUnchangedItem(h)
				continue
			}
			item := types.FetchedItem{
				RetryOnFailure: true, ExternalID: "wecom_drive:" + scope + ":" + f.ID,
				Title: dir.display + "/" + f.Name, FileName: f.Name,
				UpdatedAt: time.Unix(f.Modified, 0).UTC(), CreatedAt: time.Unix(f.Created, 0).UTC(),
				SourceResourceID: cfg.spaceID,
				Metadata: map[string]string{
					"channel": types.ChannelWecomDrive, "source_type": types.ConnectorTypeWecomDrive,
					"wecom_space_id": cfg.spaceID, "wecom_file_id": f.ID, "wecom_path": dir.display + "/" + f.Name,
				},
			}
			body, fetchErr := cl.download(ctx, f)
			if fetchErr != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if errors.Is(fetchErr, datasource.ErrInvalidCredentials) {
					return nil, fetchErr
				}
				item.Metadata["error"] = "Failed to download WeCom Drive file; check access and file size, then retry"
				item.Metadata["error_reason"] = item.Metadata["error"]
			} else {
				item.Content = body
				item.ContentType = http.DetectContentType(body)
			}
			emitErr := h.Emit(ctx, item)
			if emitErr != nil && !errors.Is(emitErr, datasource.ErrItemIngestFailed) {
				return nil, emitErr
			}
			if fetchErr == nil && emitErr == nil {
				cur.Files[f.ID] = fp
			} else {
				delete(cur.Files, f.ID)
			}
			pending++
			if pending >= 50 {
				if _, err := checkpoint(); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, id := range selected {
		if !foundSelections[id] {
			return nil, fmt.Errorf("%w: reload missing WeCom resource selection", datasource.ErrResourceNotFound)
		}
	}
	// This connector does not infer deletions: an absent file is retained locally.
	return checkpoint()
}
