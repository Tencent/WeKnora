package sharepoint

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

var errDeltaExpired = errors.New("SharePoint delta expired")

func (f filter) fingerprint() string {
	keys := []string{}
	for k := range f.include {
		keys = append(keys, "+"+k)
	}
	for k := range f.exclude {
		keys = append(keys, "-"+k)
	}
	sort.Strings(keys)
	return digest(keys...)
}

// Graph can return an item more than once. Do not fetch an intermediate
// version that may have been renamed, filtered or deleted on a later page.
func (c *client) delta(ctx context.Context, drive string, cfg *types.DataSourceConfig,
	run *syncRun, visit func(item, []string) error,
) error {
	cur := run.cursor
	base := "/drives/" + drive + "/root/delta"
	key := "delta:" + drive
	rules := "rules:" + drive
	scope := digest("path-v2", c.scope, c.filter.fingerprint(), cfg.ConflictStrategy)
	epochKey := "deletions:" + drive
	next := base
	if secret, ok := cur.ConnectorCursor[key].(string); ok && cur.ConnectorCursor[rules] == scope {
		link, e := utils.DecryptAESGCM(secret, utils.GetAESKey())
		if e != nil {
			return datasource.ErrInvalidConfig
		}
		next = link
	}
	incremental := next != base
	changed := map[string]item{}
	restarted := false
	seen := map[string]bool{}
	for len(seen) < 10000 {
		if next != base && !strings.HasPrefix(next, base+"?") && !strings.HasPrefix(next, base+"(") {
			return datasource.ErrFetchFailed
		}
		if seen[next] {
			return datasource.ErrFetchFailed
		}
		seen[next] = true
		var p page
		e := c.get(ctx, next, &p)
		if errors.Is(e, errDeltaExpired) && !restarted && next != base {
			next = base
			restarted = true
			incremental = false
			clear(changed)
			clear(seen)
			continue
		}
		if e != nil {
			return e
		}
		if p.Value == nil || (p.Next == "") == (p.Delta == "") {
			return datasource.ErrFetchFailed
		}
		for _, x := range p.Value {
			if !idPattern.MatchString(x.ID) {
				return datasource.ErrFetchFailed
			}
			if x.Deleted != nil {
				// A tombstone may contain only the ID. Keep it until the last
				// page, since a later entry can restore the same item.
				if x.ParentReference.DriveID != "" && x.ParentReference.DriveID != drive {
					return datasource.ErrFetchFailed
				}
			} else if x.File == nil && x.Folder == nil || x.RemoteItem != nil {
				delete(changed, x.ID)
				continue
			} else if x.Name == "" || x.ParentReference.DriveID != drive {
				return datasource.ErrFetchFailed
			} else if x.Folder == nil && !c.filter.matches(x.Name) {
				// Excluded files cannot be ancestors. Forget any earlier
				// matching version of this ID, without occupying a delta slot.
				delete(changed, x.ID)
				continue
			}
			changed[x.ID] = x
			if len(changed) > 100000 {
				return errors.New("SharePoint delta too large, choose smaller folders")
			}
		}
		if p.Next != "" {
			if !strings.HasPrefix(p.Next, graph+base) {
				return datasource.ErrFetchFailed
			}
			next = strings.TrimPrefix(p.Next, graph)
			continue
		}
		if !strings.HasPrefix(p.Delta, graph+base+"?") && !strings.HasPrefix(p.Delta, graph+base+"(") {
			return datasource.ErrFetchFailed
		}
		encrypted, e := utils.EncryptAESGCMAlways(strings.TrimPrefix(p.Delta, graph), utils.GetAESKey())
		if e != nil {
			return e
		}
		if incremental {
			if err := c.restorePending(ctx, drive, run, changed); err != nil {
				return err
			}
		}
		if err := c.visitChanges(ctx, drive, run, changed, incremental, visit); err != nil {
			// Ancestors and changed subtree roots are not selected roots. Replay
			// the old delta before accepting any deletions or folder fingerprints.
			if errors.Is(err, errMissingResource) {
				return fmt.Errorf("%w: folder disappeared during delta sync", datasource.ErrSharePointTransient)
			}
			return err
		}
		epoch := cfg.SharePointDeletionEpoch
		allow := incremental && epoch != "" && cur.ConnectorCursor[epochKey] == epoch
		if err := c.applyDeletions(ctx, drive, changed, cur, run.handler, allow); err != nil {
			return err
		}
		if epoch != "" {
			cur.ConnectorCursor[epochKey] = epoch
		} else {
			delete(cur.ConnectorCursor, epochKey)
		}
		// The previous delta remains usable at every intermediate checkpoint.
		cur.ConnectorCursor[key] = encrypted
		cur.ConnectorCursor[rules] = scope
		return nil
	}
	return datasource.ErrFetchFailed
}

