package gitlab

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"golang.org/x/sync/errgroup"
)

type ReadTarget struct{ ProjectID, Ref, Path string }

// VerifyReadAccess checks live GitLab identity and each exact selected file.
// The caller retains all platform grants and canonical source-version checks.
// No positive result is cached across calls or reused at the output boundary.
func VerifyReadAccess(ctx context.Context, config *types.DataSourceConfig, targets []ReadTarget) error {
	defer perftrace.Measure(ctx, perftrace.GitLabAuthorization)()
	c, err := NewConnector().configured(config)
	if err != nil {
		return err
	}
	cfg, err := parseConfig(config)
	if err != nil {
		return err
	}
	var user struct {
		ID    int64  `json:"id"`
		State string `json:"state"`
	}
	if err := c.client.get(ctx, "/user", &user); err != nil {
		return err
	}
	if user.ID < 1 || user.State != "active" {
		return errors.New("GitLab identity unavailable")
	}
	projects := map[string]*project{}
	for _, target := range targets {
		if _, ok := projects[target.ProjectID]; ok {
			continue
		}
		p, err := c.client.project(ctx, target.ProjectID)
		if err != nil {
			return err
		}
		if strconv.FormatInt(p.ID, 10) != target.ProjectID {
			return errors.New("GitLab project identity mismatch")
		}
		projects[target.ProjectID] = p
	}
	seen := map[ReadTarget]bool{}
	var unique []ReadTarget
	for _, target := range targets {
		if target.Ref == "" || target.Path == "" {
			return errors.New("GitLab file identity incomplete")
		}
		selected := false
		for _, s := range cfg.Projects {
			ref := s.Ref
			if ref == "" {
				ref = projects[target.ProjectID].DefaultBranch
			}
			if s.ProjectID == target.ProjectID && ref == target.Ref && c.inScope(target.Path, s.Paths) {
				selected = true
				break
			}
		}
		if !selected {
			return errors.New("GitLab file outside selected scope")
		}
		duplicate := seen[target]
		seen[target] = true
		if duplicate {
			continue
		}
		unique = append(unique, target)
	}
	g, work := errgroup.WithContext(ctx)
	g.SetLimit(8)
	for _, target := range unique {
		g.Go(func() error {
			ep := "/projects/" + projectPath(target.ProjectID) + "/repository/files/" + gitlabFilePathEscape(target.Path) + "?ref=" + url.QueryEscape(target.Ref)
			req, err := http.NewRequestWithContext(work, http.MethodHead, c.client.baseURL+ep, nil)
			if err != nil {
				return err
			}
			req.Header.Set("PRIVATE-TOKEN", c.client.token)
			response, err := c.client.http.Do(req)
			if err != nil {
				return errors.New("GitLab file authorization unavailable")
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				return &apiError{endpoint: "file authorization", status: response.StatusCode}
			}
			return nil
		})
	}
	return g.Wait()
}
