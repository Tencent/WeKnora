// Package sandbox: Floo adapter for the provider-neutral RemoteSandboxClient.
//
// FlooRemoteClient talks to Floo's hosted sandbox service over HTTPS with
// the tenant's Floo API key (Authorization: Bearer, the same key the
// floo-sandbox Python SDK reads from FLOO_API_KEY). A Floo sandbox is an
// isolated code-execution environment created under a Floo app; its
// workspace filesystem persists while the sandbox is idle, which matches
// the session-scoped persistence WeKnora expects from the Cube/E2B
// backends.
//
// The request/response shapes below are modelled on the operations the
// floo-sandbox SDK exposes (App.lookup, Sandbox.create, exec, filesystem,
// terminate). The exact REST paths still need verification against a live
// Floo account before this backend is enabled by default; see the PR
// description. Filesystem operations are implemented on top of Exec, so
// they do not depend on a separate file API.
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// FlooRemoteClient implements RemoteSandboxClient on top of Floo's
// sandbox HTTP API.
type FlooRemoteClient struct {
	baseURL string
	apiKey  string
	app     string
	orgID   string
	timeout time.Duration // sandbox lifetime hint sent at create time
	client  *http.Client
}

// NewFlooRemoteClient builds a Floo-backed RemoteSandboxClient from Config.
// The API key and app name are required; the API URL defaults to
// https://api.getfloo.com.
func NewFlooRemoteClient(cfg *Config) (*FlooRemoteClient, error) {
	if cfg == nil {
		return nil, errors.New("floo remote client config is required")
	}
	if strings.TrimSpace(cfg.FlooAPIKey) == "" {
		return nil, errors.New("FlooAPIKey is required for the Floo backend")
	}
	if strings.TrimSpace(cfg.FlooApp) == "" {
		return nil, errors.New("FlooApp is required for the Floo backend")
	}
	httpTimeout := cfg.FlooHTTPTimeout
	if httpTimeout <= 0 {
		httpTimeout = DefaultFlooHTTPTimeout
	}
	ttl := cfg.FlooSandboxTTL
	if ttl <= 0 {
		ttl = DefaultFlooSandboxTTL
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.FlooAPIURL), "/")
	if baseURL == "" {
		baseURL = DefaultFlooAPIURL
	}
	return &FlooRemoteClient{
		baseURL: baseURL,
		apiKey:  strings.TrimSpace(cfg.FlooAPIKey),
		app:     strings.TrimSpace(cfg.FlooApp),
		orgID:   strings.TrimSpace(cfg.FlooOrgID),
		timeout: ttl,
		client:  &http.Client{Timeout: httpTimeout},
	}, nil
}

func applyFlooRuntimeDefaults(cfg *Config) {
	if cfg == nil {
		return
	}
	if cfg.FlooSandboxTTL <= 0 {
		cfg.FlooSandboxTTL = DefaultFlooSandboxTTL
	}
	if cfg.FlooHTTPTimeout <= 0 {
		cfg.FlooHTTPTimeout = DefaultFlooHTTPTimeout
	}
	if cfg.FlooAPIURL == "" {
		cfg.FlooAPIURL = DefaultFlooAPIURL
	}
}

// flooRemoteHandle is the RemoteSandboxHandle Floo returns.
type flooRemoteHandle struct {
	id       string
	metadata map[string]string
}

func (h *flooRemoteHandle) ID() string {
	if h == nil {
		return ""
	}
	return h.id
}

func (h *flooRemoteHandle) Provider() RemoteProvider { return SandboxTypeFloo }

func (h *flooRemoteHandle) Metadata() map[string]string {
	if h == nil {
		return nil
	}
	return cloneMetadata(h.metadata)
}

func (c *FlooRemoteClient) Provider() RemoteProvider { return SandboxTypeFloo }

func (c *FlooRemoteClient) Capabilities() RemoteSandboxCapabilities {
	return RemoteSandboxCapabilities{
		SupportsReconnect:             true,
		SupportsMetadata:              true,
		SupportsListSandboxes:         true,
		SupportsPauseResume:           false,
		SupportsTimeoutRefresh:        false,
		SupportsFilesystemEnumeration: true,
		SupportsSnapshots:             false,
		SupportsVolumes:               false,
		SupportsTerminals:             false,
		SupportsDesktop:               false,
	}
}

