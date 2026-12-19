package types

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/Tencent/WeKnora/internal/utils"
)

// DTO-only display fields (site_url, scope_mode) are stripped from persisted
// settings; credentials remain authoritative.
func stripSharePointDisplayFields(settings map[string]any) {
	delete(settings, "site_url")
	delete(settings, "scope_mode")
}

// marshalSharePointConfig enforces mandatory SYSTEM_AES_KEY encryption and
// rejects empty or already-encrypted credential values.
func marshalSharePointConfig(out DataSourceConfig) (JSON, error) {
	out.Settings = maps.Clone(out.Settings)
	stripSharePointDisplayFields(out.Settings)
	if len(out.Credentials) == 0 {
		return json.Marshal(&out)
	}
	key := utils.GetAESKey()
	if key == nil {
		return nil, errors.New("SharePoint requires SYSTEM_AES_KEY")
	}
	creds := make(map[string]any, len(out.Credentials))
	for k, v := range out.Credentials {
		s, ok := v.(string)
		if !ok || s == "" || strings.HasPrefix(s, "enc:v1:") {
			return nil, errors.New("invalid SharePoint credential")
		}
		encrypted, err := utils.EncryptAESGCMAlways(s, key)
		if err != nil {
			return nil, err
		}
		creds[k] = encrypted
	}
	out.Credentials = creds
	return json.Marshal(&out)
}
