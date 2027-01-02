// Package personalplan makes a user's personal ChatGPT model available only
// to explicitly selected, authenticated interactive chat turns in the same workspace.
package personalplan

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// OriginEnv opts a local deployment into the shared OAuth callback.
const OriginEnv = "WEKNORA_MODEL_OAUTH_ORIGIN"

// Origin retains the original native configuration for existing installations.
func Origin() string {
	if origin, set := os.LookupEnv(OriginEnv); set {
		return origin
	}
	return os.Getenv("WEKNORA_CHATGPT_PLAN_ORIGIN")
}

// Default is the list of trusted, built-in OAuth integrations.
var Default = NewRegistry(chatGPTProvider{})

// ErrUnavailable reveals no information about other users’ connections.
var ErrUnavailable = errors.New("personal OAuth model unavailable for this user or workspace")

// IsPersonal distinguishes private model IDs from workspace catalog entries.
func IsPersonal(id string) bool { return strings.HasPrefix(id, "plan-") }

func owner(ctx context.Context) (types.Caller, error) {
	caller := types.CallerFromContext(ctx)
	tenant, _ := types.TenantIDFromContext(ctx)
	user, _ := types.UserIDFromContext(ctx)
	if types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb ||
		caller.TenantID == 0 || caller.UserID == "" ||
		caller.TenantID != tenant || caller.UserID != user {
		return types.Caller{}, ErrUnavailable
	}
	return caller, nil
}

// Account rejects machine and cross-workspace callers before consulting storage.
func (r *Registry) Account(ctx context.Context, id string) (Connection, error) {
	caller, err := owner(ctx)
	provider := r.Lookup(id)
	if err != nil || provider == nil || Origin() == "" {
		return nil, ErrUnavailable
	}
	return provider.Open(caller)
}

func (r *Registry) selected(ctx context.Context, id string) (Connection, Descriptor, State, error) {
	provider := r.forModel(id)
	if provider == nil {
		return nil, Descriptor{}, State{}, ErrUnavailable
	}
	info := provider.Descriptor()
	acc, err := r.Account(ctx, info.ID)
	if err != nil {
		return nil, Descriptor{}, State{}, ErrUnavailable
	}
	state := acc.State()
	if !state.Connected || !state.Allowed || state.Selected == "" || state.ModelID != id {
		return nil, Descriptor{}, State{}, ErrUnavailable
	}
	return acc, info, state, nil
}

// Admit binds the explicitly selected model to a single interactive chat turn.
func Admit(ctx context.Context, id string) (context.Context, error) {
	if _, _, _, err := Default.selected(ctx, id); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, types.PersonalChatModelContextKey, id), nil
}

// Resolve checks the current principal and selection again in the SSE worker.
func Resolve(ctx context.Context, id string) (*types.Model, chat.Chat, error) {
	if ctx.Value(types.PersonalChatModelContextKey) != id {
		return nil, nil, ErrUnavailable
	}
	acc, info, state, err := Default.selected(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	client := acc.Chat(id)
	model := &types.Model{
		ID: id, TenantID: types.CallerFromContext(ctx).TenantID, Name: client.GetModelName(),
		DisplayName: info.Name + " · " + state.Selected,
		Type:        types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		Status: types.ModelStatusActive, Parameters: types.ModelParameters{ContextWindow: info.ContextWindow},
	}
	return model, client, nil
}
