package core

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	// EditTime is the change-detection timestamp string stored in the cursor.
	EditTime(n N) string

	// fetch retrieves one node's content; (nil, nil) means an unsupported
	// type that yields no item.
	Fetch(
		ctx context.Context,
		client *Client,
		n N,
		resourceID string,
		multimodal bool,
	) ([]*types.FetchedItem, error)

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

// runSync is the single implementation behind FetchStream / FetchAll /
// FetchIncremental. With cursor == nil it fetches everything (full sync);
// with a cursor it skips nodes whose recorded edit time is unchanged
// (incremental + resume). resourceIDs comes from the caller: FetchStream /
// FetchIncremental pass config.ResourceIDs (after a non-empty check),
// FetchAll passes its own argument without one.
func runSync[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	resourceIDs []string, cursor *types.SyncCursor, h datasource.StreamHandler,
	ops NodeOps[N],
) (*types.SyncCursor, error) {
	return runSyncMode(ctx, client, config, resourceIDs, cursor, h, ops, false)
}

func runSyncMode[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	resourceIDs []string, cursor *types.SyncCursor, h datasource.StreamHandler,
	ops NodeOps[N], forceFull bool,
) (*types.SyncCursor, error) {
	client.ensureRuntime()
	parentCtx := ctx
	ctx, releaseWorkflow, err := client.policy.workflowContext(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { releaseWorkflow() }()
	yieldNeeded := false
	yieldWorkflow := func() error {
		if !yieldNeeded {
			return nil
		}
		// Durable progress permits waiting source/reparse workflows to run.
		// Never hand off after an unconfirmed checkpoint or expand the pool.
		releaseWorkflow()
		next, release, err := client.policy.workflowContext(parentCtx)
		if err != nil {
			return err
		}
		ctx, releaseWorkflow, yieldNeeded = next, release, false
		return nil
	}

	var prevTimes map[string]map[string]string
	if cursor != nil && cursor.ConnectorCursor != nil {
		prevTimes = ops.DecodeCursorTimes(cursor.ConnectorCursor)
	}
	if history, ok := any(ops).(interface {
		IdentityHistoryTimes() map[string]map[string]string
	}); ok {
		for root, identities := range history.IdentityHistoryTimes() {
			if prevTimes == nil {
				prevTimes = map[string]map[string]string{}
			}
			if prevTimes[root] == nil {
				prevTimes[root] = map[string]string{}
			}
			for token, unknownRevision := range identities {
				if _, confirmed := prevTimes[root][token]; !confirmed {
					prevTimes[root][token] = unknownRevision
				}
			}
		}
	}

	newTimes := make(map[string]map[string]string)
	// Retain unvisited/deferred removals in intermediate checkpoints. A crash
	// must not acknowledge a disappearance before its access restriction commits.
	for root, previous := range prevTimes {
		newTimes[root] = make(map[string]string)
		for token, edited := range previous {
			newTimes[root][token] = edited
		}
	}
	seenAnywhere := make(map[string]bool)
	var missing []types.FetchedItem
	configured := make(map[string]bool)
	for _, root := range resourceIDs {
		configured[root] = true
	}
	for root, previous := range prevTimes {
		if !configured[root] {
			for token := range previous {
				missing = append(
					missing,
					types.FetchedItem{ExternalID: token, IsDeleted: true, SourceResourceID: root},
				)
			}
		}
	}
	lastSync := time.Now()
	plan, err := prepareDocumentPlan(ctx, cursor, resourceIDs, h)
	if err != nil {
		return nil, err
	}
	documentRecovery := len(plan.active) > 0 || len(plan.pending) > 0 || len(plan.failed) > 0
	encodeCursor := func() *types.SyncCursor { return plan.cursor(ops.EncodeCursor(newTimes, lastSync)) }
	if len(plan.active) > 0 {
		// Persist pending work before any fetch/list can fail or policy can be removed.
		if err := h.Checkpoint(ctx, encodeCursor()); err != nil {
			return nil, err
		}
		yieldNeeded = true
	}

	processed := 0
	lastCheckpoint := time.Now()
	// Overlapping selected roots can list the same logical document. A matching
	// completed reparse receipt never needs a second export or embedding pass.
	reparsedVersions := map[string]string{}
	// A data source may name a space and a node inside it (or a node and one of
	// its ancestors). Document identity is the node token, so the second root
	// must record membership without exporting the same document again.
	exportedDocuments := map[string]bool{}
	// Upstream #4736: unchanged nodes earn durable progress too. Unlike the
	// upstream warning-only callback, an unconfirmed checkpoint is fatal here.
	checkpointProcessed := func() error {
		processed++
		if !documentRecovery && processed%FeishuStreamCheckpointInterval != 0 &&
			time.Since(lastCheckpoint) < FeishuStreamCheckpointMaxInterval {
			return nil
		}
		if err := h.Checkpoint(ctx, encodeCursor()); err != nil {
			return fmt.Errorf("feishu sync checkpoint unconfirmed: %w", err)
		}
		lastCheckpoint = time.Now()
		yieldNeeded = true
		return nil
	}
	for _, resourceID := range resourceIDs {
		if err := yieldWorkflow(); err != nil {
			return nil, err
		}
		nodes, partial, err := ops.List(ctx, client, resourceID)
		if err != nil {
			return nil, fmt.Errorf("list %s for resource %s: %w", ops.ResourceNoun(), resourceID, err)
		}
		if partial != nil {
			for _, item := range ops.ListFailureItems(resourceID, partial) {
				if eerr := h.Emit(ctx, item); eerr != nil {
					return nil, eerr
				}
			}
		}

		if newTimes[resourceID] == nil {
			newTimes[resourceID] = make(map[string]string)
		}
		// On a partial listing, carry prior edit times forward so a later full
		// listing can still detect changes and deletions.
		if partial != nil && prevTimes != nil {
			if prev, ok := prevTimes[resourceID]; ok {
				for tok, et := range prev {
					newTimes[resourceID][tok] = et
				}
			}
		}

		currentNodes := make(map[string]bool)
		tally := newFetchTally(len(nodes))
		for i, node := range nodes {
			if err := yieldWorkflow(); err != nil {
				return nil, err
			}
			tok := ops.Token(node)
			currentNodes[tok] = true
			seenAnywhere[tok] = true
			editTimeStr := ops.EditTime(node)
			observeDocument(h, resourceID, tok, "discovered")
			if plan.deferred(resourceID, tok) {
				continue
			}
			// Parent/child-overlapping targets ("space" and "space:node") list
			// this document more than once. The first root that exported it owns
			// the content; later roots only record membership so the cursor and
			// deletion detection stay correct, and no second export is issued.
			if exportedDocuments[tok] {
				newTimes[resourceID][tok] = editTimeStr
				observeDocument(h, resourceID, tok, "unchanged")
				if err := checkpointProcessed(); err != nil {
					return nil, err
				}
				continue
			}

			var prevEdit string
			var hadPrev bool
			if prevTimes != nil {
				if prev, ok := prevTimes[resourceID]; ok {
					prevEdit, hadPrev = prev[tok]
				}
			}
			if history, ok := any(ops).(interface{ PriorRevisionMatches(N) bool }); ok && history.PriorRevisionMatches(node) {
				hadPrev, prevEdit = true, editTimeStr
			}
			if aliases, ok := any(ops).(interface{ ListingOnly(N) bool }); ok && aliases.ListingOnly(node) {
				// A known duplicate remains enumerated: do not publish it again or
				// interpret deduplication as source deletion. Preserve its checkpoint.
				if hadPrev {
					newTimes[resourceID][tok] = prevEdit
				}
				if err := checkpointProcessed(); err != nil {
					return nil, err
				}
				continue
			}

			if !forceFull && reparsedVersions[tok] == editTimeStr && editTimeStr != "" {
				newTimes[resourceID][tok] = editTimeStr
				observeDocument(h, resourceID, tok, "unchanged")
				if err := checkpointProcessed(); err != nil {
					return nil, err
				}
				continue
			}
			if !forceFull && plan.exhausted(tok, editTimeStr) {
				confirmed := false
				if receipts, ok := h.(datasource.StreamReparseReceiptHandler); ok {
					confirmed, err = receipts.ConfirmReparsedDocument(ctx, resourceID, tok, editTimeStr)
					if err != nil {
						return nil, err
					}
				}
				if confirmed {
					reparsedVersions[tok] = editTimeStr
					plan.accepted(resourceID, tok)
					newTimes[resourceID][tok] = editTimeStr
					observeDocument(h, resourceID, tok, "unchanged")
				} else {
					observeDocument(h, resourceID, tok, "retry_exhausted")
				}
				if err := checkpointProcessed(); err != nil {
					return nil, err
				}
				continue
			}

			// Resume/incremental fast-path: a node recorded at its current edit
			// time is unchanged (or already synced this run) - keep the record
			// and Skip re-fetching.
			if !forceFull && hadPrev && prevEdit == editTimeStr && !plan.retry(resourceID, tok) {
				newTimes[resourceID][tok] = editTimeStr
				if IsSupportedDocType(ops.ObjType(node)) {
					observeDocument(h, resourceID, tok, "unchanged")
				} else {
					observeDocument(h, resourceID, tok, "unsupported")
				}
				if err := checkpointProcessed(); err != nil {
					return nil, err
				}
				continue
			}

			items, ferr := ops.Fetch(ctx, client, node, resourceID, config.MultimodalEnabled)
			if ferr != nil {
				tally.fail()
				// Do NOT advance the cursor: the content was never fetched.
				// Retain the prior edit time (if any) so prev != current next
				// run and the node is retried, instead of being permanently
				// skipped on a transient export failure (Tencent/WeKnora#2136).
				if hadPrev {
					newTimes[resourceID][tok] = prevEdit
				}
				if eerr := h.Emit(ctx, types.FetchedItem{
					ExternalID:       tok,
					Title:            ops.Title(node),
					SourceResourceID: resourceID,
					Metadata: FeishuErrorItemMeta(ferr,
						map[string]string{"failure_stage": "fetch_document"}),
				}); eerr != nil {
					var local *datasource.DocumentFailureError
					if !errors.As(eerr, &local) {
						return nil, eerr
					}
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if err := plan.rejected(resourceID, tok, local.Code, editTimeStr); err != nil {
						return nil, err
					}
					documentRecovery = true
				}
			} else {
				// Fetched, or an unsupported type (nothing to fetch): record
				// the current edit time so the node is not re-processed next run.
				newTimes[resourceID][tok] = editTimeStr
				if len(items) > 0 {
					tally.fetch()
					accepted := true
					for _, it := range items {
						if os.Getenv("KNOWHUB_FEISHU_LATEST_CONTENT") == "true" && it != nil && it.
							Metadata["attachment"] != "true" {
							id := it.ExternalID
							it.CurrentSnapshot = func(check context.Context) (*types.FetchedItem, error) {
								check, release, err := client.policy.workflowContext(check)
								if err != nil {
									return nil, err
								}
								defer release()
								// Re-prove current membership and re-fetch the body. Never
								// use the captured node's object IDs or edit times as proof.
								currentNode, err := currentSnapshotNode(check, client, resourceID, tok, ops)
								if err != nil {
									return nil, err
								}
								fresh, err := ops.Fetch(check, client, currentNode, resourceID, config.
									MultimodalEnabled)
								if err != nil {
									return nil, err
								}
								var found *types.FetchedItem
								for _, candidate := range fresh {
									if candidate != nil && candidate.ExternalID == id {
										if found != nil {
											return nil, errors.New("ambiguous current source snapshot")
										}
										found = candidate
									}
								}
								if found == nil {
									return nil, errors.New("current source snapshot unavailable")
								}
								return found, nil
							}
						}
						if eerr := h.Emit(ctx, *it); eerr != nil {
							var local *datasource.DocumentFailureError
							if !errors.As(eerr, &local) {
								return nil, eerr
							}
							if err := ctx.Err(); err != nil {
								return nil, err
							}
							if err := plan.rejected(resourceID, tok, local.Code, editTimeStr); err != nil {
								return nil, err
							}
							// A failed document never acknowledges the fetched edit time.
							if hadPrev {
								newTimes[resourceID][tok] = prevEdit
							} else {
								delete(newTimes[resourceID], tok)
							}
							accepted = false
							documentRecovery = true
							break
						}
					}
					if accepted {
						exportedDocuments[tok] = true
						plan.accepted(resourceID, tok)
					}
				} else {
					// Unsupported type (mindnote/slides/…): no item.
					tally.Skip(ops.ObjType(node))
					observeDocument(h, resourceID, tok, "unsupported")
				}
			}

			if err := checkpointProcessed(); err != nil {
				return nil, err
			}
			if n := i + 1; n%100 == 0 {
				logger.Infof(ctx, "%s stream progress resource=%s %d/%d (%s)",
					ops.LogTag(), resourceID, n, len(nodes), tally.summary())
			}
		}

		// Detect deleted nodes (only when the full tree was listed successfully).
		// A partial listing did not enumerate the whole subtree, so deletion
		// detection would false-positive.
		if partial == nil && prevTimes != nil {
			if prev, ok := prevTimes[resourceID]; ok {
				for tok := range prev {
					if !currentNodes[tok] {
						missing = append(missing, types.FetchedItem{
							ExternalID:       tok,
							IsDeleted:        true,
							SourceResourceID: resourceID,
						})
					}
				}
			}
		}
		logger.Infof(ctx, "%s stream summary resource=%s %s", ops.LogTag(), resourceID, tally.summary())
	}

	for _, item := range missing {
		if err := yieldWorkflow(); err != nil {
			return nil, err
		}
		if plan.deferred(item.SourceResourceID, item.ExternalID) {
			continue
		}
		if !seenAnywhere[item.ExternalID] {
			if err := h.Emit(ctx, item); err != nil {
				return nil, err
			}
			plan.accepted(item.SourceResourceID, item.ExternalID)
		}
		delete(newTimes[item.SourceResourceID], item.ExternalID)
	}
	// Pending work absent from a later listing is still unresolved. Preserve
	// its identity and do not report a complete success or confirmed deletion.
	for _, entry := range plan.failed {
		if !seenAnywhere[entry.ExternalID] && !plan.deferred(entry.SourceResourceID, entry.ExternalID) {
			observeDocument(h, entry.SourceResourceID, entry.ExternalID, "pending_unlisted")
		}
	}
	for _, entry := range plan.pending {
		if !seenAnywhere[entry.ExternalID] && !plan.deferred(entry.SourceResourceID, entry.ExternalID) {
			observeDocument(h, entry.SourceResourceID, entry.ExternalID, "pending_unlisted")
		}
	}
	return encodeCursor(), nil
}

// FetchStreamEngine runs the streaming sync. FetchStream / FetchIncremental
// shells differ only in whether they pass a cursor and how they collect
// results; both route here.
func FetchStreamEngine[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	cursor *types.SyncCursor, h datasource.StreamHandler, ops NodeOps[N],
) (*types.SyncCursor, error) {
	return runSync(ctx, client, config, config.ResourceIDs, cursor, h, ops)
}

// FetchFullStreamEngine revalidates every currently listed resource, including
// unchanged revisions. The old cursor remains the deletion/failure baseline;
// clearing it would lose historical identities and cannot prove reconciliation.
func FetchFullStreamEngine[N any](
	ctx context.Context, client *Client, config *types.DataSourceConfig,
	cursor *types.SyncCursor, h datasource.StreamHandler, ops NodeOps[N],
) (*types.SyncCursor, error) {
	return runSyncMode(ctx, client, config, config.ResourceIDs, cursor, h, ops, true)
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
	if _, err := runSync(ctx, client, config, resourceIDs, nil, ch, ops); err != nil {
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
	next, err := runSync(ctx, client, config, config.ResourceIDs, cursor, ch, ops)
	if err != nil {
		return nil, nil, err
	}
	return ch.items, next, nil
}
