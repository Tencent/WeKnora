package sharepoint

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

var (
	_ datasource.StreamingConnector            = (*Connector)(nil)
	_ datasource.FullStreamingConnector        = (*Connector)(nil)
	_ datasource.ItemFailureIsolatingConnector = (*Connector)(nil)
	_ datasource.ResourcePreviewConnector      = (*Connector)(nil)
)

// IsolatesItemIngestFailures keeps rejected documents eligible for retry.
func (*Connector) IsolatesItemIngestFailures() bool { return true }

// Connector imports files from SharePoint document libraries.
type Connector struct{ transport http.RoundTripper }

// NewConnector builds a stateless SharePoint connector.
func NewConnector() *Connector { return &Connector{} }

// Type identifies the SharePoint registration.
func (*Connector) Type() string { return types.ConnectorTypeSharePoint }

// ValidateCredentials verifies credentials before a sync selection exists.
func (co *Connector) ValidateCredentials(ctx context.Context, d *types.DataSourceConfig) error {
	c, e := co.open(ctx, d)
	if c != nil {
		c.http.CloseIdleConnections()
	}
	return e
}

// Validate checks access to every selected item.
func (co *Connector) Validate(ctx context.Context, d *types.DataSourceConfig) error {
	if d == nil || len(d.ResourceIDs) == 0 {
		return datasource.ErrInvalidConfig
	}
	c, e := co.open(ctx, d)
	if e != nil {
		return e
	}
	defer c.http.CloseIdleConnections()
	for _, id := range d.ResourceIDs {
		if _, _, e = c.resolve(ctx, id); e != nil {
			return e
		}
	}
	return nil
}

func (c *client) lookup(ctx context.Context, drive, id string) (item, error) {
	var x item
	if c.drives[drive] == "" || !idPattern.MatchString(id) {
		return x, datasource.ErrInvalidConfig
	}
	e := c.get(ctx, "/drives/"+drive+"/items/"+id, &x)
	if e != nil {
		return x, e
	}
	if x.ID != id || x.RemoteItem != nil || x.ParentReference.DriveID != drive || x.Name == "" {
		return x, datasource.ErrResourceNotFound
	}
	return x, nil
}

// A drive alone denotes the root. IDs are opaque and case sensitive.
func (c *client) resolve(ctx context.Context, key string) (string, item, error) {
	drive, id, ok := strings.Cut(key, ":")
	if !idPattern.MatchString(drive) || (ok && !idPattern.MatchString(id)) {
		return "", item{}, datasource.ErrInvalidConfig
	}
	if c.drives[drive] == "" {
		return "", item{}, errMissingResource
	}
	if !ok {
		return drive, item{Name: c.drives[drive], Folder: &struct{}{}}, nil
	}
	x, e := c.lookup(ctx, drive, id)
	return drive, x, e
}

func childrenPath(drive, id string) string {
	p := "/drives/" + drive + "/root"
	if id != "" {
		p = "/drives/" + drive + "/items/" + id
	}
	return p + "/children"
}

func (c *client) children(ctx context.Context, drive string, x item, visit func(item) error) error {
	return c.pages(ctx, childrenPath(drive, x.ID), func(y item) error {
		if y.RemoteItem != nil || y.Folder == nil && y.File == nil {
			return nil
		}
		if y.ParentReference.DriveID != drive || x.ID != "" && y.ParentReference.ID != x.ID {
			return datasource.ErrFetchFailed
		}
		return visit(y)
	})
}

// ListResources lists libraries or the immediate children of a folder.
func (co *Connector) ListResources(
	ctx context.Context, d *types.DataSourceConfig, parent string,
) ([]types.Resource, error) {
	c, e := co.open(ctx, d)
	if e != nil {
		return nil, e
	}
	defer c.http.CloseIdleConnections()
	var out []types.Resource
	if parent == "" {
		for id, name := range c.drives {
			out = append(out, types.Resource{ExternalID: id, Name: name, Type: "directory", HasChildren: true})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	}
	drive, x, e := c.resolve(ctx, parent)
	if e != nil {
		return nil, e
	}
	e = c.children(ctx, drive, x, func(y item) error {
		kind := "file"
		if y.Folder != nil {
			kind = "directory"
		} else if !(filter{}).matches(y.Name) {
			return nil
		}
		out = append(out, types.Resource{
			ExternalID: drive + ":" + y.ID, ParentID: parent, Name: y.Name,
			HasChildren: y.Folder != nil, Type: kind,
		})
		return nil
	})
	return out, e
}

// ResolveResourceAncestors returns the nodes to expand for a saved selection.
func (co *Connector) ResolveResourceAncestors(
	ctx context.Context, d *types.DataSourceConfig, ids []string,
) ([]string, error) {
	c, e := co.open(ctx, d)
	if e != nil {
		return nil, e
	}
	defer c.http.CloseIdleConnections()
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		drive, x, e := c.resolve(ctx, id)
		if e != nil {
			return nil, e
		}
		for depth := 0; x.ID != ""; depth++ {
			if depth >= 256 {
				return nil, datasource.ErrInvalidConfig
			}
			parent := drive
			if x.ParentReference.ID != "" {
				x, e = c.lookup(ctx, drive, x.ParentReference.ID)
				if e != nil {
					return nil, e
				}
				if x.ParentReference.ID != "" {
					parent += ":" + x.ID
				}
			}
			if seen[parent] {
				break
			}
			seen[parent] = true
			out = append(out, parent)
			if parent == drive {
				break
			}
		}
	}
	return out, nil
}

