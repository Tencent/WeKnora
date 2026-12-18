package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// engine.go holds the single generic streaming sync engine shared by the wiki
// Connector and the Drive DriveConnector. The per-connector differences (node
// type, listing API, edit-time field, cursor wire format, fetch dispatch,
// log tag) are isolated behind the NodeOps adapter interface. FetchAll /
// FetchIncremental are thin wrappers over the same engine that collect Emits
// instead of streaming them.
//
// Behaviour note (deliberate, see ADR-0005 / design §2.4):
//   - Resume/incremental fast-path: a node recorded at its current edit time
//     is skipped, keeping the cursor entry.
//   - A fetch failure does NOT advance the cursor: the prior edit time is
//     retained so the node is retried next run instead of being permanently
//     skipped on a transient export failure (Tencent/WeKnora#2136). This now
//     also holds for the FetchIncremental path (previously it advanced the
//     cursor before fetching, a latent #2136 bug).
//   - Logs use the "stream progress/summary" wording uniformly; the
//     FetchIncremental path additionally gains per-100 progress + tally
//     summary logs it did not Emit before (log-only change).

// NodeOps adapts one connector's node type to the shared sync engine. Every
// method is a pure accessor or a thin wrapper - no engine logic lives here.
type NodeOps[N any] interface {
	// List returns every syncable node under resourceID. A non-nil partial
	// (with err == nil) signals a partial listing: nodes is still usable and
	// the sync continues, but the caller surfaces the failed sub-trees via
	// ListFailureItems. A non-nil err is fatal and aborts the sync.
	List(ctx context.Context, client *Client, resourceID string) (nodes []N, partial error, err error)

	Token(n N) string
	Title(n N) string
	ObjType(n N) string
	// EditTime is an opaque change key stored in the cursor (time and/or path).
	EditTime(n N) string

	// fetch retrieves one node's content; (nil, nil) means an unsupported
	// type that yields no item.
	Fetch(ctx context.Context, client *Client, n N, resourceID string) ([]*types.FetchedItem, error)

	// ListFailureItems converts a partial-listing error into error FetchedItems.
	ListFailureItems(resourceID string, partial error) []types.FetchedItem
	// ResourceNoun is the noun in user-visible error text: "nodes" / "files".
	ResourceNoun() string
	// EmptyResourceIDsError is the connector-specific message when no resource
	// IDs are configured (wiki/drive text differs and is preserved verbatim).
	EmptyResourceIDsError() string
	// LogTag is the log prefix: "[Feishu]" / "[FeishuDrive]".
	LogTag() string

	// DecodeCursorTimes extracts the per-resource edit-time map from a
	// persisted ConnectorCursor (nil-safe: returns nil when absent).
	DecodeCursorTimes(m map[string]interface{}) map[string]map[string]string
	// EncodeCursor wraps the engine's internal times map into the connector's
	// wire-format SyncCursor. JSON-marshals for snapshot isolation, mirroring
	// the original FeishuCursor.toSyncCursor / FeishuDriveCursor.toSyncCursor.
	EncodeCursor(times map[string]map[string]string, lastSync time.Time) *types.SyncCursor
}

// nodeDirPathOps is an optional capability on NodeOps adapters that already
// resolve per-node directory paths during List so fetch-failure error items
// preserve the same folder-qualified label as ingest-failure error items.
type nodeDirPathOps[N any] interface {
	DirPath(n N) string
}

// deleteConfirmer is an optional NodeOps capability. Feishu's node listing is
// permission-filtered: a node the app can no longer read disappears from the
// listing while the document still exists. Before reporting such a node
// deleted, the engine asks the connector to confirm it is really gone, so a
// revoked permission never turns into a deleted knowledge item.
type deleteConfirmer[N any] interface {
	// ConfirmDeleted reports whether token was really deleted in the source
	// (true), is still present but unlistable (false, nil), or could not be
	// checked (false, err). A non-nil err keeps the node and reports a
	// per-item error instead of deleting.
	ConfirmDeleted(ctx context.Context, client *Client, resourceID, token string) (bool, error)
}

