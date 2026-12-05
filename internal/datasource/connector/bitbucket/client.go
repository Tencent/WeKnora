// Package bitbucket imports selected Bitbucket Cloud repository directories.
package bitbucket

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	apiBase      = "https://api.bitbucket.org/2.0"
	maxJSONBytes = 16 << 20
	maxFileBytes = 32 << 20
	maxSyncBytes = 128 << 20
	maxTreeNodes = 10000
	maxPageCount = 1000
)

var (
	slugPattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	commitPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

type client struct {
	http       *http.Client
	repoPath   string
	token, ref string
	fileLimit  int64
	jsonLimit  int64
	byteLimit  int64
	nodeLimit  int
}

func newClient(ds *types.DataSourceConfig) (*client, error) {
	if ds == nil {
		return nil, datasource.ErrInvalidConfig
	}
	value := func(key string) string {
		s, _ := ds.Credentials[key].(string)
		return strings.TrimSpace(s)
	}
	workspace, repo, token, ref := value("workspace"), value("repository"), value("access_token"), value("ref")
	if !slugPattern.MatchString(workspace) || !slugPattern.MatchString(repo) || token == "" ||
		strings.ContainsAny(token+ref, "\r\n\x00") {
		return nil, fmt.Errorf("%w: workspace, repository slug and repository access token are required",
			datasource.ErrInvalidConfig)
	}
	httpClient := datasource.NewConnectorHTTPClient(30 * time.Second)
	// In particular, do not follow raw LFS redirects with repository credentials.
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{
		http: httpClient, repoPath: "/repositories/" + workspace + "/" + repo,
		token: token, ref: ref, fileLimit: maxFileBytes, jsonLimit: maxJSONBytes,
		byteLimit: maxSyncBytes, nodeLimit: maxTreeNodes,
	}, nil
}

type repository struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	MainBranch struct {
		Name string `json:"name"`
	} `json:"mainbranch"`
}

type treeEntry struct {
	Path       string   `json:"path"`
	Type       string   `json:"type"`
	Size       int64    `json:"size"`
	Attributes []string `json:"attributes"`
}

func (e treeEntry) ordinaryFile() bool {
	if e.Type != "commit_file" {
		return false
	}
	for _, attribute := range e.Attributes {
		if attribute == "link" || attribute == "subrepository" {
			return false
		}
	}
	return true
}

func (c *client) get(ctx context.Context, endpoint string, limit int64, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", accept)
	response, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bitbucket request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bitbucket API returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read Bitbucket response: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("bitbucket response exceeds %d bytes", limit)
	}
	return body, nil
}

func (c *client) getJSON(ctx context.Context, endpoint string, out any) error {
	body, err := c.get(ctx, endpoint, c.jsonLimit, "application/json")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("invalid Bitbucket JSON response")
	}
	return nil
}

func (c *client) snapshot(ctx context.Context) (*repository, string, string, error) {
	var repo repository
	if err := c.getJSON(ctx, c.repoPath, &repo); err != nil {
		return nil, "", "", err
	}
	ref := c.ref
	if ref == "" {
		ref = repo.MainBranch.Name
	}
	if repo.UUID == "" || ref == "" {
		return nil, "", "", fmt.Errorf("bitbucket repository has no identity or selected/default branch")
	}
	var commit struct {
		Hash string `json:"hash"`
	}
	if err := c.getJSON(ctx, c.repoPath+"/commit/"+url.PathEscape(ref), &commit); err != nil {
		return nil, "", "", err
	}
	if !commitPattern.MatchString(commit.Hash) {
		return nil, "", "", fmt.Errorf("bitbucket returned an invalid commit hash")
	}
	return &repo, ref, commit.Hash, nil
}

func escapePath(value string) string {
	parts := strings.Split(value, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func (c *client) sourcePath(commit, dir string) string {
	return c.repoPath + "/src/" + commit + "/" + escapePath(dir)
}

func validPath(value string) bool {
	return value != "" && value != "." && !strings.HasPrefix(value, "/") &&
		!strings.ContainsAny(value, "\\\r\n\x00") && path.Clean(value) == value &&
		value != ".." && !strings.HasPrefix(value, "../")
}

func (c *client) directory(ctx context.Context, commit, dir string) ([]treeEntry, error) {
	endpoint := c.sourcePath(commit, dir)
	if !strings.HasSuffix(endpoint, "/") {
		endpoint += "/"
	}
	listingURL, _ := url.Parse(apiBase + endpoint)
	listingPath := listingURL.Path
	listingEndpoint := endpoint
	endpoint += "?pagelen=100"
	var result []treeEntry
	seen := map[string]bool{}
	seenEntries := map[string]bool{}
	for hop := 0; endpoint != ""; hop++ {
		if hop >= maxPageCount || seen[endpoint] {
			return nil, fmt.Errorf("bitbucket directory pagination did not terminate")
		}
		seen[endpoint] = true
		var page struct {
			Values *[]treeEntry `json:"values"`
			Next   string       `json:"next"`
		}
		if err := c.getJSON(ctx, endpoint, &page); err != nil {
			return nil, err
		}
		if page.Values == nil {
			return nil, fmt.Errorf("bitbucket directory response is missing its listing")
		}
		for _, entry := range *page.Values {
			if !validPath(entry.Path) || path.Dir(entry.Path) != firstNonEmpty(dir, ".") ||
				(entry.Type != "commit_file" && entry.Type != "commit_directory") || entry.Size < 0 ||
				seenEntries[entry.Path] {
				return nil, fmt.Errorf("bitbucket returned an invalid directory entry")
			}
			seenEntries[entry.Path] = true
			result = append(result, entry)
		}
		if len(result) > c.nodeLimit {
			return nil, fmt.Errorf("bitbucket directory exceeds the entry limit")
		}
		endpoint = ""
		if page.Next != "" {
			next, err := url.Parse(page.Next)
			if err != nil || next.Scheme != "https" || next.Host != "api.bitbucket.org" ||
				next.User != nil || next.Fragment != "" ||
				strings.TrimSuffix(next.Path, "/") != strings.TrimSuffix(listingPath, "/") {
				return nil, fmt.Errorf("bitbucket returned an invalid pagination URL")
			}
			endpoint = listingEndpoint + "?" + next.RawQuery
		}
	}
	return result, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
