package dingtalk

import (
	"context"
	"encoding/json"

	dtsdk "github.com/open-dingtalk/dingtalk-stream-sdk-go/client"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/payload"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/logger"
)

// MessageHandler is called when an IM message is received via stream connection.
type MessageHandler func(ctx context.Context, msg *im.IncomingMessage) error

// LongConnClient manages a DingTalk Stream mode connection.
type LongConnClient struct {
	clientID     string
	clientSecret string
	handler      MessageHandler
	streamClient *dtsdk.StreamClient
}

// NewLongConnClient creates a DingTalk stream client.
func NewLongConnClient(clientID, clientSecret string, handler MessageHandler) *LongConnClient {
	cli := dtsdk.NewStreamClient(
		dtsdk.WithAppCredential(&dtsdk.AppCredentialConfig{
			ClientId:     clientID,
			ClientSecret: clientSecret,
		}),
	)

	c := &LongConnClient{
		clientID:     clientID,
		clientSecret: clientSecret,
		handler:      handler,
		streamClient: cli,
	}

	cli.RegisterCallbackRouter(payload.BotMessageCallbackTopic, c.onChatBotFrame)

	return c
}

// Start establishes the stream connection. The underlying SDK's Start is
// non-blocking: it dials the websocket, spawns its internal read/reconnect
// loops, and returns once the connection is established (or the attempt fails).
func (c *LongConnClient) Start(ctx context.Context) error {
	logger.Infof(ctx, "[IM] DingTalk Stream connecting...")
	return c.streamClient.Start(ctx)
}

// Close tears down the stream connection. AutoReconnect is disabled first so
// that closing the connection does not trigger the SDK's internal reconnect.
func (c *LongConnClient) Close() {
	c.streamClient.AutoReconnect = false
	c.streamClient.Close()
}

// onChatBotFrame decodes the raw callback frame instead of the SDK's typed
// model. The SDK model drops text.repliedMsg, which carries the quoted message
// a user replied to, so raw JSON is the only way to surface quote context.
func (c *LongConnClient) onChatBotFrame(
	ctx context.Context,
	df *payload.DataFrame,
) (*payload.DataFrameResponse, error) {
	var msg callbackMessage
	if err := json.Unmarshal([]byte(df.Data), &msg); err != nil {
		return nil, err
	}
	if msg.RobotCode == "" {
		msg.RobotCode = c.clientID
	}

	incoming := parseCallbackMessage(&msg)
	if err := c.handler(ctx, incoming); err != nil {
		logger.Errorf(ctx, "[DingTalk] Handle message error: %v", err)
	}

	return payload.NewSuccessDataFrameResponse(), nil
}