// Only a file previously accepted by this data source may be removed.
// Never infer child deletions from an absent item or a deleted folder.
func (c *client) applyDeletions(ctx context.Context, drive string, changed map[string]item,
	cur *types.SyncCursor, h datasource.StreamHandler, allow bool,
) error {
	for id, x := range changed {
		if x.Deleted == nil {
			continue
		}
		key := digest(c.scope, drive, id)
		delete(cur.ConnectorCursor, "folder:"+key)
		if x.Folder != nil || x.RemoteItem != nil {
			continue
		}
		if _, known := cur.ConnectorCursor[key]; !known {
			continue
		}
		if allow {
			err := h.Emit(ctx, types.FetchedItem{
				ExternalID: key, SourceResourceID: drive, IsDeleted: true, RetryOnFailure: true,
			})
			if err != nil && !errors.Is(err, datasource.ErrItemSkipped) {
				return err
			}
		}
		delete(cur.ConnectorCursor, key)
	}
	return nil
}

// Delta omits parentReference.path. Resolve the last version of each parent
// after pagination, fetching missing ancestors at most once per drive.
func (c *client) visitChanges(ctx context.Context, drive string, run *syncRun,
	changed map[string]item, incremental bool, visit func(item, []string) error,
) error {
	ids := make([]string, 0, len(changed))
	for id := range changed {
		if changed[id].Deleted == nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	paths := map[string][]string{}
	var resolve func(string, int) ([]string, error)
	resolve = func(id string, depth int) ([]string, error) {
		if id == "" || depth > 256 {
			return nil, datasource.ErrFetchFailed
		}
		if dirs, ok := paths[id]; ok {
			return dirs, nil
		}
		x, ok := changed[id]
		if !ok {
			var err error
			x, err = c.lookup(ctx, drive, id)
			if err != nil {
				return nil, err
			}
			changed[id] = x
		}
		if x.Deleted != nil {
			// A parent can also disappear in the feed itself, without a lookup.
			return nil, errMissingResource
		}
		if x.Folder == nil {
			return nil, datasource.ErrFetchFailed
		}
		var dirs []string
		if x.ParentReference.ID != "" {
			parent, err := resolve(x.ParentReference.ID, depth+1)
			if err != nil {
				return nil, err
			}
			dirs = append([]string(nil), parent...)
			if seg := dirSegment(x.Name); seg != "" {
				dirs = append(dirs, seg)
			}
		}
		paths[id] = dirs
		return dirs, nil
	}
	// Do not commit folder fingerprints at a file checkpoint: an interrupted
	// subtree must still be traversed when the same delta is replayed.
	folders := map[string]string{}
	for _, id := range ids {
		x := changed[id]
		if x.Folder != nil {
			if x.ParentReference.ID == "" {
				continue
			}
			key := "folder:" + digest(c.scope, drive, id)
			version := digest(x.ParentReference.ID, x.Name)
			folders[key] = version
			if !incremental || run.cursor.ConnectorCursor[key] == version {
				continue
			}
		} else if !c.filter.matches(x.Name) {
			continue
		}
		dirs, err := resolve(x.ParentReference.ID, 0)
		if err != nil {
			return err
		}
		if err = visit(x, dirs); err != nil {
			return err
		}
	}
	// A changed folder may have been visited under its parent first. The
	// walk deduplicates it even when a later page of its listing was missing.
	for key := range run.missingFolders {
		if _, changed := folders[key]; changed {
			return errMissingResource
		}
	}
	// No folder, deletion, or new delta link can pass unacknowledged files.
	if err := run.flush(ctx); err != nil {
		return err
	}
	for k, v := range folders {
		run.cursor.ConnectorCursor[k] = v
	}
	return nil
}

// Retry rejected imports independently of the drive change feed. IDs use the
// validated Graph alphabet (no commas), and are encrypted like delta links.
func savePending(cur *types.SyncCursor, drive string, ids []string) error {
	key := "retry:" + drive
	if len(ids) == 0 {
		delete(cur.ConnectorCursor, key)
		return nil
	}
	blob, err := utils.EncryptAESGCMAlways(strings.Join(ids, ","), utils.GetAESKey())
	if err != nil {
		return err
	}
	cur.ConnectorCursor[key] = blob
	return nil
}

func (c *client) restorePending(
	ctx context.Context, drive string, run *syncRun, changed map[string]item,
) error {
	blob, _ := run.cursor.ConnectorCursor["retry:"+drive].(string)
	if blob == "" {
		return nil
	}
	raw, err := utils.DecryptAESGCM(blob, utils.GetAESKey())
	if err != nil {
		return datasource.ErrInvalidConfig
	}
	for _, id := range strings.Split(raw, ",") {
		if _, ok := changed[id]; ok {
			continue
		}
		x, err := c.lookup(ctx, drive, id)
		if errors.Is(err, datasource.ErrResourceNotFound) || errors.Is(err, datasource.ErrPermissionDenied) {
			// Absence is not a deletion. Wait for an explicit tombstone or restored access.
			run.pending[drive] = append(run.pending[drive], id)
			continue
		}
		if err != nil {
			return err
		}
		if x.File != nil && c.filter.matches(x.Name) {
			changed[id] = x
		}
	}
	return nil
}
