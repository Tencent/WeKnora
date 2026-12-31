package dingtalk

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

var (
	_ datasource.FullStreamingConnector        = (*DriveConnector)(nil)
	_ datasource.ItemFailureIsolatingConnector = (*DriveConnector)(nil)
)

// DriveConnector syncs uploaded files from DingTalk team spaces, independently
// of the wiki connector. Authentication and bounded signed downloads are shared.
type DriveConnector struct{ newAPI func(*config) driveAPI }

// NewDriveConnector creates a team-file connector.
func NewDriveConnector() *DriveConnector {
	return &DriveConnector{newAPI: func(cfg *config) driveAPI {
		client := newClient(cfg)
		client.downloadLimit = maxDriveDownloadBytes
		return client
	}}
}

// Type returns the separately selectable cloud-drive data source type.
func (*DriveConnector) Type() string { return types.ConnectorTypeDingTalkDrive }

// IsolatesItemIngestFailures keeps a failed file retryable while syncing others.
func (*DriveConnector) IsolatesItemIngestFailures() bool { return true }

func (c *DriveConnector) api(ds *types.DataSourceConfig) (driveAPI, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	return c.newAPI(cfg), nil
}

// ValidateCredentials checks team-space discovery without downloading a file.
func (c *DriveConnector) ValidateCredentials(ctx context.Context, ds *types.DataSourceConfig) error {
	api, err := c.api(ds)
	if err != nil {
		return err
	}
	_, err = api.listDriveSpaces(ctx)
	return err
}

// Validate verifies selected resources and directory access without transferring
// file bodies. The download API reports per-file download restrictions at sync.
func (c *DriveConnector) Validate(ctx context.Context, ds *types.DataSourceConfig) error {
	api, err := c.api(ds)
	if err != nil {
		return err
	}
	spaces, err := api.listDriveSpaces(ctx)
	if err != nil {
		return err
	}
	for _, id := range uniqueIDs(ds.ResourceIDs) {
		ref, err := decodeDriveResource(id)
		if err != nil {
			return err
		}
		if !hasDriveSpace(spaces, ref.WorkspaceID) {
			return datasource.ErrResourceNotFound
		}
		parent := "0"
		if ref.NodeID != "" {
			file, err := api.getDriveFile(ctx, ref.WorkspaceID, ref.NodeID)
			if err != nil {
				return err
			}
			if file.Status != "" && !strings.EqualFold(file.Status, "NORMAL") {
				return datasource.ErrResourceNotFound
			}
			if !file.isFolder() {
				if !file.supported() {
					return fmt.Errorf("%w: unsupported DingTalk team file", datasource.ErrInvalidConfig)
				}
				continue
			}
			parent = file.ID
		}
		if _, _, err := api.listDriveFilesPage(ctx, ref.WorkspaceID, parent, ""); err != nil {
			return err
		}
	}
	return nil
}

func hasDriveSpace(spaces []driveSpace, id string) bool {
	for _, space := range spaces {
		if space.ID == id {
			return true
		}
	}
	return false
}

// ListResources lists team spaces, then one folder level with all its pages.
func (c *DriveConnector) ListResources(
	ctx context.Context, ds *types.DataSourceConfig, parentID string,
) ([]types.Resource, error) {
	api, err := c.api(ds)
	if err != nil {
		return nil, err
	}
	var out []types.Resource
	if parentID == "" {
		spaces, err := api.listDriveSpaces(ctx)
		if err != nil {
			return nil, err
		}
		for _, space := range spaces {
			out = append(out, types.Resource{ExternalID: space.ID, Name: space.Name, Type: "space", HasChildren: true})
		}
	} else {
		ref, err := decodeDriveResource(parentID)
		if err != nil {
			return nil, err
		}
		parent := ref.NodeID
		if parent == "" {
			parent = "0"
		}
		err = walkDrivePages(ctx, api, ref.WorkspaceID, parent, func(files []driveFile) error {
			for _, file := range files {
				if file.Status != "" && !strings.EqualFold(file.Status, "NORMAL") {
					continue
				}
				if !file.isFolder() && !file.supported() {
					continue
				}
				id, err := encodeDriveResource(ref.child(file.ID))
				if err != nil {
					return err
				}
				kind := "file"
				if file.isFolder() {
					kind = "folder"
				}
				out = append(out, types.Resource{
					ExternalID: id, Name: file.Name, Type: kind, ParentID: parentID,
					HasChildren: file.isFolder(), ModifiedAt: parseDingTalkTime(file.ModifiedTime),
				})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sortResources(out)
	return out, nil
}

// ResolveResourceAncestors restores the picker expansion from bounded references.
func (*DriveConnector) ResolveResourceAncestors(
	_ context.Context, _ *types.DataSourceConfig, ids []string,
) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		ref, err := decodeDriveResource(id)
		if err != nil {
			return nil, err
		}
		if ref.NodeID == "" {
			continue
		}
		ancestors, err := resourceAncestorIDs(ref)
		if err != nil {
			return nil, err
		}
		for _, ancestor := range ancestors {
			ancestor = strings.Replace(ancestor, resourceIDPrefix, driveResourcePrefix, 1)
			if !seen[ancestor] {
				out = append(out, ancestor)
				seen[ancestor] = true
			}
		}
	}
	return out, nil
}

func (f driveFile) extension() string {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f.Extension), "."))
	if ext == "" {
		ext = strings.TrimPrefix(strings.ToLower(path.Ext(f.Name)), ".")
	}
	return ext
}

