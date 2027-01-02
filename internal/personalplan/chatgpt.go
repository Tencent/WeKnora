package personalplan

import (
	"context"
	"net/url"
	"os"
	"sync"

	"github.com/Tencent/WeKnora/internal/chatgptplan"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openairesponses"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// ChatGPTID identifies OpenAI's personal ChatGPT subscription provider.
const ChatGPTID = "chatgpt"

type (
	chatGPTProvider   struct{}
	chatGPTConnection struct{ account chatgptplan.Account }
)

func (chatGPTProvider) Descriptor() Descriptor {
	return Descriptor{
		ID: ChatGPTID, Label: "OpenAI · ChatGPT", Name: "ChatGPT", Vendor: "openai",
		AuthorizationOrigin: "https://auth.openai.com", UsageURL: "https://chatgpt.com/settings/usage",
		ContextWindow: 32768,
	}
}

// Use the same encrypted files and rotation lock as the original native build.
var localStore = sync.OnceValues(func() (*chatgptplan.Store, error) {
	return chatgptplan.NewStore(os.Getenv("WEKNORA_CHATGPT_PLAN_DIR"), Origin(),
		os.Getenv("WEKNORA_CHATGPT_PLAN_PROXY"), utils.GetAESKey())
})

func (chatGPTProvider) Open(c types.Caller) (Connection, error) {
	store, err := localStore()
	if err != nil {
		return nil, err
	}
	account, err := store.Account(c.TenantID, c.UserID)
	if err != nil {
		return nil, err
	}
	return chatGPTConnection{account}, nil
}

func chatGPTState(s chatgptplan.State) State {
	state := State{
		Registered: s.Registered, Connected: s.Connected, Allowed: s.Allowed, Email: s.Email, Selected: s.Selected,
		ModelID: s.ModelID, Result: s.Result, Redirect: s.Redirect,
	}
	for _, m := range s.Models {
		state.Models = append(state.Models, Model{Slug: m.Slug, Name: m.Name})
	}
	return state
}

func (c chatGPTConnection) State() State { return chatGPTState(c.account.State()) }

func (c chatGPTConnection) Manage(ctx context.Context, cmd Command) State {
	form := url.Values{}
	if cmd.Action == "finish" {
		for _, key := range []string{"state", "code", "iss", "client_id", "error"} {
			if cmd.Callback.Has(key) {
				form[key] = cmd.Callback[key]
			}
		}
	}
	if cmd.NewAccount {
		form.Set("new_account", "true")
	}
	form.Set("action", cmd.Action)
	return chatGPTState(c.account.Manage(ctx, form, cmd.Browser))
}

func (c chatGPTConnection) Chat(id string) chat.Chat {
	return openairesponses.New(openairesponses.Config{Endpoint: api.Endpoint{
		BaseURL: chatgptplan.BaseURL, Model: chatgptplan.ModelAlias, ModelID: id, Client: c.account.Client(id),
	}})
}
