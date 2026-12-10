// Package gitlabauth is a leaf shared by repositories and connectors. It must
// not import datasource scheduling/services (including their test dependencies).
package gitlabauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"golang.org/x/sync/errgroup"
)

// ReadTarget identifies the exact project, ref, path and stored source hash.
type ReadTarget struct{ ProjectID, Ref, Path, FileHash string }

type selection struct {
	ProjectID string   `json:"project_id"`
	Ref       string   `json:"ref"`
	Paths     []string `json:"paths"`
}

// VerifyReadAccess checks the live identity, selected scope and each file's readability.
func VerifyReadAccess(ctx context.Context, config *types.DataSourceConfig, targets []ReadTarget) error {
	defer perftrace.Measure(ctx, perftrace.GitLabAuthorization)()
	if config == nil || len(targets) > 2048 {
		return errors.New("GitLab authorization input unavailable")
	}
	base, _ := config.Credentials["base_url"].(string)
	token, _ := config.Credentials["access_token"].(string)
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || token == "" {
		return errors.New("GitLab credentials unavailable")
	}
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	if !strings.HasSuffix(base, "/api/v4") {
		base += "/api/v4"
	}
	if err := utils.ValidateURLForSSRFWithResolver(ctx, base, nil); err != nil {
		return errors.New("GitLab endpoint unavailable")
	}
	transport := utils.DefaultSSRFSafeHTTPClientConfig()
	transport.Timeout = 10 * time.Second
	client := utils.NewSSRFSafeHTTPClient(transport)
	// A login page or another origin returning 200 cannot attest GitLab access.
	// API authorization must be answered by the configured endpoint itself.
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return errors.New("GitLab authorization redirect refused")
	}
	request := func(work context.Context, method, endpoint string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(work, method, base+endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("PRIVATE-TOKEN", token)
		response, err := client.Do(req)
		if err != nil {
			return nil, errors.New("GitLab authorization request unavailable")
		}
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			return nil, fmt.Errorf("GitLab authorization HTTP %d", response.StatusCode)
		}
		return response, nil
	}
	get := func(endpoint string, value any) error {
		response, err := request(ctx, http.MethodGet, endpoint)
		if err != nil {
			return err
		}
		defer func() { _ = response.Body.Close() }()
		return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(value)
	}
	var user struct {
		ID    int64  `json:"id"`
		State string `json:"state"`
	}
	if err := get("/user", &user); err != nil {
		return err
	}
	if user.ID < 1 || user.State != "active" {
		return errors.New("GitLab identity unavailable")
	}
	var selections []selection
	raw, err := json.Marshal(config.Settings["projects"])
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &selections) != nil || len(selections) == 0 || len(selections) > 128 {
		return errors.New("GitLab selected scope unavailable")
	}
	type project struct {
		ID            int64  `json:"id"`
		DefaultBranch string `json:"default_branch"`
	}
	projects := map[string]project{}
	for _, target := range targets {
		if _, ok := projects[target.ProjectID]; ok {
			continue
		}
		if id, err := strconv.ParseUint(target.ProjectID, 10, 64); err != nil || id == 0 {
			return errors.New("GitLab project identity unavailable")
		}
		var p project
		if err := get("/projects/"+target.ProjectID, &p); err != nil {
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
		for _, s := range selections {
			ref := s.Ref
			if ref == "" {
				ref = projects[target.ProjectID].DefaultBranch
			}
			if s.ProjectID != target.ProjectID || ref != target.Ref {
				continue
			}
			if len(s.Paths) == 0 {
				selected = true
			}
			for _, root := range s.Paths {
				if root == "" || target.Path == root ||
					strings.HasPrefix(target.Path, strings.TrimRight(root, "/")+"/") {
					selected = true
				}
			}
		}
		if !selected {
			return errors.New("GitLab file outside selected scope")
		}
		if !seen[target] {
			seen[target] = true
			unique = append(unique, target)
		}
	}
	g, work := errgroup.WithContext(ctx)
	g.SetLimit(8)
	for _, target := range unique {
		g.Go(func() error {
			endpoint := "/projects/" + target.ProjectID + "/repository/files/" + EscapeFilePath(target.Path) +
				"?ref=" + url.QueryEscape(target.Ref)
			response, err := request(work, http.MethodHead, endpoint)
			if err != nil {
				return err
			}
			defer func() { _ = response.Body.Close() }()
			if response.Header.Get("X-Gitlab-Size") == "0" && target.FileHash != "d41d8cd98f00b204e9800998ecf8427e" {
				return errors.New("GitLab source was cleared; prior nonempty version unavailable")
			}
			return nil
		})
	}
	return g.Wait()
}