func (f driveFile) supported() bool {
	return strings.EqualFold(f.Type, "file") && !strings.EqualFold(f.StorageDriver, "ALIDOC") &&
		(f.Status == "" || strings.EqualFold(f.Status, "NORMAL")) && utils.IsSupportedImportExtension("."+f.extension())
}

type driveCollector struct{ items []types.FetchedItem }

func (h *driveCollector) Emit(_ context.Context, item types.FetchedItem) error {
	h.items = append(h.items, item)
	return nil
}
func (*driveCollector) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

// FetchAll is the batch compatibility path; normal ingestion uses FetchStream.
func (c *DriveConnector) FetchAll(
	ctx context.Context, ds *types.DataSourceConfig, ids []string,
) ([]types.FetchedItem, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	copyConfig := *ds
	copyConfig.ResourceIDs = ids
	items, _, err := c.FetchIncremental(ctx, &copyConfig, nil)
	return items, err
}

// FetchIncremental collects the stream for callers without streaming support.
func (c *DriveConnector) FetchIncremental(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	h := &driveCollector{}
	next, err := c.FetchStream(ctx, ds, old, h)
	return h.items, next, err
}

// FetchStream checkpoints acknowledged files and retries unacknowledged items.
func (c *DriveConnector) FetchStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return c.syncDrive(ctx, ds, old, h, false)
}

// FetchFullStream retains the deletion baseline while re-reading all files.
func (c *DriveConnector) FetchFullStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return c.syncDrive(ctx, ds, old, h, true)
}

type driveRevision struct {
	Revision   string `json:"revision"`
	ResourceID string `json:"resource_id"`
}

type driveCursor struct {
	Version  int                      `json:"version"`
	Scope    string                   `json:"scope"`
	Files    map[string]driveRevision `json:"files"`
	Full     bool                     `json:"full,omitempty"`
	Baseline map[string]driveRevision `json:"baseline,omitempty"`
}

func (c driveCursor) encode() *types.SyncCursor {
	raw, _ := json.Marshal(c)
	var fields map[string]interface{}
	_ = json.Unmarshal(raw, &fields)
	return &types.SyncCursor{LastSyncTime: time.Now().UTC(), ConnectorCursor: fields}
}

func prepareDriveCursor(old *types.SyncCursor, cfg *config, full bool) (driveCursor, error) {
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte(cfg.ClientID+"\x00"+cfg.OperatorID)))
	cur := driveCursor{Version: 1, Scope: scope, Files: map[string]driveRevision{}}
	if old != nil && len(old.ConnectorCursor) > 0 {
		raw, err := json.Marshal(old.ConnectorCursor)
		if err != nil {
			return cur, err
		}
		cur = driveCursor{}
		if err := json.Unmarshal(raw, &cur); err != nil {
			return cur, err
		}
		if cur.Version != 1 {
			return cur, fmt.Errorf("%w: unsupported DingTalk Drive cursor version %d",
				datasource.ErrInvalidConfig, cur.Version)
		}
		if cur.Scope != scope {
			return cur, fmt.Errorf("%w: DingTalk Drive app or operator changed; create a new data source",
				datasource.ErrInvalidConfig)
		}
		for _, files := range []map[string]driveRevision{cur.Files, cur.Baseline} {
			for key, revision := range files {
				parts := strings.Split(key, ":")
				if len(parts) != 2 {
					return cur, fmt.Errorf("%w: invalid DingTalk Drive cursor file ID", datasource.ErrInvalidConfig)
				}
				for _, id := range parts {
					if err := validateDriveID(id); err != nil {
						return cur, err
					}
				}
				ref, err := decodeDriveResource(revision.ResourceID)
				if err != nil || ref.WorkspaceID != parts[0] {
					return cur, fmt.Errorf("%w: invalid DingTalk Drive cursor resource", datasource.ErrInvalidConfig)
				}
			}
		}
	}
	if cur.Files == nil {
		cur.Files = map[string]driveRevision{}
	}
	if full && !cur.Full {
		cur.Baseline = maps.Clone(cur.Files)
		cur.Files = map[string]driveRevision{}
		cur.Full = true
	}
	return cur, nil
}

