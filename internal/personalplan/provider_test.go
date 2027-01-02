package personalplan

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

type fixtureProvider struct {
	info  Descriptor
	state State
	owner types.Caller
	opens int
}

func (p *fixtureProvider) Descriptor() Descriptor { return p.info }
func (p *fixtureProvider) Open(c types.Caller) (Connection, error) {
	p.opens++
	p.owner = c
	return p, nil
}
func (p *fixtureProvider) State() State                          { return p.state }
func (p *fixtureProvider) Manage(context.Context, Command) State { return p.state }
func (p *fixtureProvider) Chat(string) chat.Chat                 { panic("unexpected inference") }

func TestProviderDispatch(t *testing.T) {
	t.Setenv(OriginEnv, "http://127.0.0.1:18082")
	first := &fixtureProvider{info: chatGPTProvider{}.Descriptor()}
	other := &fixtureProvider{info: Descriptor{
		ID: "example", Name: "Example", Label: "Example",
		AuthorizationOrigin: "https://example.invalid",
	}}
	r := NewRegistry(first, other)
	first.state = State{Connected: true, Allowed: true, Selected: "same", ModelID: ModelID(ChatGPTID, "1234")}
	other.state = State{Connected: true, Allowed: true, Selected: "same", ModelID: ModelID("example", "1234")}
	if first.state.ModelID != "plan-1234" || len(r.Providers()) != 2 {
		t.Fatal("lost legacy ID or provider")
	}
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(9))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "member")
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	for _, p := range []*fixtureProvider{first, other} {
		acc, info, _, err := r.selected(ctx, p.state.ModelID)
		if err != nil || acc != p || info.ID != p.info.ID || p.owner.UserID != "member" || p.owner.TenantID != 9 {
			t.Fatal("wrong provider or owner")
		}
	}
	for _, id := range []string{"plan-unknown-1234", "plan-chatgpt-1234", "plan-", "workspace"} {
		if _, _, _, err := r.selected(ctx, id); err == nil {
			t.Fatal("unknown model accepted")
		}
	}
	if first.opens != 1 || other.opens != 1 {
		t.Fatal("unknown provider fell back")
	}
	other.state.Allowed = false
	if _, _, _, err := r.selected(ctx, other.state.ModelID); err == nil {
		t.Fatal("ungranted model accepted")
	}
}

func TestRejectInvalidRegistration(t *testing.T) {
	for _, id := range []string{"chatgpt", "../escape", "with-separator", ""} {
		t.Run(id, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("invalid provider accepted")
				}
			}()
			p := &fixtureProvider{info: chatGPTProvider{}.Descriptor()}
			p.info.ID = id
			NewRegistry(chatGPTProvider{}, p)
		})
	}
}
