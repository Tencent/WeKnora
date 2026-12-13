package tapd

import (
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

const cursorSchemaVersion = 1

// cursorItem records the source fingerprint of a synced item plus, for wiki
// pages, the logical path (folder + title) used to decide whether a vanished
// item belonged to a selected subtree during a full sync.
type cursorItem struct {
	FP   string `json:"fp"`
	Path string `json:"path,omitempty"`
	// Root is the selected wiki root ID that covered this page. Deletion scope
	// is decided by ID so renaming a root (and therefore its derived path)
	// cannot strand previously synced descendants.
	Root string `json:"root,omitempty"`
}

// cursor is the resumable sync state. Items holds every known external ID so an
// incremental run can skip unchanged documents and a full run can reconcile
// deletions against the previous inventory. Retry holds IDs whose content fetch
// or ingest failed; they are retried explicitly because TAPD's modified filter
// will not return an unchanged page again.
type cursor struct {
	SchemaVersion int    `json:"schema_version"`
	Scope         string `json:"scope"`

	Items     map[string]cursorItem `json:"items"`
	Retry     map[string]bool       `json:"retry,omitempty"`
	WikiRoots map[string]string     `json:"wiki_roots,omitempty"`

	FullSync         bool                  `json:"full_sync,omitempty"`
	FullSyncBaseline map[string]cursorItem `json:"full_sync_baseline,omitempty"`
}

func decodeCursor(old *types.SyncCursor) (cursor, error) {
	c := cursor{SchemaVersion: cursorSchemaVersion}
	if old != nil && len(old.ConnectorCursor) > 0 {
		c.SchemaVersion = 0
		raw, err := json.Marshal(old.ConnectorCursor)
		if err == nil {
			err = json.Unmarshal(raw, &c)
		}
		if err != nil || c.SchemaVersion != cursorSchemaVersion {
			return cursor{}, fmt.Errorf("%w: invalid or unsupported TAPD cursor", datasource.ErrInvalidConfig)
		}
	}
	for _, items := range []map[string]cursorItem{c.Items, c.FullSyncBaseline} {
		for ext := range items {
			if _, _, _, ok := parseExternalID(ext); !ok {
				return cursor{}, fmt.Errorf("%w: invalid TAPD cursor external ID", datasource.ErrInvalidConfig)
			}
		}
	}
	for ext := range c.Retry {
		if _, _, _, ok := parseExternalID(ext); !ok {
			return cursor{}, fmt.Errorf("%w: invalid TAPD cursor retry ID", datasource.ErrInvalidConfig)
		}
	}
	if c.Items == nil {
		c.Items = map[string]cursorItem{}
	}
	if c.Retry == nil {
		c.Retry = map[string]bool{}
	}
	return c, nil
}

func prepareCursor(old *types.SyncCursor, scope string, full bool) (cursor, error) {
	c, err := decodeCursor(old)
	if err != nil {
		return cursor{}, err
	}
	if c.Scope != "" && c.Scope != scope {
		return cursor{}, fmt.Errorf(
			"%w: the TAPD account or API address changed; create a new data source",
			datasource.ErrInvalidConfig,
		)
	}
	c.Scope = scope
	if c.WikiRoots == nil {
		c.WikiRoots = map[string]string{}
	}
	if full && !c.FullSync {
		c.FullSyncBaseline = maps.Clone(c.Items)
		c.Items = map[string]cursorItem{}
		c.FullSync = true
	}
	return c, nil
}

// toSyncCursor serializes a complete snapshot so a checkpoint is a safe restart
// point even though the connector keeps mutating its backing maps.
//
// lastSync is the completed-run anchor, not the checkpoint time: advancing it
// mid-run would make a retry skip items modified after the previous successful
// run but before the checkpoint.
func (c cursor) toSyncCursor(lastSync time.Time) *types.SyncCursor {
	raw, _ := json.Marshal(c)
	fields := map[string]any{}
	_ = json.Unmarshal(raw, &fields)
	return &types.SyncCursor{LastSyncTime: lastSync, ConnectorCursor: fields}
}

func wikiRootKey(workspaceID, wikiID string) string {
	return workspaceID + ":" + wikiID
}
