package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

var _ datasource.StreamingConnector = (*Connector)(nil)

type Connector struct {
	client        *client
	canonicalBase string
}

// NewConnector creates a stateless connector. Each data source provides its
// own GitLab URL and access token in its encrypted credentials.
func NewConnector() *Connector    { return &Connector{} }
func (c *Connector) Type() string { return types.ConnectorTypeGitLab }

func (c *Connector) configured(ds *types.DataSourceConfig) (*Connector, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	baseURL, _ := ds.Credentials["base_url"].(string)
	token, _ := ds.Credentials["access_token"].(string)
	client, err := newClient(baseURL, token)
	if err != nil {
		return nil, err
	}
	return &Connector{client: client, canonicalBase: client.baseURL}, nil
}

func (c *Connector) Validate(ctx context.Context, ds *types.DataSourceConfig) error {
	configured, err := c.configured(ds)
	if err != nil {
		return err
	}
	if err := configured.client.ping(ctx); err != nil {
		return err
	}
	if ds != nil {
		if _, ok := ds.Settings["projects"]; ok {
			if _, err := parseConfig(ds); err != nil {
				return err
			}
		}
	}
	return nil
}
func (c *Connector) ListResources(ctx context.Context, ds *types.DataSourceConfig, parent string) ([]types.Resource, error) {
	var err error
	if c, err = c.configured(ds); err != nil {
		return nil, err
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	if parent == "" {
		ps, err := c.client.projects(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]types.Resource, 0, len(ps))
		for _, p := range ps {
			out = append(out, types.Resource{ExternalID: fmt.Sprint(p.ID), Name: p.PathWithNamespace, Type: "project", URL: p.WebURL, HasChildren: true})
		}
		return out, nil
	}
	id, dir := splitResourceID(parent)
	p, err := c.client.project(ctx, id)
	if err != nil {
		return nil, err
	}
	repoID := fmt.Sprint(p.ID)
	ref := p.DefaultBranch
	for _, selected := range cfg.Projects {
		if selected.ProjectID == id || selected.ProjectID == repoID || selected.ProjectID == p.PathWithNamespace {
			if selected.Ref != "" {
				ref = selected.Ref
			}
			break
		}
	}
	entries, err := c.client.tree(ctx, repoID, ref, dir)
	if err != nil {
		return nil, err
	}
	out := make([]types.Resource, 0, len(entries))
	for _, e := range entries {
		switch e.Type {
		case "tree":
			out = append(out, types.Resource{
				ExternalID: repoID + ":" + e.Path, Name: e.Name, Type: "directory",
				ParentID: parent, HasChildren: true,
			})
		case "blob":
			if isSupportedFile(e.Path) {
				out = append(out, types.Resource{
					ExternalID: repoID + ":" + e.Path, Name: e.Name, Type: "file",
					ParentID: parent, HasChildren: false,
				})
			}
		}
	}
	return out, nil
}