func walkDrivePages(ctx context.Context, api driveAPI, spaceID, parent string, visit func([]driveFile) error) error {
	next := ""
	seen := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		files, token, err := api.listDriveFilesPage(ctx, spaceID, parent, next)
		if err != nil {
			return err
		}
		if err := visit(files); err != nil {
			return err
		}
		if token == "" {
			return nil
		}
		if seen[token] {
			return errors.New("DingTalk team file pagination repeated nextToken")
		}
		seen[token], next = true, token
	}
	return fmt.Errorf("DingTalk team file pagination exceeded %d pages", maxPages)
}

func (c *DriveConnector) syncDrive(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler, full bool,
) (*types.SyncCursor, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	ids := uniqueIDs(ds.ResourceIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: select at least one DingTalk team space or file", datasource.ErrInvalidConfig)
	}
	cur, err := prepareDriveCursor(old, cfg, full)
	if err != nil {
		return nil, err
	}
	api := c.newAPI(cfg)
	spaces, err := api.listDriveSpaces(ctx)
	if err != nil {
		return nil, err
	}
	seen, visited := map[string]bool{}, map[string]bool{}
	scanned, pending := 0, 0
	checkpoint := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := h.Checkpoint(ctx, cur.encode()); err != nil {
			return err
		}
		pending = 0
		return nil
	}
	syncFile := func(spaceID, resourceID string, file driveFile) error {
		key := driveExternalID(spaceID, file.ID)
		if seen[key] {
			return nil
		}
		if strings.EqualFold(file.Status, "DELETED") {
			return nil
		}
		seen[key] = true
		if file.Status != "" && !strings.EqualFold(file.Status, "NORMAL") {
			return errors.New("DingTalk team file is unavailable")
		}
		if !file.supported() {
			// Keep known identities when their format becomes unsupported, so a
			// later complete scan can still reconcile their eventual removal.
			if previous, exists := cur.Baseline[key]; exists {
				cur.Files[key] = previous
			}
			return nil
		}
		// Include the storage version so same-minute edits are detected, and
		// the name/path so moves and renames update the imported hierarchy.
		revision := fmt.Sprintf("%s|%d|%d|%s|%s|%s",
			file.ModifiedTime, file.Version, file.Size, file.Name, file.Path, file.extension())
		if (file.ModifiedTime != "" || file.Version > 0) && cur.Files[key].Revision == revision {
			datasource.RecordUnchangedItem(h)
			return nil
		}
		item := driveFetchedItem(spaceID, resourceID, file)
		var body []byte
		var fetchErr error
		if file.Size > maxDriveDownloadBytes {
			fetchErr = errDocumentTooLarge
		} else {
			body, fetchErr = api.downloadDriveFile(ctx, spaceID, file.ID, file.Version)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if fetchErr == nil && len(body) == 0 {
			fetchErr = errors.New("DingTalk returned an empty team file")
		}
		if fetchErr != nil {
			item.Metadata["error"] = fetchErr.Error()
			item.Metadata["error_reason_code"], item.Metadata["error_reason"] = documentFailureReason(fetchErr)
			if errors.Is(fetchErr, errDocumentTooLarge) {
				item.Metadata["error_reason_code"] = "dingtalk_drive_file_too_large"
				item.Metadata["error_reason"] = "DingTalk Drive file exceeds the 512 MiB download limit"
			}
		} else {
			item.Content, item.ContentType = body, http.DetectContentType(body)
		}
		emitErr := h.Emit(ctx, item)
		if emitErr != nil && !errors.Is(emitErr, datasource.ErrItemIngestFailed) {
			return emitErr
		}
		if fetchErr != nil || emitErr != nil {
			cur.Files[key] = driveRevision{ResourceID: resourceID}
		} else {
			cur.Files[key] = driveRevision{Revision: revision, ResourceID: resourceID}
		}
		pending++
		if pending >= 50 {
			return checkpoint()
		}
		return nil
	}
	for _, id := range ids {
		ref, err := decodeDriveResource(id)
		if err != nil {
			return nil, err
		}
		if !hasDriveSpace(spaces, ref.WorkspaceID) {
			return nil, datasource.ErrResourceNotFound
		}
		parent := "0"
		if ref.NodeID != "" {
			file, err := api.getDriveFile(ctx, ref.WorkspaceID, ref.NodeID)
			if err != nil {
				return nil, err
			}
			if file.Status != "" && !strings.EqualFold(file.Status, "NORMAL") {
				return nil, datasource.ErrResourceNotFound
			}
			if !file.isFolder() {
				if err := syncFile(ref.WorkspaceID, id, file); err != nil {
					return nil, err
				}
				if pending > 0 {
					if err := checkpoint(); err != nil {
						return nil, err
					}
				}
				continue
			}
			parent = file.ID
		}
		type folder struct {
			id        string
			depth     int
			ancestors []string
		}
		stack := []folder{{id: parent}}
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			key := driveExternalID(ref.WorkspaceID, current.id)
			if visited[key] {
				continue
			}
			visited[key] = true
			if current.depth > maxResourceDepth {
				return nil, errors.New("DingTalk team folder depth exceeded")
			}
			err := walkDrivePages(ctx, api, ref.WorkspaceID, current.id, func(files []driveFile) error {
				scanned += len(files)
				if scanned > maxTraversalNodes {
					return errors.New("DingTalk team file traversal limit exceeded")
				}
				for _, file := range files {
					if strings.EqualFold(file.Status, "DELETED") {
						continue
					}
					if file.isFolder() {
						if file.Status != "" && !strings.EqualFold(file.Status, "NORMAL") {
							return errors.New("DingTalk team folder is unavailable")
						}
						ancestors := append(append([]string(nil), current.ancestors...), current.id)
						for _, ancestor := range ancestors {
							if ancestor == file.ID {
								return errors.New("DingTalk team folder cycle detected")
							}
						}
						stack = append(stack, folder{id: file.ID, depth: current.depth + 1, ancestors: ancestors})
					} else if err := syncFile(ref.WorkspaceID, id, file); err != nil {
						return err
					}
				}
				return checkpoint()
			})
			if err != nil {
				return nil, err
			}
		}
	}
	// Only a complete traversal of every selection permits deletion inference.
	missing := map[string]driveRevision{}
	for _, files := range []map[string]driveRevision{cur.Files, cur.Baseline} {
		for key, revision := range files {
			if !seen[key] {
				missing[key] = revision
			}
		}
	}
	keys := make([]string, 0, len(missing))
	for key := range missing {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		item := types.FetchedItem{ExternalID: key, SourceResourceID: missing[key].ResourceID, IsDeleted: true}
		err := h.Emit(ctx, item)
		if err != nil && !errors.Is(err, datasource.ErrItemIngestFailed) {
			return nil, err
		}
		if err != nil {
			// A full scan may only have this item in Baseline, which is cleared below.
			// Clear the revision so a file that reappears is imported again.
			cur.Files[key] = driveRevision{ResourceID: item.SourceResourceID}
		} else {
			delete(cur.Files, key)
		}
		delete(cur.Baseline, key)
		pending++
		if pending >= 50 {
			if err := checkpoint(); err != nil {
				return nil, err
			}
		}
	}
	cur.Full, cur.Baseline = false, nil
	if err := checkpoint(); err != nil {
		return nil, err
	}
	return cur.encode(), nil
}

func driveFetchedItem(spaceID, resourceID string, file driveFile) types.FetchedItem {
	name := sanitizeBinaryFilename(file.Name, file.extension())
	// Source paths are sanitized segment by segment; they are never filesystem paths.
	var folders []string
	for _, segment := range strings.Split(strings.Trim(path.Dir(file.Path), "/"), "/") {
		if segment != "" && segment != "." && segment != ".." {
			folders = append(folders, segment)
		}
	}
	return types.FetchedItem{
		ExternalID: driveExternalID(spaceID, file.ID), Title: file.Name,
		FileName: buildFolderFileName(folders, name), UpdatedAt: parseDingTalkTime(file.ModifiedTime),
		SourceResourceID: resourceID,
		Metadata: map[string]string{
			"channel": types.ChannelDingtalkDrive, "space_id": spaceID, "file_id": file.ID,
			"file_uuid": file.UUID, "file_path": file.Path, "source_type": types.ConnectorTypeDingTalkDrive,
		},
	}
}