// CollectHandler is the StreamHandler used by FetchAll / FetchIncremental to
// gather every Emitted item into a slice instead of streaming. Checkpoint is a
// no-op: those paths return a single cursor at the end.
type CollectHandler struct {
	items []types.FetchedItem
}

func (h *CollectHandler) Emit(_ context.Context, item types.FetchedItem) error {
	h.items = append(h.items, item)
	return nil
}

func (h *CollectHandler) Checkpoint(_ context.Context, _ *types.SyncCursor) error { return nil }

// fullSyncPending is checkpoint-only state. A retried full pass must skip work
// completed before the checkpoint while keeping unseen deletion identities.
const fullSyncPending = "feishu_full_sync_pending"

// runSync is the single implementation behind FetchStream / FetchAll /
// FetchIncremental. With cursor == nil it fetches everything (full sync);
// with a cursor it skips nodes whose recorded edit time is unchanged
// (incremental + resume), unless forceFull is set. Full runs retain cursor
// identities for deletion tracking. resourceIDs comes from the caller: FetchStream /
// FetchIncremental pass config.ResourceIDs (after a non-empty check),
// FetchAll passes its own argument without one.
func runSync[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	resourceIDs []string, cursor *types.SyncCursor, h datasource.StreamHandler,
	ops NodeOps[N], forceFull bool,
) (*types.SyncCursor, error) {
	var prevTimes map[string]map[string]string
	if cursor != nil && cursor.ConnectorCursor != nil {
		prevTimes = ops.DecodeCursorTimes(cursor.ConnectorCursor)
	}

	resumingFull := false
	if cursor != nil {
		resumingFull, _ = cursor.ConnectorCursor[fullSyncPending].(bool)
	}
	fullRun := forceFull || resumingFull
	forceFull = forceFull && !resumingFull

	// Keep unseen entries in checkpoints until a complete listing proves them
	// deleted. This also preserves later resources if a run is interrupted.
	newTimes := make(map[string]map[string]string)
	for _, resourceID := range resourceIDs {
		newTimes[resourceID] = make(map[string]string)
		for token, edit := range prevTimes[resourceID] {
			if forceFull {
				// Invalidating the value (not the identity) makes failed full
				// fetches retryable even if the source timestamp is unchanged.
				edit = "!pending-full-fetch"
			}
			newTimes[resourceID][token] = edit
		}
	}
	lastSync := time.Now()

	processed := 0
	lastCheckpoint := time.Now()
	// maybeCheckpoint persists progress on a node-count or wall-clock cadence.
	// Skipped nodes count too: a round where every node was already up to date
	// would otherwise write no checkpoint at all, so the next run fell back to
	// the previous cursor snapshot and re-fetched the whole tree (#4712).
	maybeCheckpoint := func() {
		if processed%FeishuStreamCheckpointInterval != 0 &&
			time.Since(lastCheckpoint) < FeishuStreamCheckpointMaxInterval {
			return
		}
		checkpoint := ops.EncodeCursor(newTimes, lastSync)
		if fullRun {
			checkpoint.ConnectorCursor[fullSyncPending] = true
		}
		if cerr := h.Checkpoint(ctx, checkpoint); cerr != nil {
			logger.Warnf(ctx, "%s stream Checkpoint failed: %v", ops.LogTag(), cerr)
		}
		lastCheckpoint = time.Now()
	}
	for _, resourceID := range resourceIDs {
		nodes, partial, err := ops.List(ctx, client, resourceID)
		if err != nil {
			return nil, fmt.Errorf("list %s for resource %s: %w", ops.ResourceNoun(), resourceID, err)
		}
		var deletedRes *SelectedResourceDeletedError
		if errors.As(partial, &deletedRes) {
			tokens := make([]string, 0, len(prevTimes[resourceID])+1)
			if prevTimes != nil {
				for tok := range prevTimes[resourceID] {
					tokens = append(tokens, tok)
				}
				slices.Sort(tokens)
			}
			if len(tokens) == 0 && deletedRes.Token != "" {
				tokens = append(tokens, deletedRes.Token)
			}
			for _, tok := range tokens {
				if eerr := h.Emit(ctx, types.FetchedItem{
					ExternalID:       tok,
					IsDeleted:        true,
					ReplacesSubtree:  true,
					SourceResourceID: resourceID,
					Metadata: map[string]string{
						types.MetaKeySelectedResourceDeleted: "true",
					},
				}); eerr != nil {
					return nil, eerr
				}
			}
			delete(newTimes, resourceID)
			processed++
			maybeCheckpoint()
			logger.Infof(ctx, "%s selected resource deleted in source resource=%s token=%s",
				ops.LogTag(), resourceID, deletedRes.Token)
			continue
		}
		if partial != nil {
			for _, item := range ops.ListFailureItems(resourceID, partial) {
				if eerr := h.Emit(ctx, item); eerr != nil {
					return nil, eerr
				}
			}
		}

		currentNodes := make(map[string]bool)
		tally := newFetchTally(len(nodes))
		for i, node := range nodes {
			tok := ops.Token(node)
			currentNodes[tok] = true
			editTimeStr := ops.EditTime(node)

			var prevEdit string
			var hadPrev bool
			if prevTimes != nil {
				if prev, ok := prevTimes[resourceID]; ok {
					prevEdit, hadPrev = prev[tok]
				}
			}

			// Resume/incremental fast-path: a node recorded at its current edit
			// time is unchanged (or already synced this run) - keep the record
			// and Skip re-fetching.
			if !forceFull && hadPrev && prevEdit == editTimeStr {
				newTimes[resourceID][tok] = editTimeStr
				datasource.RecordUnchangedItem(h)
				processed++
				maybeCheckpoint()
				continue
			}

			items, ferr := ops.Fetch(ctx, client, node, resourceID)
			if ferr != nil {
				tally.fail()
				// Do NOT advance the cursor: the content was never fetched.
				// Retain the prior edit time (if any) so prev != current next
				// run and the node is retried, instead of being permanently
				// skipped on a transient export failure (Tencent/WeKnora#2136).
				// The seeded entry keeps the prior key, or the invalidated
				// full-fetch key, without losing its deletion identity.
				errItem := types.FetchedItem{
					ExternalID:       tok,
					Title:            ops.Title(node),
					SourceResourceID: resourceID,
					Metadata:         FeishuErrorItemMeta(ferr, nil),
				}
				if dirOps, ok := ops.(nodeDirPathOps[N]); ok {
					if dir := dirOps.DirPath(node); dir != "" {
						errItem.FileName = dir + "/" + SanitizeFileName(ops.Title(node))
					}
				}
				if eerr := h.Emit(ctx, errItem); eerr != nil {
					return nil, eerr
				}
			} else if len(items) > 0 {
				itemIngestFailed := false
				for _, it := range items {
					if eerr := h.Emit(ctx, *it); eerr != nil {
						if errors.Is(eerr, datasource.ErrItemIngestFailed) {
							itemIngestFailed = true
							continue
						}
						return nil, eerr
					}
				}
				if itemIngestFailed {
					tally.fail()
					// Keep the prior edit time (or leave the node absent) so a
					// single item's ingest failure retries on a later sync
					// without blocking unrelated nodes or newly added resources.
				} else {
					tally.fetch()
					newTimes[resourceID][tok] = editTimeStr
				}
			} else {
				// Unsupported type (mindnote/slides/…): record the current edit
				// time so the node is not re-processed next run.
				newTimes[resourceID][tok] = editTimeStr
				tally.Skip(ops.ObjType(node))
			}

			processed++
			maybeCheckpoint()
			if n := i + 1; n%100 == 0 {
				logger.Infof(ctx, "%s stream progress resource=%s %d/%d (%s)",
					ops.LogTag(), resourceID, n, len(nodes), tally.summary())
			}
		}

		// Detect deleted nodes (only when the full tree was listed successfully).
		// A partial listing did not enumerate the whole subtree, so deletion
		// detection would false-positive. Connectors whose listing is
		// permission-filtered implement deleteConfirmer so a node that merely
		// became unreadable is kept rather than treated as deleted.
		if partial == nil && prevTimes != nil {
			if prev, ok := prevTimes[resourceID]; ok {
				confirmer, _ := ops.(deleteConfirmer[N])
				for tok := range prev {
					if currentNodes[tok] {
						continue
					}
					if confirmer != nil {
						confirmed, cerr := confirmer.ConfirmDeleted(ctx, client, resourceID, tok)
						if cerr != nil {
							// Could not tell whether the node is gone: keep its
							// cursor entry (it stays a candidate next run) and
							// surface a per-item failure so the round is partial.
							errItem := types.FetchedItem{
								ExternalID:       tok,
								SourceResourceID: resourceID,
								Metadata:         FeishuErrorItemMeta(cerr, nil),
							}
							if eerr := h.Emit(ctx, errItem); eerr != nil {
								return nil, eerr
							}
							continue
						}
						if !confirmed {
							// Still present in the source (permission filtered):
							// keep the cursor entry and do not emit a deletion.
							continue
						}
					}
					if eerr := h.Emit(ctx, types.FetchedItem{
						ExternalID:       tok,
						IsDeleted:        true,
						ReplacesSubtree:  true,
						SourceResourceID: resourceID,
					}); eerr != nil {
						return nil, eerr
					}
					delete(newTimes[resourceID], tok)
				}
			}
		}
		logger.Infof(ctx, "%s stream summary resource=%s %s", ops.LogTag(), resourceID, tally.summary())
	}

	return ops.EncodeCursor(newTimes, lastSync), nil
}

