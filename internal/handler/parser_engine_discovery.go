package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

const (
	discoveryTimeout  = 2 * time.Second
	discoveryTTL      = 5 * time.Minute
	discoveryMaxAge   = 24 * time.Hour
	discoveryCapacity = 64
)

type engineList struct {
	engines []types.ParserEngineInfo
	status  string
}

type engineSnapshot struct {
	list     engineList
	fetched  time.Time
	sequence uint64
}

// One cache per SystemHandler. Reconnect swaps the whole cache, including
// in-flight work, even when the new server has the same address.
type engineDiscovery struct {
	group    singleflight.Group
	mu       sync.Mutex
	entries  map[string]engineSnapshot
	sequence uint64
}

func (h *SystemHandler) discoveryCache() *engineDiscovery {
	if d := h.discovery.Load(); d != nil {
		return d
	}
	h.discovery.CompareAndSwap(nil, &engineDiscovery{})
	return h.discovery.Load()
}

// Use the reader's actual target, not its redacted display address.
// JSON sorts map keys. Neither credentials nor URLs are retained in the key.
func discoveryKey(tenant uint64, reader interfaces.DocumentReader, overrides map[string]string) string {
	target, ok := reader.(interface{ Addr() string })
	if !ok {
		return ""
	}
	addr := target.Addr()
	if addr == "" {
		return ""
	}
	if len(overrides) == 0 {
		overrides = nil
	}
	config, _ := json.Marshal(overrides)
	return fmt.Sprintf("%d/%T/%x/%x", tenant, reader, sha256.Sum256([]byte(addr)), sha256.Sum256(config))
}

func (d *engineDiscovery) lookup(key string, limit time.Duration) (engineList, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.entries[key]
	if age := time.Since(entry.fetched); !ok || age < 0 || age >= limit {
		return engineList{}, false
	}
	list := entry.list
	list.status = "cached"
	if limit == discoveryMaxAge {
		list.status = "stale"
	}
	return list, true
}

func (d *engineDiscovery) store(key string, seq uint64, list engineList) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.entries == nil {
		d.entries = make(map[string]engineSnapshot)
	}
	if old, ok := d.entries[key]; ok {
		if old.sequence > seq {
			return
		}
	} else if len(d.entries) >= discoveryCapacity {
		var oldest string
		for k, v := range d.entries {
			if oldest == "" || v.fetched.Before(d.entries[oldest].fetched) {
				oldest = k
			}
		}
		delete(d.entries, oldest)
	}
	d.entries[key] = engineSnapshot{list: list, sequence: seq, fetched: time.Now()}
}

func (h *SystemHandler) discoverEngines(
	c *gin.Context, reader interfaces.DocumentReader, overrides map[string]string, force bool,
) engineList {
	if reader == nil || !reader.IsConnected() {
		return engineList{status: "disconnected"}
	}
	ctx := c.Request.Context()
	tenant, _ := types.TenantIDFromContext(ctx)
	if v, ok := c.Get(types.TenantInfoContextKey.String()); ok {
		if t, ok := v.(*types.Tenant); ok && t != nil {
			tenant = t.ID
		}
	}
	d := h.discoveryCache()
	key := discoveryKey(tenant, reader, overrides)
	refresh := func(parent context.Context) engineList {
		d.mu.Lock()
		d.sequence++
		seq := d.sequence
		d.mu.Unlock()
		probe, cancel := context.WithTimeout(parent, discoveryTimeout)
		defer cancel()
		// Keep the original configuration for local availability and cache isolation.
		remoteOverrides := filterParserOverridesForRemoteDocReader(overrides)
		engines, err := reader.ListEngines(probe, remoteOverrides)
		if key != discoveryKey(tenant, reader, overrides) || d != h.discovery.Load() || !reader.IsConnected() {
			return engineList{status: "failed"}
		}
		if err != nil || probe.Err() != nil {
			if parent.Err() == nil {
				timedOut := probe.Err() == context.DeadlineExceeded
				logger.Warnf(parent, "DocReader engine discovery failed (timeout=%t)", timedOut)
			}
			if !force && key != "" {
				if old, ok := d.lookup(key, discoveryMaxAge); ok {
					return old
				}
			}
			return engineList{status: "failed"}
		}
		list := engineList{engines: engines, status: "ok"}
		if key != "" {
			d.store(key, seq, list)
		}
		return list
	}
	// Checks must describe this attempt. Readers without a stable identity
	// (including the signed cloud reader) bypass cache and coalescing.
	if force || key == "" {
		return refresh(ctx)
	}
	if list, ok := d.lookup(key, discoveryTTL); ok {
		return list
	}
	// A canceled HTTP request must not cancel another caller's refresh.
	result := d.group.DoChan(key, func() (any, error) {
		if list, ok := d.lookup(key, discoveryTTL); ok {
			return list, nil
		}
		return refresh(context.WithoutCancel(ctx)), nil
	})
	select {
	case <-ctx.Done():
		return engineList{status: "failed"}
	case r := <-result:
		return r.Val.(engineList)
	}
}
