package gitlab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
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
	if _, err := parseConfig(ds); err != nil {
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
	ref := p.DefaultBranch
	entries, err := c.client.tree(ctx, id, ref, dir)
	if err != nil {
		return nil, err
	}
	out := make([]types.Resource, 0, len(entries))
	for _, e := range entries {
		if e.Type == "tree" {
			out = append(out, types.Resource{ExternalID: id + ":" + e.Path, Name: e.Name, Type: "directory", ParentID: parent, HasChildren: true})
		}
	}
	return out, nil
}

func (c *Connector) ResolveResourceAncestors(context.Context, *types.DataSourceConfig, []string) ([]string, error) {
	return []string{}, nil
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
		ref := s.Ref
		if ref == "" {
			ref = p.DefaultBranch
		}
		head, err := c.client.commitSHA(ctx, s.ProjectID, ref)
		if err != nil {
			return nil, err
		}
		files, err := c.files(ctx, s.ProjectID, head, s.Paths)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			item, err := c.item(ctx, p, ref, file, head)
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
}

func (c *Connector) FetchIncremental(ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor, error) {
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
	next := cursor{Projects: map[string]string{}}
	for _, s := range cfg.Projects {
		p, err := c.client.project(ctx, s.ProjectID)
		if err != nil {
			return nil, nil, err
		}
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
			files, err := c.files(ctx, s.ProjectID, head, s.Paths)
			if err != nil {
				return nil, nil, err
			}
			for _, f := range files {
				item, err := c.item(ctx, p, ref, f, head)
				if err != nil {
					return nil, nil, err
				}
				out = append(out, item)
			}
		} else if previous != head {
			diff, err := c.compareChanges(ctx, s.ProjectID, previous, head)
			if err != nil {
				return nil, nil, err
			}
			for _, d := range diff.Diffs {
				if d.DeletedFile {
					if c.inScope(d.OldPath, s.Paths) && isSupportedFile(d.OldPath) {
						out = append(out, c.deleted(p, ref, d.OldPath))
					}
					continue
				}
				if d.RenamedFile && c.inScope(d.OldPath, s.Paths) && isSupportedFile(d.OldPath) {
					out = append(out, c.deleted(p, ref, d.OldPath))
				}
				if c.inScope(d.NewPath, s.Paths) && isSupportedFile(d.NewPath) {
					item, err := c.item(ctx, p, ref, d.NewPath, head)
					if err != nil {
						return nil, nil, err
					}
					out = append(out, item)
				}
			}
		}
		next.Projects[s.ProjectID] = head
	}
	raw, _ := json.Marshal(next)
	return out, &types.SyncCursor{LastSyncTime: time.Now().UTC(), ConnectorCursor: map[string]interface{}{"projects": next.Projects, "raw": string(raw)}}, nil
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
	next := cursor{Projects: make(map[string]string, len(cfg.Projects))}
	for projectID, commit := range prev.Projects {
		next.Projects[projectID] = commit
	}

	for _, selection := range cfg.Projects {
		project, err := c.client.project(ctx, selection.ProjectID)
		if err != nil {
			return nil, err
		}
		ref := selection.Ref
		if ref == "" {
			ref = project.DefaultBranch
		}
		head, err := c.client.commitSHA(ctx, selection.ProjectID, ref)
		if err != nil {
			return nil, err
		}

		previous := prev.Projects[selection.ProjectID]
		switch {
		case previous == "":
			err = c.streamFiles(ctx, project, ref, selection.Paths, h, head)
		case previous != head:
			err = c.streamChanges(ctx, project, ref, previous, head, selection.Paths, h)
		}
		if err != nil {
			return nil, err
		}
		if retries, ok := h.(datasource.GitLabRetryHandler); ok {
			pending, e := retries.PendingGitLabFiles(ctx, selection.ProjectID, ref)
			if e != nil {
				return nil, e
			}
			for _, failure := range pending {
				if !c.inScope(failure.Path, selection.Paths) {
					continue
				}
				// Current snapshot revalidation prevents an old failure publishing a
				// deleted/renamed/replaced source after restart or branch movement.
				item, e := c.item(ctx, project, ref, failure.Path, head)
				if e != nil {
					var api *apiError
					if errors.As(e, &api) && api.status == http.StatusNotFound {
						// A missing file is not proof of deletion (GitLab also masks
						// revoked access with 404). Retain the receipt and expose the
						// unresolved item; only an explicit delta can settle deletion.
						if observer, ok := h.(datasource.StreamObservationHandler); ok {
							observer.ObserveDocument("", failure.ExternalID, "gitlab_retry_wait")
						}
						continue
					}
					return nil, e
				}
				if failure.RetryCount >= 5 && failure.ContentSHA256 == item.Metadata["gitlab_content_sha256"] {
					if observer, ok := h.(datasource.StreamObservationHandler); ok {
						observer.ObserveDocument("", failure.ExternalID, "gitlab_retry_wait")
					}
					continue
				}
				if failure.CommitSHA == head && failure.NextRetryAt.After(time.Now()) {
					if observer, ok := h.(datasource.StreamObservationHandler); ok {
						observer.ObserveDocument("", failure.ExternalID, "gitlab_retry_wait")
					}
					continue
				}
				if err := h.Emit(ctx, item); err != nil {
					return nil, err
				}
			}
		}

		next.Projects[selection.ProjectID] = head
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
		LastSyncTime:    time.Now().UTC(),
		ConnectorCursor: map[string]interface{}{"projects": value.Projects, "raw": string(raw)},
	}
}