// ResolveResourceAncestors derives the directory chain from repository paths,
// so an existing nested selection can be revealed after reopening the picker.
func (c *Connector) ResolveResourceAncestors(
	_ context.Context, _ *types.DataSourceConfig, ids []string,
) ([]string, error) {
	seen := map[string]struct{}{}
	for _, id := range ids {
		repoID, file := splitResourceID(id)
		for dir := path.Dir(file); dir != "." && dir != ""; dir = path.Dir(dir) {
			seen[repoID+":"+dir] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
func (c *Connector) FetchAll(ctx context.Context, ds *types.DataSourceConfig, _ []string) ([]types.FetchedItem, error) {
	var err error
	if c, err = c.configured(ds); err != nil {
		return nil, err
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	var out []types.FetchedItem
	for _, s := range cfg.Projects {
		p, err := c.client.project(ctx, s.ProjectID)
		if err != nil {
			return nil, err
		}
		p.pathTypes = s.PathTypes
		p.configKeys = s.ConfigKeys
		ref := s.Ref
		if ref == "" {
			ref = p.DefaultBranch
		}
		files, err := c.filesSelected(ctx, s.ProjectID, ref, s.Paths, s.ExcludedPaths)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			item, err := c.item(ctx, p, ref, file)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
	}
	return out, nil
}

type cursor struct {
	Projects map[string]string `json:"projects"`
	// Paths records the directory selection per project at the time the
	// cursor was written. It lets an incremental sync tell a scope
	// expansion apart from an unchanged selection when the project HEAD
	// has not moved: files under newly added paths must be imported even
	// though no commit changed. Absent for cursors written before this
	// field existed; those are treated as unknown scope.
	Paths         map[string][]string                       `json:"paths"`
	ExcludedPaths map[string][]string                       `json:"excluded_paths"`
	PathTypes     map[string]map[string]documentType        `json:"path_types,omitempty"`
	ConfigKeys    map[string]map[string]map[string][]string `json:"config_keys,omitempty"`
}

// addedPaths returns the roots of current that were not covered by the
// previously recorded selection. A current root is covered when it equals
// a recorded root or lies underneath one. When the previous selection is
// unknown (legacy cursor without recorded paths), the whole current
// selection is returned so the next sync re-imports it once; re-imported
// items upsert by ExternalID, they do not duplicate.
func addedPaths(prev []string, recorded bool, current []string) []string {
	if !recorded {
		return current
	}
	if len(prev) == 0 {
		// Whole repository was selected before: everything is covered.
		return nil
	}
	if len(current) == 0 {
		// Selection widened to the whole repository.
		return []string{""}
	}
	var added []string
	for _, p := range current {
		covered := false
		for _, r := range prev {
			if p == r || strings.HasPrefix(p, r+"/") {
				covered = true
				break
			}
		}
		if !covered {
			added = append(added, p)
		}
	}
	return added
}

// documentTypeChanged compares policy, not how it was serialized. Older cursors
// lack path_types; an implicit requirement and an explicit one are equivalent
// for rescan planning. This does not retroactively reindex legacy workbooks.
func documentTypeChanged(prev, current map[string]documentType, file string) bool {
	before, after := resolveDocumentType(prev, file), resolveDocumentType(current, file)
	if before == "" {
		before = documentTypeRequirement
	}
	if after == "" {
		after = documentTypeRequirement
	}
	return before != after
}

// incrementalScan separates scope expansion from policy changes. The same
// predicate filters the tree walk and suppresses duplicate commit-diff items.
func (prev cursor) incrementalScan(s projectSelection) ([]string, func(string) bool) {
	prevPaths, recorded := prev.Paths[s.ProjectID]
	added := addedPaths(prevPaths, recorded, s.Paths)
	if !reflect.DeepEqual(prev.ExcludedPaths[s.ProjectID], s.ExcludedPaths) ||
		(len(s.ExcludedPaths) > 0 && !reflect.DeepEqual(prevPaths, s.Paths)) {
		added = []string{""}
	}
	oldTypes := prev.PathTypes[s.ProjectID]
	scan := append([]string(nil), added...)
	if !pathCoveredByRoots("", scan) {
		add := func(key string) {
			if selectionContains(key, s.Paths, s.ExcludedPaths) && documentTypeChanged(oldTypes, s.PathTypes, key) {
				scan = append(scan, key)
			}
		}
		for key := range oldTypes {
			add(key)
		}
		for key := range s.PathTypes {
			add(key)
		}
		for _, root := range s.Paths {
			add(root)
		}
	}
	return scan, func(file string) bool {
		return pathCoveredByRoots(file, added) || documentTypeChanged(oldTypes, s.PathTypes, file)
	}
}

// pathCoveredByRoots reports whether file falls under one of roots, where an
// empty root ("") represents the whole repository.
func pathCoveredByRoots(file string, roots []string) bool {
	for _, r := range roots {
		if r == "" || file == r || strings.HasPrefix(file, r+"/") {
			return true
		}
	}
	return false
}

// FetchIncremental returns changed files since the previous sync cursor and
// imports any newly selected directory roots for the configured projects.
func (c *Connector) FetchIncremental(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	var err error
	if c, err = c.configured(ds); err != nil {
		return nil, nil, err
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, nil, err
	}
	prev := cursor{Projects: map[string]string{}}
	if old != nil {
		b, _ := json.Marshal(old.ConnectorCursor)
		_ = json.Unmarshal(b, &prev)
		if prev.Projects == nil {
			prev.Projects = map[string]string{}
		}
	}
	var out []types.FetchedItem
	next := cursor{
		Projects:      map[string]string{},
		Paths:         map[string][]string{},
		ExcludedPaths: map[string][]string{},
		PathTypes:     map[string]map[string]documentType{},
		ConfigKeys:    map[string]map[string]map[string][]string{},
	}
	for _, s := range cfg.Projects {
		p, err := c.client.project(ctx, s.ProjectID)
		if err != nil {
			return nil, nil, err
		}
		p.pathTypes = s.PathTypes
		p.configKeys = s.ConfigKeys
		ref := s.Ref
		if ref == "" {
			ref = p.DefaultBranch
		}
		head, err := c.client.commitSHA(ctx, s.ProjectID, ref)
		if err != nil {
			return nil, nil, err
		}
		previous := prev.Projects[s.ProjectID]
		if previous == "" {
			files, err := c.filesSelected(ctx, s.ProjectID, ref, s.Paths, s.ExcludedPaths)
			if err != nil {
				return nil, nil, err
			}
			for _, f := range files {
				item, err := c.item(ctx, p, ref, f)
				if err != nil {
					return nil, nil, err
				}
				out = append(out, item)
			}
		} else {
			scan, rescan := prev.incrementalScan(s)
			if previous != head {
				diff, err := c.compareChanges(ctx, s.ProjectID, previous, head)
				if err != nil {
					return nil, nil, err
				}
				for _, d := range diff.Diffs {
					if d.DeletedFile {
						if selectionContains(d.OldPath, s.Paths, s.ExcludedPaths) && isSupportedFile(d.OldPath) {
							out = append(out, c.deleted(p, ref, d.OldPath))
						}
						continue
					}
					if d.RenamedFile && selectionContains(d.OldPath, s.Paths, s.ExcludedPaths) && isSupportedFile(d.OldPath) {
						out = append(out, c.deleted(p, ref, d.OldPath))
					}
					if selectionContains(d.NewPath, s.Paths, s.ExcludedPaths) && isSupportedFile(d.NewPath) &&
						!rescan(d.NewPath) {
						item, err := c.item(ctx, p, ref, d.NewPath)
						if err != nil {
							return nil, nil, err
						}
						out = append(out, item)
					}
				}
			}
			if len(scan) > 0 {
				files, err := c.filesForSelection(ctx, s.ProjectID, ref, scan, s.Paths, s.ExcludedPaths, rescan)
				if err != nil {
					return nil, nil, err
				}
				for _, f := range files {
					item, err := c.item(ctx, p, ref, f)
					if err != nil {
						return nil, nil, err
					}
					out = append(out, item)
				}
			}
		}
		next.Projects[s.ProjectID] = head
		next.Paths[s.ProjectID] = s.Paths
		next.ExcludedPaths[s.ProjectID] = s.ExcludedPaths
		if len(s.PathTypes) > 0 {
			next.PathTypes[s.ProjectID] = s.PathTypes
		}
		if len(s.ConfigKeys) > 0 {
			next.ConfigKeys[s.ProjectID] = s.ConfigKeys
		}
	}
	return out, gitLabCursor(next), nil
}

// FetchStream is the production sync path. It emits each supported repository
// file as soon as it is read, so large GitLab projects do not accumulate their
// contents in memory. The service prefers this method for StreamingConnector
// implementations; FetchAll and FetchIncremental remain compatibility methods
// required by the base Connector interface.
func (c *Connector) FetchStream(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	var err error
	if c, err = c.configured(ds); err != nil {
		return nil, err
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	prev := cursor{Projects: map[string]string{}}
	if old != nil {
		b, _ := json.Marshal(old.ConnectorCursor)
		_ = json.Unmarshal(b, &prev)
		if prev.Projects == nil {
			prev.Projects = map[string]string{}
		}
	}
	next := cursor{
		Projects:      make(map[string]string, len(cfg.Projects)),
		Paths:         make(map[string][]string, len(cfg.Projects)),
		ExcludedPaths: make(map[string][]string, len(cfg.Projects)),
		PathTypes:     make(map[string]map[string]documentType, len(cfg.Projects)),
		ConfigKeys:    make(map[string]map[string]map[string][]string, len(cfg.Projects)),
	}
	for projectID, commit := range prev.Projects {
		next.Projects[projectID] = commit
	}
	for projectID, paths := range prev.Paths {
		next.Paths[projectID] = paths
	}
	for projectID, paths := range prev.ExcludedPaths {
		next.ExcludedPaths[projectID] = paths
	}

	for projectID, policies := range prev.PathTypes {
		next.PathTypes[projectID] = policies
	}
	for projectID, keys := range prev.ConfigKeys {
		next.ConfigKeys[projectID] = keys
	}

	for _, selection := range cfg.Projects {
		project, err := c.client.project(ctx, selection.ProjectID)
		if err != nil {
			return nil, err
		}
		project.pathTypes = selection.PathTypes
		project.configKeys = selection.ConfigKeys
		ref := selection.Ref
		if ref == "" {
			ref = project.DefaultBranch
		}
		head, err := c.client.commitSHA(ctx, selection.ProjectID, ref)
		if err != nil {
			return nil, err
		}

		previous := prev.Projects[selection.ProjectID]
		if previous == "" {
			err = c.streamFilesSelected(ctx, project, ref, selection.Paths, selection.Paths, selection.ExcludedPaths, nil, h)
		} else {
			scan, rescan := prev.incrementalScan(selection)
			if previous != head {
				err = c.streamChanges(ctx, project, ref, previous, head, selection.Paths, selection.ExcludedPaths, rescan, h)
			}
			if err == nil && len(scan) > 0 {
				err = c.streamFilesSelected(ctx, project, ref, scan, selection.Paths, selection.ExcludedPaths, rescan, h)
			}
		}
		if err != nil {
			return nil, err
		}

		next.Projects[selection.ProjectID] = head
		next.Paths[selection.ProjectID] = selection.Paths
		next.ExcludedPaths[selection.ProjectID] = selection.ExcludedPaths
		if len(selection.PathTypes) > 0 {
			next.PathTypes[selection.ProjectID] = selection.PathTypes
		} else {
			delete(next.PathTypes, selection.ProjectID)
		}
		if len(selection.ConfigKeys) > 0 {
			next.ConfigKeys[selection.ProjectID] = selection.ConfigKeys
		} else {
			delete(next.ConfigKeys, selection.ProjectID)
		}
		checkpoint := gitLabCursor(next)
		if err := h.Checkpoint(ctx, checkpoint); err != nil {
			return nil, err
		}
	}
	return gitLabCursor(next), nil
}

func gitLabCursor(value cursor) *types.SyncCursor {
	raw, _ := json.Marshal(value)
	return &types.SyncCursor{
		LastSyncTime: time.Now().UTC(),
		ConnectorCursor: map[string]interface{}{
			"projects":       value.Projects,
			"paths":          value.Paths,
			"excluded_paths": value.ExcludedPaths,
			"path_types":     value.PathTypes,
			"config_keys":    value.ConfigKeys,
			"raw":            string(raw),
		},
	}
}

func (c *Connector) streamChanges(
	ctx context.Context, project *project, ref, from, to string,
	roots, excludes []string, rescan func(string) bool, h datasource.StreamHandler,
) error {
	diff, err := c.compareChanges(ctx, fmt.Sprint(project.ID), from, to)
	if err != nil {
		return err
	}
	for _, change := range diff.Diffs {
		if change.DeletedFile {
			if selectionContains(change.OldPath, roots, excludes) && isSupportedFile(change.OldPath) {
				if err := h.Emit(ctx, c.deleted(project, ref, change.OldPath)); err != nil {
					return err
				}
			}
			continue
		}
		if change.RenamedFile && selectionContains(change.OldPath, roots, excludes) && isSupportedFile(change.OldPath) {
			if err := h.Emit(ctx, c.deleted(project, ref, change.OldPath)); err != nil {
				return err
			}
		}
		if selectionContains(change.NewPath, roots, excludes) && isSupportedFile(change.NewPath) &&
			!rescan(change.NewPath) {
			item, err := c.item(ctx, project, ref, change.NewPath)
			if err != nil {
				return err
			}
			if err := h.Emit(ctx, item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Connector) compareChanges(ctx context.Context, projectID, from, to string) (*comparison, error) {
	diff, err := c.client.compare(ctx, projectID, from, to)
	if err != nil {
		return nil, fmt.Errorf("gitlab compare project %s: %w", projectID, err)
	}
	if diff.CompareTimeout {
		return nil, fmt.Errorf("gitlab compare project %s timed out", projectID)
	}
	return diff, nil
}

// selectionContains applies the most specific include or exclude rule.
func selectionContains(file string, roots, excludes []string) bool {
	best := -1
	included := false
	if len(roots) == 0 {
		best, included = 0, true
	}
	for _, r := range roots {
		if r == "" || file == r || strings.HasPrefix(file, r+"/") {
			if len(r) > best {
				best, included = len(r), true
			}
		}
	}
	for _, r := range excludes {
		if r == "" || file == r || strings.HasPrefix(file, r+"/") {
			if len(r) >= best {
				best, included = len(r), false
			}
		}
	}
	return included
}
func (c *Connector) streamFilesSelected(ctx context.Context, project *project, ref string, scan, roots, excludes []string, rescan func(string) bool, h datasource.StreamHandler) error {
	scan = collapsePaths(scan)
	return c.walkFiles(ctx, fmt.Sprint(project.ID), ref, scan, func(file string) error {
		if !selectionContains(file, roots, excludes) || (rescan != nil && !rescan(file)) {
			return nil
		}
		item, err := c.item(ctx, project, ref, file)
		if err != nil {
			return err
		}
		return h.Emit(ctx, item)
	})
}
func (c *Connector) filesSelected(ctx context.Context, id, ref string, roots, excludes []string) ([]string, error) {
	return c.filesForSelection(ctx, id, ref, roots, roots, excludes, nil)
}
func (c *Connector) filesForSelection(ctx context.Context, id, ref string, scan, roots, excludes []string, rescan func(string) bool) ([]string, error) {
	var out []string
	scan = collapsePaths(scan)
	err := c.walkFiles(ctx, id, ref, scan, func(file string) error {
		if selectionContains(file, roots, excludes) && (rescan == nil || rescan(file)) {
			out = append(out, file)
		}
		return nil
	})
	return out, err
}

func (c *Connector) streamFiles(
	ctx context.Context, project *project, ref string, roots []string, h datasource.StreamHandler,
) error {
	return c.walkFiles(ctx, fmt.Sprint(project.ID), ref, roots, func(file string) error {
		item, err := c.item(ctx, project, ref, file)
		if err != nil {
			return err
		}
		return h.Emit(ctx, item)
	})
}

func (c *Connector) files(ctx context.Context, id, ref string, roots []string) ([]string, error) {
	var out []string
	err := c.walkFiles(ctx, id, ref, roots, func(file string) error {
		out = append(out, file)
		return nil
	})
	return out, err
}

// walkFiles visits supported blobs while traversing the selected directories.
// It deliberately does not collect paths, keeping streaming sync memory bounded
// by the traversal depth plus the current file body.
func (c *Connector) walkFiles(ctx context.Context, id, ref string, roots []string, visit func(string) error) error {
	if len(roots) == 0 {
		roots = []string{""}
	}
	var walk func(string) error
	walk = func(dir string) error {
		entries, err := c.client.tree(ctx, id, ref, dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Type == "tree" {
				if err := walk(e.Path); err != nil {
					return err
				}
			} else if e.Type == "blob" && isSupportedFile(e.Path) {
				if err := visit(e.Path); err != nil {
					return err
				}
			}
		}
		return nil
	}
	// A picker selection can be a file, not only a directory. GitLab's tree
	// endpoint treats path as a directory, so try the parent listing when the
	// selected path itself has no tree entries.
	walkSelection := func(root string) error {
		if root == "" {
			return walk("")
		}
		// Resolve the selection against its parent first. A file that is also
		// a directory prefix (e.g. docs/guide.md and docs/guide.md.d) must not
		// be expanded as a directory.
		parent := path.Dir(root)
		if parent == "." {
			parent = ""
		}
		parentEntries, parentErr := c.client.tree(ctx, id, ref, parent)
		if parentErr == nil {
			for _, e := range parentEntries {
				if e.Path != root {
					continue
				}
				if e.Type == "blob" {
					if isSupportedFile(e.Path) {
						return visit(e.Path)
					}
					return nil
				}
				if e.Type == "tree" {
					return walk(e.Path)
				}
			}
		}
		if parentErr != nil {
			var apiErr *apiError
			if !errors.As(parentErr, &apiErr) ||
				(apiErr.status != http.StatusNotFound && apiErr.status != http.StatusBadRequest) {
				return parentErr
			}
		}
		// The parent listing can be empty for a ref/path combination a fake or
		// older backend still resolves through the scoped tree endpoint. Only
		// treat the selection as a directory when that probe returns entries.
		entries, err := c.client.tree(ctx, id, ref, root)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Type == "tree" {
				if err := walk(e.Path); err != nil {
					return err
				}
			} else if e.Type == "blob" && isSupportedFile(e.Path) {
				if err := visit(e.Path); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, r := range roots {
		if err := walkSelection(r); err != nil {
			return err
		}
	}
	return nil
}

func isSupportedFile(file string) bool {
	_, ok := gitLabSupportedFileExtensions[strings.ToLower(path.Ext(file))]
	return ok
}

// gitLabSupportedFileExtensions limits repository sync to formats the current
// knowledge import pipeline can process. This is intentionally connector-local:
// GitLab exposes arbitrary repository blobs, unlike document-centric sources.
var gitLabSupportedFileExtensions = map[string]struct{}{
	".pdf": {}, ".txt": {}, ".docx": {}, ".doc": {}, ".epub": {},
	".html": {}, ".htm": {}, ".mhtml": {}, ".md": {}, ".markdown": {}, ".mdx": {},
	".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {},
	".csv": {}, ".xlsx": {}, ".xls": {}, ".pptx": {}, ".ppt": {}, ".json": {},
	".mp3": {}, ".wav": {}, ".m4a": {}, ".flac": {}, ".ogg": {},
}

func (c *Connector) item(ctx context.Context, p *project, ref, file string) (types.FetchedItem, error) {
	body, err := c.client.raw(ctx, fmt.Sprint(p.ID), ref, file)
	if err != nil {
		return types.FetchedItem{}, err
	}
	id := fmt.Sprintf("gitlab:%s:%d:%s:%s", c.canonicalBase, p.ID, ref, file)
	title := p.PathWithNamespace + "/" + file
	// A file emptied by a commit still exists at this path, and ingestion reads
	// an item with no content and no URL as "nothing to sync" (see
	// datasource_service applyFetchedItem): the sync is acknowledged as
	// successful while the body indexed from an earlier commit stays fully
	// searchable. Nothing revisits it afterwards either — a full sync sees the
	// file present in the tree, and an incremental sync only walks the diffs of
	// commits newer than the recorded head, which the emptying commit already
	// moved past.
	//
	// Emitting the file's path as its content replaces the stale body instead,
	// which is what the Notion (b9be7d0d), Confluence and IMA (b71b31c8)
	// connectors already do for the same case. The check is on length alone, not
	// on TrimSpace: a blob that holds only whitespace still carries content the
	// repository has, and only a zero-byte blob has none.
	if len(body) == 0 {
		logger.Infof(ctx, "[GitLab] %s is empty, syncing its path only", title)
		body = []byte("# " + title + "\n")
	}
	kind := resolveDocumentType(p.pathTypes, file)
	// UpdatedAt is intentionally left unset: the file's last commit time is not
	// fetched here, and a fetch timestamp would be a fabricated source time.
	item := types.FetchedItem{
		ExternalID:       id,
		Title:            title,
		FileName:         knowledgeRelativePath(p.Name, ref, file),
		Content:          body,
		ContentType:      "text/plain",
		SourceResourceID: fmt.Sprint(p.ID),
		Metadata: map[string]string{
			"channel":           types.ConnectorTypeGitLab,
			"source_type":       "gitlab",
			"gitlab_project_id": fmt.Sprint(p.ID),
			"gitlab_ref":        ref,
			"gitlab_path":       file,
			"gitlab_url":        p.WebURL + "/-/blob/" + ref + "/" + file,
		},
	}
	if kind != "" {
		item.Metadata[types.MetaKeyGitLabDocumentType] = string(kind)
		item.RetryOnFailure = kind == documentTypeConfig
		if keys := p.configKeys[file]; kind == documentTypeConfig && len(keys) > 0 {
			if raw, err := json.Marshal(keys); err == nil {
				item.Metadata[types.MetaKeyGitLabConfigKeys] = string(raw)
			}
		}
	}
	return item, nil
}

// knowledgeRelativePath maps a repository file to the KB folder convention:
// <GitLab project name>-<branch>/<repository-relative file path>.
func knowledgeRelativePath(projectName, ref, file string) string {
	root := strings.TrimSpace(projectName) + "-" + strings.ReplaceAll(strings.TrimSpace(ref), "/", "-")
	return path.Join(root, file)
}
func (c *Connector) deleted(p *project, ref, file string) types.FetchedItem {
	return types.FetchedItem{ExternalID: fmt.Sprintf("gitlab:%s:%d:%s:%s", c.canonicalBase, p.ID, ref, file), IsDeleted: true, Metadata: map[string]string{"channel": types.ConnectorTypeGitLab, "gitlab_path": file}}
}
func (c *Connector) inScope(file string, roots []string) bool {
	if len(roots) == 0 {
		return true
	}
	for _, r := range roots {
		if file == r || strings.HasPrefix(file, r+"/") {
			return true
		}
	}
	return false
}
func splitResourceID(value string) (string, string) {
	parts := strings.SplitN(value, ":", 2)
	if len(parts) == 1 {
		return value, ""
	}
	return parts[0], parts[1]
}