// dirSegment sanitizes one folder name for the knowledge folder path. Empty,
// "." and ".." are dropped so client-supplied names cannot escape the tree.
func dirSegment(name string) string {
	raw := strings.TrimSpace(name)
	if raw == "" || raw == "." || raw == ".." {
		return ""
	}
	seg := datasource.SanitizeFileName(raw)
	if seg == "." || seg == ".." {
		return ""
	}
	return seg
}

// parentDirSegments turns a Graph parentReference.path such as
// "/drives/{driveId}/root:/Archive/2024" into ["Archive","2024"]. Unknown
// shapes return nil, keeping a flat file name.
func parentDirSegments(parentPath string) []string {
	p := strings.ReplaceAll(strings.TrimSpace(parentPath), "\\", "/")
	if i := strings.LastIndex(p, "root:"); i >= 0 {
		p = p[i+len("root:"):]
	} else if strings.HasSuffix(p, "/root") {
		p = ""
	} else {
		return nil
	}
	var dirs []string
	for _, seg := range strings.Split(p, "/") {
		if decoded, err := url.PathUnescape(seg); err == nil {
			seg = decoded
		}
		if strings.ContainsAny(seg, "/\\") {
			return nil
		}
		if s := dirSegment(seg); s != "" {
			dirs = append(dirs, s)
		}
	}
	return dirs
}

// knowledgeFileName keeps the source folder hierarchy: the pipeline splits a
// path-qualified FileName into knowledges.folder_path + display file name.
func knowledgeFileName(dirs []string, fileName string) string {
	ext := path.Ext(fileName)
	name := datasource.SanitizeFileName(strings.TrimSuffix(fileName, ext)) + ext
	if len(dirs) == 0 {
		return name
	}
	return strings.Join(dirs, "/") + "/" + name
}

func digest(parts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
}

