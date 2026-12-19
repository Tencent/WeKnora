package feishu

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var everyoneToken = regexp.MustCompile(`@_all\b`)

// Check the platform payload before post mentions are flattened into text.
func ignoreGroupBroadcast(messageType, content string) bool {
	setting := strings.TrimSpace(os.Getenv("FEISHU_IGNORE_MENTION_ALL"))
	if value, err := strconv.ParseBool(setting); err == nil && !value {
		return false
	}
	var body struct {
		Text    string `json:"text"`
		Content [][]struct {
			Tag    string `json:"tag"`
			UserID string `json:"user_id"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		return false
	}
	switch messageType {
	case "text":
		return strings.Contains(body.Text, "@//_all/") || everyoneToken.MatchString(body.Text)
	case "post":
		for _, line := range body.Content {
			for _, element := range line {
				if element.Tag == "at" && element.UserID == "all" {
					return true
				}
			}
		}
	}
	return false
}
