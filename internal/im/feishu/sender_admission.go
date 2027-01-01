package feishu

import (
	"os"
	"strings"
)

type senderAllowlist struct {
	all bool
	ids map[string]bool
}

var automationSenders = parseSenderAllowlist(os.Getenv("FEISHU_AUTOMATION_SENDER_ALLOWLIST"))

func parseSenderAllowlist(value string) senderAllowlist {
	list := senderAllowlist{all: strings.TrimSpace(value) == "*", ids: make(map[string]bool)}
	for _, id := range strings.Split(value, ",") {
		if id = strings.TrimSpace(id); id != "" {
			list.ids[id] = true
		}
	}
	return list
}

func allowSender(senderType, openID string) bool {
	kind := strings.ToLower(strings.TrimSpace(senderType))
	return kind == "" || kind == "user" || automationSenders.all || automationSenders.ids[openID]
}
