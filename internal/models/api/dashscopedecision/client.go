// Package dashscopedecision implements the choice question used for intent
// classification by Alibaba Model Studio's System One API.
package dashscopedecision

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/api"
)

const (
	// Path is the System One route on a DashScope workspace.
	Path       = "/compatible-mode/v1/systemone"
	intentID   = "intent"
	choiceType = "choice"
)

// Client sends decisions to one resolved model endpoint.
type Client struct {
	endpoint api.Endpoint
}

// New builds a System One client with the shared model transport.
func New(endpoint api.Endpoint) *Client {
	return &Client{endpoint: endpoint}
}

// Classification is the selected intent and its provider-reported confidence.
type Classification struct {
	Intent     string  `json:"intent"`
	Confidence float64 `json:"confidence"`
}

type choiceQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

// Classify asks the provider to select one of the named intents for text.
func (c *Client) Classify(ctx context.Context, text, instructions string, intents map[string]string) (Classification, error) {
	if strings.TrimSpace(text) == "" || strings.TrimSpace(instructions) == "" || len(intents) < 2 {
		return Classification{}, fmt.Errorf("intent classification requires text, instructions, and at least two intents")
	}
	request := struct {
		Model     string                    `json:"model"`
		State     string                    `json:"state"`
		Questions map[string]choiceQuestion `json:"questions"`
	}{
		Model: c.endpoint.Model,
		State: text,
		Questions: map[string]choiceQuestion{
			intentID: {Type: choiceType, Instructions: instructions, Criteria: intents},
		},
	}
	var response struct {
		Code    string `json:"code"`
		Answers map[string]struct {
			Type       string   `json:"type"`
			Choice     string   `json:"choice"`
			Confidence *float64 `json:"confidence"`
		} `json:"answers"`
	}
	if err := c.endpoint.PostJSON(ctx, c.endpoint.Resolve(Path), request, &response); err != nil {
		return Classification{}, fmt.Errorf("request System One decision: %w", err)
	}
	if response.Code != "" {
		return Classification{}, fmt.Errorf("System One decision failed with code %q", response.Code)
	}
	answer := response.Answers[intentID]
	if answer.Type != choiceType {
		return Classification{}, fmt.Errorf("System One response is missing the intent choice answer")
	}
	if _, ok := intents[answer.Choice]; !ok || answer.Choice == "" {
		return Classification{}, fmt.Errorf("System One returned an unknown intent")
	}
	if answer.Confidence == nil || *answer.Confidence < 0 || *answer.Confidence > 1 {
		return Classification{}, fmt.Errorf("System One returned invalid intent confidence")
	}
	return Classification{Intent: answer.Choice, Confidence: *answer.Confidence}, nil
}