// FetchStreamEngine runs the streaming sync. FetchStream / FetchIncremental
// shells differ only in whether they pass a cursor and how they collect
// results; both route here.
func FetchStreamEngine[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	cursor *types.SyncCursor, h datasource.StreamHandler, ops NodeOps[N],
) (*types.SyncCursor, error) {
	return runSync(ctx, client, config, config.ResourceIDs, cursor, h, ops, false)
}

// FetchFullStreamEngine refetches all nodes while retaining deletion identities.
func FetchFullStreamEngine[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	cursor *types.SyncCursor, h datasource.StreamHandler, ops NodeOps[N],
) (*types.SyncCursor, error) {
	return runSync(ctx, client, config, config.ResourceIDs, cursor, h, ops, true)
}

// FetchAllEngine runs a full sync, collecting every item into a slice. It
// passes the caller-supplied resourceIDs without a non-empty check (mirroring
// the original FetchAll which accepted an empty list and returned no items).
// On error any partially collected items are discarded, matching the original
// behaviour (a fatal list error dropped everything collected so far).
func FetchAllEngine[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	resourceIDs []string, ops NodeOps[N],
) ([]types.FetchedItem, error) {
	ch := &CollectHandler{}
	if _, err := runSync(ctx, client, config, resourceIDs, nil, ch, ops, false); err != nil {
		return nil, err
	}
	return ch.items, nil
}

// FetchIncrementalEngine runs an incremental sync against cursor, collecting
// items. resourceIDs come from config.ResourceIDs (non-empty check is the
// caller's responsibility).
func FetchIncrementalEngine[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	cursor *types.SyncCursor, ops NodeOps[N],
) ([]types.FetchedItem, *types.SyncCursor, error) {
	ch := &CollectHandler{}
	next, err := runSync(ctx, client, config, config.ResourceIDs, cursor, ch, ops, false)
	if err != nil {
		return nil, nil, err
	}
	return ch.items, next, nil
}
