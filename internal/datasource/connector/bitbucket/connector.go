package bitbucket

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

var _ datasource.FullStreamingConnector = (*Connector)(nil)

// Connector reads one Bitbucket Cloud repository through the v2 REST API.
type Connector struct{ http *http.Client }

// NewConnector creates a stateless Bitbucket Cloud connector.
func NewConnector() *Connector { return &Connector{} }

// Type identifies the connector in the registry.
func (*Connector) Type() string { return types.ConnectorTypeBitbucket }

func (connector *Connector) configured(ds *types.DataSourceConfig) (*client, error) {
	configured, err := newClient(ds)
	if err == nil && connector.http != nil {
		configured.http = connector.http
	}
	return configured, err
}

// ValidateCredentials checks repository access before the directory picker opens.
func (connector *Connector) ValidateCredentials(ctx context.Context, ds *types.DataSourceConfig) error {
	c, err := connector.configured(ds)
	if err != nil {
		return err
	}
	_, _, _, err = c.snapshot(ctx)
	return err
}

// Validate checks credentials and requires a valid directory selection.
func (connector *Connector) Validate(ctx context.Context, ds *types.DataSourceConfig) error {
	c, err := connector.configured(ds)
	if err != nil {
		return err
	}
	if _, err := selectedRoots(ds.ResourceIDs); err != nil {
		return err
	}
	_, _, _, err = c.snapshot(ctx)
	return err
}

// ListResources lists a selectable repository root or its direct directories.
// IDs are repository-relative paths, independent of the current branch SHA.
func (connector *Connector) ListResources(
	ctx context.Context, ds *types.DataSourceConfig, parent string,
) ([]types.Resource, error) {
	c, err := connector.configured(ds)
	if err != nil {
		return nil, err
	}
	repo, _, commit, err := c.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	if parent == "" {
		return []types.Resource{{ExternalID: "root", Name: repo.Name, Type: "repository", HasChildren: true}}, nil
	}
	dir, err := resourcePath(parent)
	if err != nil {
		return nil, err
	}
	entries, err := c.directory(ctx, commit, dir)
	if err != nil {
		return nil, err
	}
	var resources []types.Resource
	for _, entry := range entries {
		if entry.Type == "commit_directory" {
			resources = append(resources, types.Resource{
				ExternalID: "dir:" + entry.Path, Name: path.Base(entry.Path), Type: "directory",
				ParentID: parent, HasChildren: true,
			})
		}
	}
	return resources, nil
}

// ResolveResourceAncestors derives the picker path from saved directory IDs.
func (*Connector) ResolveResourceAncestors(
	_ context.Context, _ *types.DataSourceConfig, ids []string,
) ([]string, error) {
	seen := map[string]bool{}
	for _, id := range ids {
		dir, err := resourcePath(id)
		if err != nil {
			return nil, err
		}
		if dir == "" {
			continue
		}
		seen["root"] = true
		for parent := path.Dir(dir); parent != "."; parent = path.Dir(parent) {
			seen["dir:"+parent] = true
		}
	}
	var result []string
	for id := range seen {
		result = append(result, id)
	}
	sort.Strings(result)
	return result, nil
}

func resourcePath(id string) (string, error) {
	if id == "root" {
		return "", nil
	}
	value, found := strings.CutPrefix(id, "dir:")
	if !found || !validPath(value) {
		return "", fmt.Errorf("%w: invalid Bitbucket directory selection", datasource.ErrInvalidConfig)
	}
	return value, nil
}

func selectedRoots(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: select a Bitbucket repository or directory", datasource.ErrInvalidConfig)
	}
	var roots []string
	for _, id := range ids {
		dir, err := resourcePath(id)
		if err != nil {
			return nil, err
		}
		roots = append(roots, dir)
	}
	sort.Strings(roots)
	var result []string
	for _, dir := range roots {
		if !inScope(dir, result) {
			result = append(result, dir)
		}
	}
	return result, nil
}

