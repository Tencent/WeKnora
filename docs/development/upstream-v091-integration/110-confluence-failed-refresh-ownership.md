# Confluence failed full-refresh ownership

Subsequent acceptance: merged with exact-head applicable CI and native before/after evidence. The candidate-time status below is retained as history; current delivery/explicit skips and NOT_RUN boundaries are recorded in [116](116-confluence-and-feishu-accepted-checkpoint.md).

Upstream: #5431, `ff016ebf322bd46f52d7af113b07f0cd894c8747`; final implementation inspected at `71c32af9273482e0dad013d0e3bea2f4d719516c`. Local functional baseline: `79daa1dbf439205008b51e5af159c70cd30dfd69`; candidate parent includes documentation main `f7db08bcce8f9bb5161b66f7d3f6263e11a8eaf4`.

## Actual gap and adaptation

The existing connector already implements Server/Cloud streams, resumable full-sync checkpoints, page-tree ownership, cut-short-listing existence probes, no-empty-list deletion and mass-shrink guards. It must not be replaced wholesale.

In `internal/datasource/connector/confluence/connector.go:fetchStream`, failed body/conversion paths preserve old ownership only for incremental sync. If an existing page fails during a full refresh, the completed cursor loses the page. Later sync can no longer emit a legitimate deletion event for that previously indexed document. This is a cursor bookkeeping defect, not evidence that any live enterprise document was deleted or leaked.

Decision: **ADAPT** the final #5431 failure handling to the existing enterprise stream. Consolidate body/conversion errors, preserve prior deletion ownership on full-sync failure with an empty (not freshly synced) version, and preserve the old version on incremental failure. Cancellation still aborts; failure emits must succeed before ownership changes. Successful emits/checkpoints, moved and overlapping roots, post-enumeration deletion probes and mass-deletion protection remain unchanged. This does not treat a failed page as refreshed, generate a new cursor schema, change credentials, or start a sync.

Reviewed dependency paths: connector `fetchStream` and `markdownItem`; `types.go:prepareSyncCursors`; `connector_stream_test.go` full-sync retry/tombstone/checkpoint, ownership and deletion protection contracts; final upstream two-file patch/test. No migration or environment configuration is introduced. Existing HTTP transport fixtures exercise the real connector without connecting to Confluence.

## Validation and rollout

The exact new test on unchanged local source **FAILS** at `failed full refresh must retain prior deletion ownership`; compilation succeeded. It also checks that the failed event remains a permission failure, then exercises both later retry and later deletion after repair. Candidate local full connector race suite **PASS: 114 root groups x3 =342 root PASS, 390 total PASS events, zero failures/skips**; Go vet and diff check PASS. Cloud exact-head CI is pending at proposal creation. See [native local receipt](evidence/confluence-retained-ownership-local.json). The dedicated Linux workflow repeats all native connector tests three times and requires actual baseline behavior failure, positive retry/deletion controls and existing mass-deletion/table/source/checkpoint tests. Build errors or skips cannot satisfy reproduction.

Source development: candidate complete. CI: pending. Test deployment, real authorized Confluence sync/permission acceptance, business knowledge quality A/B and production deployment: **NOT_RUN**. No test-server or external-provider work is performed. This candidate is not counted as an additional completed semantic registry entry until accepted-source evidence is registered and the matrix regenerated.

Risk: this retains tracking needed by future safe deletion reconciliation; it does not itself tombstone a document or prove the deletion/retrieval authorization path end to end. A future source deletion still passes the existing safeguards. No backfill, full refresh, index rebuild, task reset or business-data cleanup is required to deploy the code; already-lost historical ownership requires separately scoped inspection.

The final v0.9.1 connector also has document-attachment enumeration (#4953) and typed per-item ingest-failure continuation (`8941b3a86`), which are separate dependency chains. This patch does not claim those capabilities are present locally or import them through the small #5431 fix. Local source/stream contracts must be assessed before either is adapted.
