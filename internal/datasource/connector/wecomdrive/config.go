// Package wecomdrive imports ordinary files from an application-accessible WeCom Drive space.
package wecomdrive

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

type config struct{ corpID, secret, spaceID string }

func parseConfig(ds *types.DataSourceConfig) (config, error) {
	if ds == nil {
		return config{}, datasource.ErrInvalidConfig
	}
	get := func(key string) string { s, _ := ds.Credentials[key].(string); return strings.TrimSpace(s) }
	cfg := config{corpID: get("corp_id"), secret: get("corp_secret"), spaceID: get("space_id")}
	if !validID(cfg.corpID) || cfg.secret == "" || strings.ContainsFunc(cfg.secret, unicode.IsControl) ||
		!validID(cfg.spaceID) {
		return config{}, fmt.Errorf("%w: corp_id, corp_secret and space_id are required", datasource.ErrInvalidConfig)
	}
	for _, id := range ds.ResourceIDs {
		if !validResource(id, cfg.spaceID) {
			return config{}, fmt.Errorf("%w: resource belongs to another WeCom space", datasource.ErrInvalidConfig)
		}
	}
	return cfg, nil
}

func validID(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\") &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

// Resource IDs carry their ancestor file IDs; names never become identifiers.
func validResource(id, space string) bool {
	parts := strings.Split(id, "/")
	if parts[0] != space || len(parts) > 128 {
		return false
	}
	for _, p := range parts {
		if !validID(p) {
			return false
		}
	}
	return true
}
