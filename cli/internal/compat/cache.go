package compat

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Tencent/WeKnora/cli/internal/xdg"
)

const ttl = 24 * time.Hour

func cachePath(host string) (string, error) {
	key := sha256.Sum256([]byte(strings.TrimRight(host, "/")))
	return xdg.Path("XDG_CACHE_HOME", ".cache", fmt.Sprintf("server-info-%x.yaml", key))
}

// LoadCache reads the cached Info. Returns (info, fresh, err).
//
//	info == nil when no cache exists (err == nil)
//	fresh == false when the cache is missing or TTL-expired
func LoadCache(host string) (*Info, bool, error) {
	p, err := cachePath(host)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read cache: %w", err)
	}
	var info Info
	if err := yaml.Unmarshal(data, &info); err != nil {
		return nil, false, fmt.Errorf("parse cache: %w", err)
	}
	fresh := time.Since(info.ProbedAt) < ttl
	return &info, fresh, nil
}

// SaveCache atomically writes Info to the cache file (mode 0600).
func SaveCache(host string, info *Info) error {
	p, err := cachePath(host)
	if err != nil {
		return err
	}
	return xdg.WriteAtomicYAML(p, info)
}
