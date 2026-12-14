// Package wecomdrive reads the authorized user's WeCom Drive via the
// read-only operations used by WecomTeam/wecom-cli.
package wecomdrive

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Connector creates an isolated WeCom client for each operation.
type Connector struct {
	newClient func(string, string) *client
}

var _ datasource.ItemFailureIsolatingConnector = (*Connector)(nil)

// NewConnector constructs a WeCom Drive connector.
func NewConnector() *Connector { return &Connector{newClient: newClient} }

// Type identifies the connector in data source configs.
func (*Connector) Type() string { return types.ConnectorTypeWecomDrive }

// IsolatesItemIngestFailures indicates that each file has its own cursor entry.
func (*Connector) IsolatesItemIngestFailures() bool { return true }

func (c *Connector) connect(cfg *types.DataSourceConfig) (*client, error) {
	if cfg == nil {
		return nil, datasource.ErrInvalidConfig
	}
	id, _ := cfg.Credentials["bot_id"].(string)
	secret, _ := cfg.Credentials["bot_secret"].(string)
	id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
	if id == "" || secret == "" {
		return nil, fmt.Errorf("%w: WeCom Bot ID and Secret are required", datasource.ErrInvalidCredentials)
	}
	return c.newClient(id, secret), nil
}

// ValidateCredentials checks bot authentication and the Drive grant before selection.
func (c *Connector) ValidateCredentials(ctx context.Context, cfg *types.DataSourceConfig) error {
	api, err := c.connect(cfg)
	if err != nil {
		return err
	}
	defer api.http.CloseIdleConnections()
	params := map[string]any{"scope": "recent_files", "limit": 1}
	if err := api.call(ctx, "/disk/files/list", params, &struct{}{}); err != nil {
		return fmt.Errorf("check WeCom bot credentials and Drive authorization: %w", err)
	}
	return nil
}

// Validate requires an explicit selection for an active source.
func (c *Connector) Validate(ctx context.Context, cfg *types.DataSourceConfig) error {
	if err := validateSelection(cfg); err != nil {
		return err
	}
	return c.ValidateCredentials(ctx, cfg)
}

func validateSelection(cfg *types.DataSourceConfig) error {
	if cfg == nil || len(cfg.ResourceIDs) == 0 {
		return fmt.Errorf("%w: select at least one WeCom Drive resource", datasource.ErrInvalidConfig)
	}
	for _, key := range cfg.ResourceIDs {
		kind, id, _ := strings.Cut(key, ":")
		switch kind {
		case "space", "folder", "file", "doc", "sheet", "smartsheet":
		default:
			return fmt.Errorf("%w: unknown WeCom Drive resource type", datasource.ErrInvalidConfig)
		}
		if id == "" || strings.ContainsAny(id, " \t\n\r:?#") {
			return fmt.Errorf("%w: invalid WeCom Drive ID", datasource.ErrInvalidConfig)
		}
	}
	return nil
}

