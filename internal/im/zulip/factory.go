package zulip

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/im"
)

// NewFactory creates webhook-only Zulip adapters for the shared IM pipeline.
func NewFactory() im.AdapterFactory {
	return func(_ context.Context, channel *im.IMChannel, _ func(context.Context, *im.IncomingMessage) error) (
		im.Adapter, context.CancelFunc, error,
	) {
		credentials, err := im.ParseCredentials(channel.Credentials)
		if err != nil {
			return nil, nil, fmt.Errorf("parse zulip credentials: %w", err)
		}
		if im.ResolveMode(channel, "webhook") != "webhook" {
			return nil, nil, fmt.Errorf("zulip only supports outgoing webhook mode")
		}
		client, err := NewClient(im.GetString(credentials, "site_url"),
			im.GetString(credentials, "bot_email"), im.GetString(credentials, "api_key"))
		if err != nil {
			return nil, nil, err
		}
		token := strings.TrimSpace(im.GetString(credentials, "outgoing_token"))
		if token == "" {
			return nil, nil, fmt.Errorf("zulip outgoing_token is required")
		}
		return &Adapter{client: client, token: token}, func() {}, nil
	}
}
