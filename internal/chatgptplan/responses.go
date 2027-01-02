package chatgptplan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const alias = "ChatGPT-Plan"

type model struct {
	Slug       string `json:"slug"`
	Name       string `json:"display_name"`
	Visibility string `json:"visibility"`
}

// No general-purpose proxy. The catalog and Responses are the only API targets.
func (a *adapter) request(ctx context.Context, token string, body []byte) (*http.Response, string) {
	var req *http.Request
	if body == nil {
		req, _ = http.NewRequestWithContext(ctx, http.MethodGet, resource+"/models", nil)
	} else {
		req, _ = http.NewRequestWithContext(ctx, http.MethodPost, resource+"/responses", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.http.Do(req)
	if err != nil {
		return nil, "network"
	}
	if res.StatusCode == 200 {
		return res, ""
	}
	defer func() { _ = res.Body.Close() }()
	var e struct{ Error struct{ Code string } }
	_ = json.NewDecoder(io.LimitReader(res.Body, 32<<10)).Decode(&e)
	return nil, apiProblem(res.StatusCode, e.Error.Code)
}

func apiProblem(status int, code string) string {
	switch code {
	case "subscription_sharing_usage_limit_exceeded":
		return "limit"
	case "subscription_sharing_user_not_eligible":
		return "eligibility"
	case "subscription_sharing_usage_unavailable":
		return "network"
	}
	switch status {
	case http.StatusUnauthorized:
		return "expired"
	case http.StatusForbidden:
		return "eligibility"
	case http.StatusTooManyRequests:
		return "limit"
	}
	return "upstream"
}

// Called under mu. Never infer entitlement from a static catalog.
func (a *adapter) catalog(ctx context.Context) string {
	token, problem := a.access(ctx)
	if problem != "" {
		return problem
	}
	res, problem := a.request(ctx, token, nil)
	if problem != "" {
		return problem
	}
	defer func() { _ = res.Body.Close() }()
	var list struct{ Models []model }
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&list) != nil {
		return "catalog"
	}
	a.models = nil
	for _, m := range list.Models {
		if m.Visibility == "list" && m.Slug != "" {
			if m.Name == "" {
				m.Name = m.Slug
			}
			a.models = append(a.models, m)
		}
	}
	if len(a.models) == 0 {
		return "catalog"
	}
	return ""
}

// Only the fields supported by ChatGPT plan inference cross this boundary.
type question struct {
	Model        string            `json:"model"`
	Input        []map[string]any  `json:"input"`
	Instructions string            `json:"instructions,omitempty"`
	Stream       bool              `json:"stream"`
	Tools        []json.RawMessage `json:"tools,omitempty"`
	ToolChoice   json.RawMessage   `json:"tool_choice,omitempty"`
	Text         json.RawMessage   `json:"text,omitempty"`
	Store        bool              `json:"store"`
}

func (q question) payload(slug string) ([]byte, error) {
	q.Model = slug
	q.Stream = true
	q.Store = false
	for _, item := range q.Input {
		switch item["type"] {
		case nil, "message":
			if item["role"] == "system" {
				item["role"] = "developer"
			}
		case "function_call", "function_call_output", "reasoning":
			// Stateless turns replay the model's calls and local tool outputs.
		default:
			return nil, errors.New("unsupported ChatGPT input item")
		}
	}
	// The plan route accepts local function definitions inside a developer
	// additional_tools item. WeKnora retains execution and permission checks.
	for _, raw := range q.Tools {
		var tool struct{ Type, Name string }
		if json.Unmarshal(raw, &tool) != nil || tool.Type != "function" || tool.Name == "" {
			return nil, errors.New("unsupported ChatGPT tool")
		}
	}
	if len(q.Tools) > 0 {
		q.Input = append([]map[string]any{{
			"type": "additional_tools", "role": "developer", "tools": q.Tools,
		}}, q.Input...)
		q.Tools = nil
	}
	return json.Marshal(q)
}

// Both streaming and blocking WeKnora calls require a real response.completed.
// Never relay raw upstream errors, which can include private request details.
func relay(body io.Reader, w io.Writer) (json.RawMessage, string) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 32<<10), 16<<20)
	var data []byte
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) > 0 {
			if part, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				if len(data)+len(part) > 16<<20 {
					return nil, "stream"
				}
				if len(data) > 0 {
					data = append(data, '\n')
				}
				data = append(data, bytes.TrimSpace(part)...)
			}
			continue
		}
		if len(data) == 0 {
			continue
		}
		var event struct {
			Type     string
			Code     string
			Response json.RawMessage
		}
		if json.Unmarshal(data, &event) != nil || event.Type == "" {
			return nil, "stream"
		}
		switch event.Type {
		case "response.failed", "error", "response.incomplete":
			var failed struct{ Error struct{ Code string } }
			_ = json.Unmarshal(event.Response, &failed)
			if failed.Error.Code != "" {
				event.Code = failed.Error.Code
			}
			return nil, apiProblem(0, event.Code)
		case "response.completed":
			var done struct{ Status string }
			if json.Unmarshal(event.Response, &done) != nil || done.Status != "completed" {
				return nil, "stream"
			}
		}
		if w != nil {
			// Emit exactly one valid JSON record, even for multiline upstream events.
			line := bytes.ReplaceAll(data, []byte("\n"), []byte(" "))
			if _, err := fmt.Fprintf(w, "data: %s\n\n", line); err != nil {
				return nil, "stream"
			}

		}
		if event.Type == "response.completed" {
			return event.Response, ""
		}
		data = data[:0]
	}
	return nil, "stream"
}