// FetchStream uses Graph delta for complete drives. Narrow scopes only
// enumerate the selected subtrees and compare accepted item fingerprints.
func (co *Connector) FetchStream(
	ctx context.Context, d *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	if d == nil || len(d.ResourceIDs) == 0 {
		return nil, datasource.ErrInvalidConfig
	}
	c, e := co.open(ctx, d)
	if e != nil {
		return nil, e
	}
	defer c.http.CloseIdleConnections()
	cur := &types.SyncCursor{ConnectorCursor: map[string]any{}}
	if old != nil {
		for k, v := range old.ConnectorCursor {
			if s, ok := v.(string); ok {
				cur.ConnectorCursor[k] = s
			}
		}
	}
	// Scope changes invalidate the drive delta, even if the same drive
	// is selected again after an intervening folder-only synchronization.
	for k := range cur.ConnectorCursor {
		if strings.HasPrefix(k, "delta:") && !slices.Contains(d.ResourceIDs, strings.TrimPrefix(k, "delta:")) {
			delete(cur.ConnectorCursor, k)
		}
	}
	if d.SyncRunID != "" {
		cur.ConnectorCursor["fullRun"] = d.SyncRunID
	} else {
		delete(cur.ConnectorCursor, "fullRun")
	}
	run := &syncRun{client: c, handler: h, cursor: cur, limit: syncConcurrency(),
		lastCheckpoint: time.Now(), pending: map[string][]string{}, seen: map[string]bool{}}
	file := func(drive, key string, x item, dirs []string) error {
		if x.File == nil || !c.filter.matches(x.Name) {
			return nil
		}
		if x.Malware != nil || x.ETag == "" || x.Size <= 0 || x.Size > utils.GetMaxFileSize() {
			if err := run.flush(ctx); err != nil {
				return err
			}
			reason := "SharePoint file missing version, empty or flagged as malware"
			code := "sharepoint_invalid_file"
			if x.Size > utils.GetMaxFileSize() {
				reason = "SharePoint file exceeds configured size limit"
				code = "sharepoint_file_too_large"
			}
			err := h.Emit(ctx, types.FetchedItem{
				ExternalID: key, Title: x.Name, FileName: knowledgeFileName(dirs, x.Name), SourceResourceID: drive,
				Metadata: map[string]string{"error": reason, "error_reason": reason, "error_reason_code": code},
			})
			if errors.Is(err, datasource.ErrItemIngestFailed) {
				return nil
			}
			return err
		}
		// The folder path is part of the fingerprint so a renamed or moved
		// ancestor folder re-emits its files with the new folder_path.
		version := digest(x.ETag, x.Name, x.WebURL, x.ParentReference.ID, d.Type, strings.Join(dirs, "/"))
		if cur.ConnectorCursor[key] == version ||
			(d.ConflictStrategy == types.ConflictStrategySkip && cur.ConnectorCursor[key] == "owned:"+version) {
			datasource.RecordUnchangedItem(h)
			return nil
		}
		doc := types.FetchedItem{
			ExternalID:       key,
			FileName:         knowledgeFileName(dirs, x.Name),
			Title:            x.Name,
			UpdatedAt:        x.LastModifiedDateTime,
			SourceResourceID: drive,
			Metadata:         map[string]string{"channel": types.ChannelSharePoint},
		}
		if u, e := url.Parse(x.WebURL); e == nil && u.Scheme == "https" && u.Host == c.site.Host && u.User == nil {
			u.RawQuery = ""
			u.Fragment = ""
			doc.URL = u.String()
		}
		return run.add(ctx, downloadJob{file: x, version: version, doc: doc})
	}
	syncSelection := func(id string) error {
		drive, x, err := c.resolve(ctx, id)
		if err != nil {
			return err
		}
		if x.ID != "" {
			// Anchor selected files and folders at the same path as a drive sync.
			return run.walk(ctx, drive, x, parentDirSegments(x.ParentReference.Path), file)
		}
		if err := run.flush(ctx); err != nil {
			return err
		}
		if err := c.delta(ctx, drive, d, run, func(y item, dirs []string) error {
			return run.walk(ctx, drive, y, dirs, file)
		}); err != nil {
			return err
		}
		return savePending(cur, drive, run.pending[drive])
	}
	var missing []string
	for _, id := range d.ResourceIDs {
		if err := syncSelection(id); errors.Is(err, errMissingResource) {
			missing = append(missing, id)
		} else if err != nil {
			return nil, err
		}
	}
	if len(missing) == len(d.ResourceIDs) {
		return nil, datasource.ErrResourceNotFound
	}
	if err := run.flush(ctx); err != nil {
		return nil, err
	}
	// Absence is not a deletion. Keep the configured selection for future runs
	// and report it even when every surviving selection is empty or unchanged.
	for _, id := range missing {
		const reason = "Selected SharePoint resource not found"
		err := h.Emit(ctx, types.FetchedItem{
			ExternalID: digest(c.scope, id), Title: id,
			Metadata: map[string]string{"error": reason, "error_reason": reason, "error_reason_code": "sharepoint_selection_missing"},
		})
		if err != nil && !errors.Is(err, datasource.ErrItemIngestFailed) {
			return nil, err
		}
	}
	delete(cur.ConnectorCursor, "fullRun")
	cur.LastSyncTime = time.Now().UTC()
	return cur, nil
}

// FetchFullStream only resumes checkpoints belonging to this same full run.
// A full sync re-emits every matching file even when an earlier run recorded it,
// so copies removed from the knowledge base are restored.
func (co *Connector) FetchFullStream(
	ctx context.Context, d *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	if d == nil || d.SyncRunID == "" || old == nil || old.ConnectorCursor["fullRun"] != d.SyncRunID {
		old = nil
	}
	return co.FetchStream(ctx, d, old, h)
}

type collector struct {
	items []types.FetchedItem
	size  int
}

func (h *collector) Emit(_ context.Context, item types.FetchedItem) error {
	h.size += len(item.Content)
	if h.size > 128<<20 {
		return fmt.Errorf("SharePoint batch exceeds 128 MiB, use streaming sync")
	}
	h.items = append(h.items, item)
	return nil
}

func (*collector) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

// FetchAll collects a fresh sync of the selected resources.
func (co *Connector) FetchAll(
	ctx context.Context, ds *types.DataSourceConfig, ids []string,
) ([]types.FetchedItem, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	configCopy := *ds
	configCopy.ResourceIDs = ids
	items, _, err := co.FetchIncremental(ctx, &configCopy, nil)
	return items, err
}

// FetchIncremental collects changed files using the old cursor.
func (co *Connector) FetchIncremental(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	h := &collector{}
	next, err := co.FetchStream(ctx, ds, old, h)
	return h.items, next, err
}
