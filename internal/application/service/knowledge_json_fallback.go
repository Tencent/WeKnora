package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"github.com/Tencent/WeKnora/internal/models/api"
)

// Some OpenAI-compatible endpoints reject JSON mode even though the protocol
// default enables it. Match only explicit capability errors so a bad schema,
// invalid prompt or unrelated parameter never triggers another paid request.
var unsupportedFormatMessage = regexp.MustCompile(
	`(?i)\b(?:unsupported|unknown|unrecognized|does not support)` +
		`(?: (?:parameter|field|argument))?[: '"\x60]+response_format\b` +
		`|\bresponse_format['"\x60 ]+(?:is )?(?:not supported|unsupported)\b`,
)

func responseFormatUnsupported(err error) bool {
	var e *api.HTTPError
	if !errors.As(err, &e) ||
		(e.StatusCode != http.StatusBadRequest && e.StatusCode != http.StatusUnprocessableEntity) {
		return false
	}
	var body struct {
		Error struct {
			Param   string `json:"param"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(e.Body), &body) == nil {
		if body.Error.Param != "" && body.Error.Param != "response_format" {
			return false
		}
		if body.Error.Param == "response_format" && body.Error.Code == "unsupported_parameter" {
			return true
		}
		if body.Error.Message != "" {
			return unsupportedFormatMessage.MatchString(body.Error.Message)
		}
	}
	return unsupportedFormatMessage.MatchString(e.Body)
}