func (c *Connector) streamChanges(
	ctx context.Context, project *project, ref, from, to string, roots []string, h datasource.StreamHandler,
) error {
	diff, err := c.compareChanges(ctx, fmt.Sprint(project.ID), from, to)
	if err != nil {
		return err
	}
	for _, change := range diff.Diffs {
		if change.DeletedFile {
			if c.inScope(change.OldPath, roots) && isSupportedFile(change.OldPath) {
				if err := h.Emit(ctx, c.deleted(project, ref, change.OldPath, to)); err != nil {
					return err
				}
			}
			continue
		}
		if change.RenamedFile && c.inScope(change.OldPath, roots) && isSupportedFile(change.OldPath) {
			if err := h.Emit(ctx, c.deleted(project, ref, change.OldPath, to)); err != nil {
				return err
			}
		}
		if c.inScope(change.NewPath, roots) && isSupportedFile(change.NewPath) {
			if err := c.emitSnapshotFile(ctx, project, ref, change.NewPath, to, h); err != nil {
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

func (c *Connector) streamFiles(
	ctx context.Context, project *project, ref string, roots []string, h datasource.StreamHandler, snapshot ...string,
) error {
	readRef := ref
	if len(snapshot) > 0 {
		readRef = snapshot[0]
	}
	return c.walkFiles(ctx, fmt.Sprint(project.ID), readRef, roots, func(file string) error {
		return c.emitSnapshotFile(ctx, project, ref, file, readRef, h)
	})
}

func (c *Connector) emitSnapshotFile(
	ctx context.Context, p *project, ref, file, commit string, h datasource.StreamHandler,
) error {
	item, err := c.item(ctx, p, ref, file, commit)
	if err == nil {
		return h.Emit(ctx, item)
	}
	var api *apiError
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &api) && (api.status == http.StatusUnauthorized || api.status == http.StatusForbidden)) {
		return err
	}
	code := "download_failed"
	if errors.As(err, &api) {
		code = fmt.Sprintf("gitlab_http_%d", api.status)
	}
	// No cursor can advance unless the service durably owns this unavailable file.
	return h.Emit(ctx, types.FetchedItem{
		ExternalID: fmt.Sprintf("gitlab:%s:%d:%s:%s", c.canonicalBase, p.ID, ref, file),
		Title:      p.PathWithNamespace + "/" + file, FileName: knowledgeRelativePath(p.Name, ref, file),
		Metadata: map[string]string{
			"channel": "gitlab", "error": "GitLab file download unavailable", "gitlab_error_code": code,
			"gitlab_project_id": fmt.Sprint(p.ID), "gitlab_ref": ref, "gitlab_path": file, "gitlab_commit_sha": commit,
		},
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
	for _, r := range roots {
		if err := walk(r); err != nil {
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

func (c *Connector) item(
	ctx context.Context, p *project, ref, file string, snapshot ...string,
) (types.FetchedItem, error) {
	readRef := ref
	if len(snapshot) > 0 {
		readRef = snapshot[0]
	}
	body, err := c.client.raw(ctx, fmt.Sprint(p.ID), readRef, file)
	if err != nil {
		return types.FetchedItem{}, err
	}
	id := fmt.Sprintf("gitlab:%s:%d:%s:%s", c.canonicalBase, p.ID, ref, file)
	// UpdatedAt is intentionally left unset: the file's last commit time is not
	// fetched here, and a fetch timestamp would be a fabricated source time.
	hash := sha256.Sum256(body)
	return types.FetchedItem{
		ExternalID:       id,
		Title:            p.PathWithNamespace + "/" + file,
		FileName:         knowledgeRelativePath(p.Name, ref, file),
		Content:          body,
		ContentType:      http.DetectContentType(body),
		SourceResourceID: fmt.Sprint(p.ID),
		Metadata: map[string]string{
			"channel":               types.ConnectorTypeGitLab,
			"source_type":           "gitlab",
			"gitlab_project_id":     fmt.Sprint(p.ID),
			"gitlab_ref":            ref,
			"gitlab_commit_sha":     readRef,
			"gitlab_content_sha256": hex.EncodeToString(hash[:]),
			"gitlab_path":           file,
			"gitlab_url":            p.WebURL + "/-/blob/" + ref + "/" + file,
		},
	}, nil
}

// knowledgeRelativePath maps a repository file to the KB folder convention:
// <GitLab project name>-<branch>/<repository-relative file path>.
func knowledgeRelativePath(projectName, ref, file string) string {
	root := strings.TrimSpace(projectName) + "-" + strings.ReplaceAll(strings.TrimSpace(ref), "/", "-")
	return path.Join(root, file)
}

func (c *Connector) deleted(p *project, ref, file string, snapshot ...string) types.FetchedItem {
	commit := ref
	if len(snapshot) > 0 {
		commit = snapshot[0]
	}
	return types.FetchedItem{
		ExternalID: fmt.Sprintf("gitlab:%s:%d:%s:%s", c.canonicalBase, p.ID, ref, file), IsDeleted: true,
		Metadata: map[string]string{
			"channel": types.ConnectorTypeGitLab, "gitlab_path": file, "gitlab_ref": ref,
			"gitlab_project_id": fmt.Sprint(p.ID), "gitlab_commit_sha": commit,
		},
	}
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
