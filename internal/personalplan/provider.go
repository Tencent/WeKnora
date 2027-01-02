package personalplan

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// Descriptor contains only trusted, server-configured provider metadata.
// AuthorizationOrigin pins browser redirects. It is never supplied by a form.
type Descriptor struct {
	ID                  string `json:"id"`
	Label               string `json:"label"`
	Name                string `json:"name"`
	Vendor              string `json:"vendor"`
	AuthorizationOrigin string `json:"authorization_origin"`
	UsageURL            string `json:"usage_url,omitempty"`
	ContextWindow       int    `json:"context_window"`
}

// Model is an entry returned by the provider's account-specific catalog.
type Model struct {
	Slug string `json:"slug"`
	Name string `json:"display_name"`
}

// State is the browser allowlist for one connection. No token or client secret
// belongs here. ModelID is present only after enabling a tested selection.
type State struct {
	Registered bool    `json:"registered"`
	Connected  bool    `json:"connected"`
	Allowed    bool    `json:"allowed"`
	Email      string  `json:"email,omitempty"`
	Selected   string  `json:"selected,omitempty"`
	ModelID    string  `json:"model_id,omitempty"`
	Models     []Model `json:"models,omitempty"`
	Result     string  `json:"result,omitempty"`
	Redirect   string  `json:"redirect,omitempty"`
}

// Command keeps callback parameters separate from the trusted action and model.
type Command struct {
	Action, Model, Browser string
	Callback               url.Values
	NewAccount             bool
}

// Connection owns the provider's login, refresh, catalog and revocation logic.
// Chat must recheck the enabled model at dispatch, even for a cached client.
type Connection interface {
	State() State
	Manage(context.Context, Command) State
	Chat(id string) chat.Chat
}

// Provider opens a connection bound to one authenticated workspace member.
type Provider interface {
	Descriptor() Descriptor
	Open(types.Caller) (Connection, error)
}

// Registry preserves display order and provides unambiguous dispatch.
type Registry struct {
	entries []Provider
	byID    map[string]Provider
}

var providerID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// NewRegistry rejects ambiguous IDs and insecure authorization destinations.
func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{byID: make(map[string]Provider)}
	for _, p := range providers {
		d := p.Descriptor()
		u, err := url.Parse(d.AuthorizationOrigin)
		if !providerID.MatchString(d.ID) || r.byID[d.ID] != nil || d.Name == "" || d.Label == "" ||
			err != nil || u.Scheme != "https" || u.Hostname() == "" || d.AuthorizationOrigin != "https://"+u.Host {
			panic("invalid OAuth model provider registration")
		}
		if d.UsageURL != "" {
			usage, err := url.Parse(d.UsageURL)
			if err != nil || usage.Scheme != "https" || usage.Hostname() == "" || usage.User != nil {
				panic("invalid OAuth usage URL")
			}
		}
		r.byID[d.ID] = p
		r.entries = append(r.entries, p)
	}
	return r
}

// Providers returns the registered providers in the order shown in the editor.
func (r *Registry) Providers() []Provider { return append([]Provider(nil), r.entries...) }

// Lookup never substitutes a default when a provider is missing.
func (r *Registry) Lookup(id string) Provider { return r.byID[id] }

// ModelID namespaces non-ChatGPT models. The original plan-<digest> format
// remains stable for existing ChatGPT selections and message history.
func ModelID(provider, digest string) string {
	if provider == ChatGPTID {
		return "plan-" + digest
	}
	return "plan-" + provider + "-" + digest
}

func (r *Registry) forModel(id string) Provider {
	suffix, ok := strings.CutPrefix(id, "plan-")
	if !ok || suffix == "" {
		return nil
	}
	provider, digest, named := strings.Cut(suffix, "-")
	if !named {
		return r.Lookup(ChatGPTID)
	}
	if digest == "" || provider == ChatGPTID {
		return nil
	}
	return r.Lookup(provider)
}
