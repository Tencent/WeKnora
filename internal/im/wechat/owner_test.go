package wechat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateWechatChannelOnlyProcessesPairedSender(t *testing.T) {
	client := NewLongPollClient("test-token", "test-bot", nil)
	client.ownerID = "bound-user"
	var message weixinMessage
	require.NoError(t, json.Unmarshal([]byte(`{
	  "from_user_id":"different-user","message_type":1,"context_token":"message-context",
	  "item_list":[{"type":1,"text_item":{"text":"ask the agent"}}]
	}`), &message))
	require.Nil(t, client.parseMessage(&message))
	message.FromUserID = ""
	require.Nil(t, client.parseMessage(&message))
	message.FromUserID = "bound-user"
	require.NotNil(t, client.parseMessage(&message))
}