// Tests are provisional until explicitly saved in the OAuth editor.
type modelTest struct {
	client, slug string
	expires      time.Time
}

func (a *adapter) enableModel(slug string) string {
	p := a.find(a.Active)
	proof := a.tested
	a.tested = nil
	if proof == nil || p == nil || !p.allowed() || proof.client != a.Active ||
		proof.slug != slug || !time.Now().Before(proof.expires) {
		return "retest"
	}
	previous := p.Model
	p.Model = slug
	if a.save() != nil {
		p.Model = previous
		return "storage"
	}
	return "enabled"
}

func (a *adapter) testModel(ctx context.Context, slug string) string {
	a.tested = nil
	valid := false
	for _, m := range a.models {
		if slug == m.Slug {
			valid = true
		}
	}
	if !valid {
		return "catalog"
	}
	token, problem := a.access(ctx)
	if problem != "" {
		return problem
	}
	q := question{Input: []map[string]any{{"role": "user", "content": "Reply with exactly OK."}}}
	body, err := q.payload(slug)
	if err != nil {
		return "invalid"
	}
	res, problem := a.request(ctx, token, body)
	if problem != "" {
		return problem
	}
	defer func() { _ = res.Body.Close() }()
	raw, problem := relay(res.Body, nil)
	if problem != "" {
		return problem
	}
	var result struct {
		Output []struct{ Content []struct{ Type, Text string } }
	}
	if json.Unmarshal(raw, &result) != nil {
		return "stream"
	}
	for _, item := range result.Output {
		for _, c := range item.Content {
			if c.Type == "output_text" && strings.TrimSpace(c.Text) != "" {
				a.tested = &modelTest{client: a.Active, slug: slug, expires: time.Now().Add(5 * time.Minute)}
				return "tested"
			}
		}
	}
	return "stream"
}

func (a *adapter) ready(ctx context.Context, expectedID string) (string, string, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.find(a.Active)
	if p == nil || p.Model == "" || (expectedID != "" && a.modelID() != expectedID) {
		return "", "", "disabled"
	}
	token, problem := a.access(ctx)
	return token, p.Model, problem
}

func (a *adapter) forward(ctx context.Context, input io.Reader, expectedID string) (*http.Response, bool, string) {
	const maxBody = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(input, maxBody+1))
	var q question
	if err != nil || len(raw) > maxBody || json.Unmarshal(raw, &q) != nil || q.Model != alias || len(q.Input) == 0 {
		return nil, false, "invalid"
	}
	token, slug, problem := a.ready(ctx, expectedID)
	if problem != "" {
		return nil, false, problem
	}
	body, err := q.payload(slug)
	if err != nil {
		return nil, false, "invalid"
	}
	res, problem := a.request(ctx, token, body)
	if problem != "" {
		return nil, false, problem
	}
	return res, q.Stream, ""
}
