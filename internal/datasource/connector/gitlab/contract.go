package gitlab

import (
	"context"
	"fmt"
	"net/url"

	"github.com/Tencent/WeKnora/internal/types"
)

var _ interface {
	FetchContract(ctx context.Context, config *types.DataSourceConfig) ([]byte, string, error)
} = (*Connector)(nil)

// FetchContract downloads the export-tool declaration XML configured under
// settings.export_contract. It is intentionally not routed through the file
// tree walk: gitLabSupportedFileExtensions excludes .xml so the file can never
// be picked or ingested as a knowledge document.
//
// The revision is the commit SHA of the last commit that touched the file. It
// changes exactly when the contract changes, which is what lets a sync decide
// whether already-indexed workbooks must be re-ingested.
func (c *Connector) FetchContract(ctx context.Context, ds *types.DataSourceConfig) ([]byte, string, error) {
	configured, err := c.configured(ds)
	if err != nil {
		return nil, "", err
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, "", err
	}
	if cfg.Contract == nil {
		return nil, "", nil
	}
	sel := cfg.Contract
	project, err := configured.client.project(ctx, sel.ProjectID)
	if err != nil {
		return nil, "", err
	}
	ref := sel.Ref
	if ref == "" {
		ref = project.DefaultBranch
	}
	content, err := configured.client.raw(ctx, fmt.Sprint(project.ID), ref, sel.Path)
	if err != nil {
		return nil, "", err
	}
	revision, err := configured.client.fileCommitSHA(ctx, fmt.Sprint(project.ID), ref, sel.Path)
	if err != nil {
		return nil, "", err
	}
	return content, revision, nil
}

// fileCommitSHA returns the SHA of the most recent commit touching one file, so
// an unrelated commit in the same project does not invalidate the contract.
func (c *client) fileCommitSHA(ctx context.Context, id, ref, file string) (string, error) {
	q := url.Values{"ref_name": {ref}, "path": {file}, "per_page": {"1"}}
	var commits []struct {
		ID string `json:"id"`
	}
	endpoint := "/projects/" + projectPath(id) + "/repository/commits"
	if err := c.get(ctx, endpoint+"?"+q.Encode(), &commits); err != nil {
		return "", err
	}
	if len(commits) == 0 {
		return "", nil
	}
	return commits[0].ID, nil
}