// The picker and sync cursor use disk IDs. Online content APIs require the
// separate docid returned by Drive, even when both refer to the same file.
type diskItem struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"file_name"`
	Path       string `json:"path"`
	FolderID   string `json:"folder_id"`
	SpaceName  string `json:"space_name"`
	FolderName string `json:"folder_name"`
	Size       int64  `json:"file_size"`
	DocID      string `json:"docid"`
	DocURL     string `json:"doc_url"`
	Updated    string `json:"update_time"`
	Created    string `json:"create_time"`
}

func (f diskItem) key() string     { return f.Type + ":" + f.ID }
func (f diskItem) directory() bool { return f.Type == "space" || f.Type == "folder" }

// normalize filters out unsupported items and maps Drive types to picker types.
func (f *diskItem) normalize() bool {
	if f.ID == "" || f.Name == "" {
		return false
	}
	switch f.Type {
	case "word", "doc":
		// Drive also reports legacy smart pages as word documents. These
		// require the separate smartpage API and cannot be read as Markdown.
		if strings.HasPrefix(f.DocID, "a1_") || strings.HasPrefix(f.DocID, "b1_") {
			return false
		}
		f.Type = "doc"
	case "file":
		return utils.IsSupportedImportExtension(path.Ext(f.Name))
	case "folder", "space", "sheet", "smartsheet":
	default:
		return false
	}
	return true
}

func (f diskItem) folder() string {
	dir := strings.TrimRight(strings.ReplaceAll(f.Path, "\\", "/"), "/")
	if dir == "" {
		dir = f.SpaceName
		if f.FolderName != "" && f.FolderName != dir {
			dir += "/" + f.FolderName
		}
	} else if path.Base(dir) == f.Name {
		dir = path.Dir(dir)
	}
	return types.NormalizeKnowledgeFolderPath(dir)
}

func wecomTime(value string) time.Time {
	t, _ := time.ParseInLocation(time.DateTime, value, time.FixedZone("CST", 8*60*60))
	return t
}

type pagination struct {
	More bool   `json:"has_more"`
	Next string `json:"next_cursor"`
}

func (p pagination) advance(params map[string]any, seen map[string]bool) error {
	if p.Next == "" || seen[p.Next] {
		return errors.New("WeCom returned an invalid pagination cursor")
	}
	seen[p.Next] = true
	params["cursor"] = p.Next
	return nil
}

// List exactly one level. A missing or unsupported folder scope must never
// turn a selected subtree into a sync of the user's recent files.
func (c *client) list(ctx context.Context, parent string) ([]diskItem, error) {
	endpoint := "/disk/files/list"
	params := map[string]any{"limit": 100}
	var folderID string
	switch {
	case parent == "":
		params["scope"] = "recent_files"
	case parent == "spaces":
		params["scope"] = "visible_spaces"
	case strings.HasPrefix(parent, "search:"):
		keyword := strings.TrimSpace(strings.TrimPrefix(parent, "search:"))
		if keyword == "" {
			return nil, datasource.ErrInvalidConfig
		}
		endpoint = "/disk/files/search"
		params["keywords"] = []string{keyword}
	case strings.HasPrefix(parent, "folder:"), strings.HasPrefix(parent, "space:"):
		_, folderID, _ = strings.Cut(parent, ":")
		if folderID == "" {
			return nil, datasource.ErrInvalidConfig
		}
		params["scope"], params["folder_id"] = "folder_children", folderID
	default:
		return nil, datasource.ErrInvalidConfig
	}
	var items []diskItem
	seen := map[string]bool{}
	for {
		var page struct {
			pagination
			Files []diskItem `json:"files"`
		}
		if err := c.call(ctx, endpoint, params, &page); err != nil {
			return nil, err
		}
		for _, f := range page.Files {
			if (parent == "spaces" && f.Type != "space") || (folderID != "" && f.FolderID != folderID) {
				return nil, errors.New("WeCom did not confirm the requested Drive scope")
			}
			if f.normalize() {
				items = append(items, f)
			}
		}
		if !page.More {
			return items, nil
		}
		if err := page.advance(params, seen); err != nil {
			return nil, err
		}
	}
}

// ListResources returns recent files, visible spaces, search hits or a single directory.
func (c *Connector) ListResources(
	ctx context.Context, cfg *types.DataSourceConfig, parent string,
) ([]types.Resource, error) {
	api, err := c.connect(cfg)
	if err != nil {
		return nil, err
	}
	defer api.http.CloseIdleConnections()
	files, err := api.list(ctx, parent)
	if err != nil {
		return nil, err
	}
	resources := make([]types.Resource, 0, len(files))
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.key()] {
			continue
		}
		seen[f.key()] = true
		resources = append(resources, types.Resource{
			ExternalID: f.key(), Name: f.Name, Type: f.Type, HasChildren: f.directory(),
			ModifiedAt: wecomTime(f.Updated), Metadata: map[string]any{"path": f.folder()},
		})
	}
	return resources, nil
}

// ResolveResourceAncestors is unused because the picker retains selections across searches.
func (*Connector) ResolveResourceAncestors(context.Context, *types.DataSourceConfig, []string) ([]string, error) {
	return nil, nil
}

type collector struct{ items []types.FetchedItem }

func (h *collector) Emit(_ context.Context, item types.FetchedItem) error {
	h.items = append(h.items, item)
	return nil
}
func (*collector) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

// FetchAll collects a fresh sync for the supplied selection.
func (c *Connector) FetchAll(
	ctx context.Context, cfg *types.DataSourceConfig, ids []string,
) ([]types.FetchedItem, error) {
	if cfg == nil {
		return nil, datasource.ErrInvalidConfig
	}
	selected := *cfg
	selected.ResourceIDs = ids
	items, _, err := c.FetchIncremental(ctx, &selected, nil)
	return items, err
}

// FetchIncremental collects changes since the last successful imports.
func (c *Connector) FetchIncremental(
	ctx context.Context, cfg *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	var h collector
	next, err := c.FetchStream(ctx, cfg, old, &h)
	return h.items, next, err
}