func inScope(file string, roots []string) bool {
	for _, root := range roots {
		if root == "" || file == root || strings.HasPrefix(file, root+"/") {
			return true
		}
	}
	return false
}

type snapshotCursor struct {
	Repository string            `json:"repository"`
	Ref        string            `json:"ref"`
	Commit     string            `json:"commit"`
	Roots      []string          `json:"roots"`
	Files      map[string]string `json:"files"`
}

func decodeCursor(old *types.SyncCursor) (snapshotCursor, error) {
	var previous snapshotCursor
	if old != nil {
		data, err := json.Marshal(old.ConnectorCursor)
		if err != nil {
			return previous, fmt.Errorf("invalid Bitbucket sync cursor")
		}
		if err := json.Unmarshal(data, &previous); err != nil {
			return previous, fmt.Errorf("invalid Bitbucket sync cursor")
		}
	}
	return previous, nil
}

// FetchStream advances the commit only after all items are acknowledged.
// A failed fetch/ingest therefore retries the old snapshot.
func (connector *Connector) FetchStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return connector.syncSnapshot(ctx, ds, old, h, false)
}

// FetchFullStream reimports every file while retaining the deletion baseline.
func (connector *Connector) FetchFullStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	return connector.syncSnapshot(ctx, ds, old, h, true)
}

func (connector *Connector) syncSnapshot(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler, full bool,
) (*types.SyncCursor, error) {
	c, err := connector.configured(ds)
	if err != nil {
		return nil, err
	}
	return c.sync(ctx, ds.ResourceIDs, old, h, full)
}

func (c *client) sync(
	ctx context.Context, ids []string, old *types.SyncCursor, h datasource.StreamHandler, full bool,
) (*types.SyncCursor, error) {
	roots, err := selectedRoots(ids)
	if err != nil {
		return nil, err
	}
	previous, err := decodeCursor(old)
	if err != nil {
		return nil, err
	}
	repo, ref, commit, err := c.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	if previous.Repository != "" && previous.Repository != repo.UUID {
		return nil, fmt.Errorf("bitbucket repository identity changed; create a new data source for another repository")
	}
	if !full && previous.Commit == commit && previous.Ref == ref &&
		strings.Join(previous.Roots, "\x00") == strings.Join(roots, "\x00") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for range previous.Files {
			datasource.RecordUnchangedItem(h)
		}
		return old, nil
	}
	files, err := c.files(ctx, commit, roots)
	if err != nil {
		return nil, err
	}
	next := snapshotCursor{Repository: repo.UUID, Ref: ref, Commit: commit, Roots: roots, Files: map[string]string{}}
	var total int64
	for _, file := range files {
		if file.Size > c.fileLimit || file.Size > c.byteLimit-total {
			return nil, fmt.Errorf("bitbucket snapshot exceeds the file or aggregate byte limit")
		}
		body, err := c.get(ctx, c.sourcePath(commit, file.Path), min(c.fileLimit, c.byteLimit-total), "*/*")
		if err != nil {
			return nil, err
		}
		total += int64(len(body))
		if len(body) == 0 {
			// Empty files are visible rejections, not fabricated parser input.
			// Keep any prior good document and its deletion identity. A changed
			// commit (or explicit full sync) reads the file again.
			if hash, exists := previous.Files[file.Path]; exists {
				next.Files[file.Path] = hash
			}
			if err := h.Emit(ctx, types.FetchedItem{
				ExternalID: externalID(repo.UUID, file.Path), Title: path.Base(file.Path),
				Metadata: map[string]string{
					"channel": types.ConnectorTypeBitbucket, "error_reason_code": "bitbucket_empty_file",
					"error": "Bitbucket file is empty; any previous knowledge is retained",
				},
			}); err != nil {
				return nil, err
			}
			continue
		}
		digest := sha256.Sum256(body)
		hash := hex.EncodeToString(digest[:])
		next.Files[file.Path] = hash
		if !full && previous.Ref == ref && previous.Files[file.Path] == hash {
			datasource.RecordUnchangedItem(h)
			continue
		}
		if err := h.Emit(ctx, c.item(repo, ref, commit, file.Path, body)); err != nil {
			return nil, err
		}
	}
	var removed []string
	for file := range previous.Files {
		if _, exists := next.Files[file]; !exists && inScope(file, roots) {
			removed = append(removed, file)
		}
	}
	sort.Strings(removed)
	for _, file := range removed {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := h.Emit(ctx, types.FetchedItem{
			ExternalID: externalID(repo.UUID, file), IsDeleted: true, RetryOnFailure: true,
			Metadata: map[string]string{"channel": types.ConnectorTypeBitbucket, "bitbucket_path": file},
		}); err != nil {
			return nil, err
		}
	}
	data, _ := json.Marshal(next)
	var cursor map[string]interface{}
	_ = json.Unmarshal(data, &cursor)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &types.SyncCursor{ConnectorCursor: cursor}, nil
}