// flooSandboxJSON is the wire shape shared by create/get/list responses.
type flooSandboxJSON struct {
	ID        string            `json:"id"`
	App       string            `json:"app,omitempty"`
	State     string            `json:"state,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	CreatedAt string            `json:"created_at,omitempty"`
	EndAt     string            `json:"end_at,omitempty"`
}

func (s flooSandboxJSON) summary() RemoteSandboxSummary {
	sum := RemoteSandboxSummary{
		ID:       s.ID,
		RawState: s.State,
		Metadata: cloneMetadata(s.Metadata),
	}
	switch strings.ToLower(s.State) {
	case "running", "idle", "active":
		sum.State = RemoteStateRunning
	case "paused":
		sum.State = RemoteStatePaused
	case "creating", "starting", "resuming", "pausing":
		sum.State = RemoteStateTransitioning
	case "terminated", "stopped", "killed", "failed", "error":
		sum.State = RemoteStateTerminal
	default:
		sum.State = RemoteStateUnknown
	}
	if t, err := time.Parse(time.RFC3339, s.CreatedAt); err == nil {
		sum.StartedAt = t
	}
	if t, err := time.Parse(time.RFC3339, s.EndAt); err == nil {
		sum.EndAt = t
	}
	return sum
}

// doJSON issues one authenticated JSON request and classifies failures
// into RemoteError, following the same mapping the Cube/E2B adapters use.
func (c *FlooRemoteClient) doJSON(
	ctx context.Context, op, method, urlPath string, body, out any,
) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return NewRemoteError(SandboxTypeFloo, op, RemoteErrorKindInvalidRequest, "marshal request", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+urlPath, reader)
	if err != nil {
		return NewRemoteError(SandboxTypeFloo, op, RemoteErrorKindInvalidRequest, "build request", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.orgID != "" {
		req.Header.Set("X-Floo-Org-Id", c.orgID)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		kind := RemoteErrorKindUnavailable
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			kind = RemoteErrorKindTimeout
		}
		return NewRemoteError(SandboxTypeFloo, op, kind, "request failed", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		rerr := NewRemoteError(SandboxTypeFloo, op,
			httpErrorKind(op, resp.StatusCode),
			fmt.Sprintf("floo returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))), nil)
		rerr.StatusCode = resp.StatusCode
		return rerr
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return NewRemoteError(SandboxTypeFloo, op, RemoteErrorKindInternal, "decode response", err)
	}
	return nil
}

func (c *FlooRemoteClient) Health(ctx context.Context) error {
	var out struct {
		Sandboxes []flooSandboxJSON `json:"sandboxes"`
	}
	return c.doJSON(ctx, "Health", http.MethodGet, "/v1/sandboxes?limit=1", nil, &out)
}

func (c *FlooRemoteClient) Create(
	ctx context.Context, req RemoteCreateRequest,
) (RemoteSandboxHandle, error) {
	if len(req.VolumeMounts) > 0 {
		return nil, NewRemoteError(SandboxTypeFloo, "Create", RemoteErrorKindUnsupported,
			"Floo sandboxes do not support volume mounts", nil)
	}
	timeout := c.timeout
	switch req.Timeout.Mode {
	case RemoteTimeoutExplicit:
		if req.Timeout.Value < 0 {
			return nil, NewRemoteError(SandboxTypeFloo, "Create", RemoteErrorKindUnsupported,
				"Floo sandboxes do not support a never-expire timeout", nil)
		}
		if req.Timeout.Value > 0 {
			timeout = req.Timeout.Value
		}
		if req.Timeout.Action == RemoteOnTimeoutPause {
			return nil, NewRemoteError(SandboxTypeFloo, "Create", RemoteErrorKindUnsupported,
				"Floo sandboxes do not support pause-on-timeout", nil)
		}
	}
	body := map[string]any{
		"app":     c.app,
		"timeout": int(timeout.Seconds()),
	}
	if len(req.EnvVars) > 0 {
		body["env_vars"] = req.EnvVars
	}
	if len(req.Metadata) > 0 {
		body["metadata"] = req.Metadata
	}
	if req.Network.AllowInternetAccess != nil && !*req.Network.AllowInternetAccess {
		body["block_network"] = true
	}
	var created flooSandboxJSON
	if err := c.doJSON(ctx, "Create", http.MethodPost, "/v1/sandboxes", body, &created); err != nil {
		return nil, err
	}
	if created.ID == "" {
		return nil, NewRemoteError(SandboxTypeFloo, "Create", RemoteErrorKindInternal,
			"floo create response carried no sandbox id", nil)
	}
	return &flooRemoteHandle{id: created.ID, metadata: cloneMetadata(req.Metadata)}, nil
}

func (c *FlooRemoteClient) Connect(
	ctx context.Context, req RemoteConnectRequest,
) (RemoteSandboxHandle, error) {
	sum, err := c.Get(ctx, req.SandboxID)
	if err != nil {
		return nil, err
	}
	if sum.State == RemoteStateTerminal {
		return nil, NewRemoteError(SandboxTypeFloo, "Connect", RemoteErrorKindTerminal,
			"floo sandbox "+req.SandboxID+" is terminated", nil)
	}
	return &flooRemoteHandle{id: sum.ID, metadata: sum.Metadata}, nil
}

// ConnectSession implements RemoteSessionConnector via Connect.
func (c *FlooRemoteClient) ConnectSession(
	ctx context.Context, req RemoteConnectRequest,
) (RemoteSandboxHandle, error) {
	return c.Connect(ctx, req)
}

func (c *FlooRemoteClient) Get(
	ctx context.Context, sandboxID string,
) (*RemoteSandboxSummary, error) {
	var out flooSandboxJSON
	err := c.doJSON(ctx, "Get", http.MethodGet,
		"/v1/sandboxes/"+url.PathEscape(sandboxID), nil, &out)
	if err != nil {
		return nil, err
	}
	sum := out.summary()
	return &sum, nil
}

func (c *FlooRemoteClient) List(
	ctx context.Context, filter RemoteListFilter,
) ([]RemoteSandboxSummary, error) {
	var out struct {
		Sandboxes []flooSandboxJSON `json:"sandboxes"`
	}
	if err := c.doJSON(ctx, "List", http.MethodGet, "/v1/sandboxes", nil, &out); err != nil {
		return nil, err
	}
	summaries := make([]RemoteSandboxSummary, 0, len(out.Sandboxes))
	for _, item := range out.Sandboxes {
		sum := item.summary()
		if len(filter.States) > 0 && !stateIn(sum.State, filter.States) {
			continue
		}
		if !metadataMatches(sum.Metadata, filter.Metadata) {
			continue
		}
		summaries = append(summaries, sum)
	}
	return summaries, nil
}

func stateIn(state RemoteSandboxState, states []RemoteSandboxState) bool {
	for _, s := range states {
		if s == state {
			return true
		}
	}
	return false
}

func metadataMatches(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func (c *FlooRemoteClient) Delete(ctx context.Context, sandboxID string) error {
	return c.doJSON(ctx, "Delete", http.MethodDelete,
		"/v1/sandboxes/"+url.PathEscape(sandboxID), nil, nil)
}

// flooExecJSON is the wire shape of one exec call.
type flooExecJSON struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
	Killed   bool   `json:"killed,omitempty"`
}

func (c *FlooRemoteClient) Exec(
	ctx context.Context, handle RemoteSandboxHandle, req RemoteExecRequest,
) (*RemoteExecResult, error) {
	if handle == nil || handle.ID() == "" {
		return nil, NewRemoteError(SandboxTypeFloo, "Exec", RemoteErrorKindInvalidRequest,
			"a floo sandbox handle is required", nil)
	}
	if req.Shell && len(req.Args) > 0 {
		return nil, NewRemoteError(SandboxTypeFloo, "Exec", RemoteErrorKindInvalidRequest,
			"shell exec must not carry args", nil)
	}
	body := map[string]any{
		"command": req.Command,
		"shell":   req.Shell,
	}
	if len(req.Args) > 0 {
		body["args"] = req.Args
	}
	if req.Stdin != "" {
		body["stdin"] = req.Stdin
	}
	if len(req.Env) > 0 {
		body["env"] = req.Env
	}
	if req.WorkDir != "" {
		body["cwd"] = req.WorkDir
	}
	user := req.User
	if user == "" {
		user = DefaultSandboxExecUser
	}
	body["user"] = user
	if req.Timeout > 0 {
		body["timeout"] = int(req.Timeout.Seconds())
	}
	start := time.Now()
	var out flooExecJSON
	err := c.doJSON(ctx, "Exec", http.MethodPost,
		"/v1/sandboxes/"+url.PathEscape(handle.ID())+"/exec", body, &out)
	if err != nil {
		return nil, err
	}
	if req.OnOutput != nil {
		if out.Stdout != "" {
			req.OnOutput("stdout", []byte(out.Stdout))
		}
		if out.Stderr != "" {
			req.OnOutput("stderr", []byte(out.Stderr))
		}
	}
	return &RemoteExecResult{
		Stdout:   out.Stdout,
		Stderr:   out.Stderr,
		ExitCode: out.ExitCode,
		Duration: time.Since(start),
		Killed:   out.Killed,
	}, nil
}

// Filesystem operations ride on Exec: Floo sandbox files live in a
// workspace that shell commands see directly, so no separate file API is
// needed for the neutral contract.

func (c *FlooRemoteClient) execShell(
	ctx context.Context, handle RemoteSandboxHandle, script, stdin string,
) (*RemoteExecResult, error) {
	return c.Exec(ctx, handle, RemoteExecRequest{
		Command: script, Shell: true, Stdin: stdin,
	})
}

func (c *FlooRemoteClient) WriteFile(
	ctx context.Context, handle RemoteSandboxHandle, filePath string, content []byte,
) error {
	dir := path.Dir(filePath)
	script := "mkdir -p -- " + ShellQuote(dir) + " && cat > " + ShellQuote(filePath)
	res, err := c.execShell(ctx, handle, script, string(content))
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return NewRemoteError(SandboxTypeFloo, "WriteFile", RemoteErrorKindInternal,
			"write failed: "+res.Stderr, nil)
	}
	return nil
}

func (c *FlooRemoteClient) ReadFile(
	ctx context.Context, handle RemoteSandboxHandle, filePath string,
) ([]byte, error) {
	res, err := c.execShell(ctx, handle, "cat -- "+ShellQuote(filePath), "")
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		kind := RemoteErrorKindInternal
		if strings.Contains(strings.ToLower(res.Stderr), "no such file") {
			kind = RemoteErrorKindNotFound
		}
		return nil, NewRemoteError(SandboxTypeFloo, "ReadFile", kind,
			"read failed: "+res.Stderr, nil)
	}
	return []byte(res.Stdout), nil
}

func (c *FlooRemoteClient) MakeDir(
	ctx context.Context, handle RemoteSandboxHandle, dirPath string,
) error {
	res, err := c.execShell(ctx, handle, "mkdir -p -- "+ShellQuote(dirPath), "")
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return NewRemoteError(SandboxTypeFloo, "MakeDir", RemoteErrorKindInternal,
			"mkdir failed: "+res.Stderr, nil)
	}
	return nil
}

func (c *FlooRemoteClient) Remove(
	ctx context.Context, handle RemoteSandboxHandle, targetPath string,
) error {
	res, err := c.execShell(ctx, handle, "rm -rf -- "+ShellQuote(targetPath), "")
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return NewRemoteError(SandboxTypeFloo, "Remove", RemoteErrorKindInternal,
			"remove failed: "+res.Stderr, nil)
	}
	return nil
}

// statOne runs stat for a single path and parses the tab-separated result.
func (c *FlooRemoteClient) statOne(
	ctx context.Context, handle RemoteSandboxHandle, targetPath string,
) (*RemoteStatEntry, string, error) {
	script := "stat -c '%n\t%s\t%Y\t%F' -- " + ShellQuote(targetPath)
	res, err := c.execShell(ctx, handle, script, "")
	if err != nil {
		return nil, "", err
	}
	if res.ExitCode != 0 {
		return nil, "", NewRemoteError(SandboxTypeFloo, "Stat", RemoteErrorKindNotFound,
			"stat failed: "+res.Stderr, nil)
	}
	line := strings.TrimRight(res.Stdout, "\n")
	parts := strings.Split(line, "\t")
	if len(parts) != 4 {
		return nil, "", NewRemoteError(SandboxTypeFloo, "Stat", RemoteErrorKindInternal,
			"unexpected stat output: "+line, nil)
	}
	size, _ := strconv.ParseInt(parts[1], 10, 64)
	mtime, _ := strconv.ParseInt(parts[2], 10, 64)
	entry := &RemoteStatEntry{Path: parts[0], Size: size, ModTime: time.Unix(mtime, 0)}
	return entry, parts[3], nil
}

func flooEntryType(statType string) RemoteDirEntryType {
	if strings.Contains(strings.ToLower(statType), "directory") {
		return RemoteEntryDir
	}
	if strings.Contains(strings.ToLower(statType), "file") {
		return RemoteEntryFile
	}
	return RemoteEntryOther
}

func (c *FlooRemoteClient) Stat(
	ctx context.Context, handle RemoteSandboxHandle, targetPath string,
) (*RemoteStatEntry, error) {
	entry, statType, err := c.statOne(ctx, handle, targetPath)
	if err != nil {
		return nil, err
	}
	entry.Type = flooEntryType(statType)
	return entry, nil
}

func (c *FlooRemoteClient) ListDir(
	ctx context.Context, handle RemoteSandboxHandle, dirPath string,
) ([]RemoteDirEntry, error) {
	script := "for f in " + ShellQuote(strings.TrimRight(dirPath, "/")) + "/*; do " +
		"[ -e \"$f\" ] && stat -c '%n\t%s\t%Y\t%F' -- \"$f\"; done"
	res, err := c.execShell(ctx, handle, script, "")
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 && strings.TrimSpace(res.Stdout) == "" {
		return nil, NewRemoteError(SandboxTypeFloo, "ListDir", RemoteErrorKindNotFound,
			"list failed: "+res.Stderr, nil)
	}
	var entries []RemoteDirEntry
	for _, line := range strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 4 {
			continue
		}
		size, _ := strconv.ParseInt(parts[1], 10, 64)
		mtime, _ := strconv.ParseInt(parts[2], 10, 64)
		entries = append(entries, RemoteDirEntry{
			Name:    path.Base(parts[0]),
			Path:    parts[0],
			Type:    flooEntryType(parts[3]),
			Size:    size,
			ModTime: time.Unix(mtime, 0),
		})
	}
	return entries, nil
}
