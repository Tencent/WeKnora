package feishu

import "testing"

func TestBroadcastPayloadDetection(t *testing.T) {
	t.Setenv("FEISHU_IGNORE_MENTION_ALL", "")
	for _, tc := range []struct {
		kind, content string
		want          bool
	}{
		{"text", `{"text":"@_all notice"}`, true},
		{"text", `{"text":"@//_all/notice"}`, true},
		{"text", `{"text":"@_allied notice"}`, false},
		{"text", `{"text":"discuss @所有人"}`, false},
		{"post", `{"content":[[{"tag":"at","user_id":"all"}]]}`, true},
		{"post", `{"content":[[{"tag":"at","user_id":"ou_user"}]]}`, false},
		{"post", `{"content":[[{"tag":"text","text":"all"}]]}`, false},
		{"text", `invalid`, false},
	} {
		if got := ignoreGroupBroadcast(tc.kind, tc.content); got != tc.want {
			t.Errorf("%s %s = %v", tc.kind, tc.content, got)
		}
	}
}