func (c *client) files(ctx context.Context, commit string, roots []string) ([]treeEntry, error) {
	queue := append([]string(nil), roots...)
	seen := map[string]bool{}
	var files []treeEntry
	nodes := 0
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if seen[dir] {
			return nil, fmt.Errorf("bitbucket directory traversal repeated an entry")
		}
		seen[dir] = true
		entries, err := c.directory(ctx, commit, dir)
		if err != nil {
			return nil, err
		}
		nodes += len(entries)
		if nodes > c.nodeLimit {
			return nil, fmt.Errorf("bitbucket snapshot exceeds the tree entry limit")
		}
		for _, entry := range entries {
			if entry.Type == "commit_directory" {
				queue = append(queue, entry.Path)
			} else if entry.ordinaryFile() && utils.IsSupportedImportExtension(path.Ext(entry.Path)) {
				files = append(files, entry)
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func externalID(repository, file string) string { return "bitbucket:" + repository + ":" + file }

func (c *client) item(repo *repository, ref, commit, file string, body []byte) types.FetchedItem {
	webURL := "https://bitbucket.org/" + strings.TrimPrefix(c.repoPath, "/repositories/") +
		"/src/" + commit + "/" + escapePath(file)
	return types.FetchedItem{
		ExternalID: externalID(repo.UUID, file), Title: path.Base(file), RetryOnFailure: true,
		FileName: path.Join(path.Base(c.repoPath), file), Content: body,
		ContentType: mime.TypeByExtension(path.Ext(file)), URL: webURL, SourceResourceID: "root",
		Metadata: map[string]string{
			"channel": types.ConnectorTypeBitbucket, "source_type": types.ConnectorTypeBitbucket,
			"bitbucket_repository": repo.UUID, "bitbucket_ref": ref, "bitbucket_commit": commit,
			"bitbucket_path": file, "bitbucket_url": webURL,
		},
	}
}

type collector struct{ items []types.FetchedItem }

func (c *collector) Emit(_ context.Context, item types.FetchedItem) error {
	c.items = append(c.items, item)
	return nil
}
func (*collector) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

// FetchAll provides the batch fallback for consumers without a stream handler.
func (connector *Connector) FetchAll(
	ctx context.Context, ds *types.DataSourceConfig, ids []string,
) ([]types.FetchedItem, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	copyDS := *ds
	copyDS.ResourceIDs = ids
	h := &collector{}
	_, err := connector.FetchFullStream(ctx, &copyDS, nil, h)
	return h.items, err
}

// FetchIncremental collects a snapshot delta for batch consumers.
func (connector *Connector) FetchIncremental(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	h := &collector{}
	next, err := connector.FetchStream(ctx, ds, old, h)
	return h.items, next, err
}
