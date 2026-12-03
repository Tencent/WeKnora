# Preserve citation metadata across graph, analysis and cached references

Upstream #4087, `8125ed250f5ea404445e7952359a6ac686d90afc`, previously reviewed
as MERGE, fixes three remaining constructors. The initial implementation, final
v0.9.1 paths and tests were checked against accepted main `09d812f3`.

- Graph results retain the document description and existing human-readable
  custom metadata, in addition to the existing document/KB identity, chunk
  revision, parent, source locators and channel. Their graph score stays zero.
- Successful optional data analysis includes that document's existing custom
  metadata. The result remains a synthetic analysis result; no original-file
  coordinates are invented for generated output.
- JSON/Redis reference reconstruction retains channel, custom metadata and
  matched content. Missing/incorrectly typed optional fields stay empty for old
  messages. Existing citation locators and body remain unchanged.

Only already-public DTO fields are populated. The existing CustomMetadataText
conversion is reused; operational/internal metadata is not copied wholesale.
No permission, retrieval score, provider call, physical call audit, source proof,
Go Personal MCP schema, database migration or reindex changes are introduced.

## Validation

Identical tests on accepted `09d812f3` actually fail for graph metadata and cached
metadata; the old-cache positive control passes. After the fix, 13 actual native
pipeline/handler root groups x3 race = 39 PASS, no skips/failures. This includes
existing cache locator roundtrip, shared model scope and QuickAnswer lifecycle
regressions. See [local evidence](evidence/citation-metadata-local-before-after.json).
This particular local pipeline/handler test link succeeded; it does not remove
the separate Windows whole-service test linker limitation.

The dedicated native cloud workflow repeated the same baseline failures and
candidate race checks and preserved artifacts. #411 is accepted at `68db00df`:
16 final-head checks SUCCESS / 3 SKIPPED, native 39 root passes. See
[accepted batch](91-evaluation-settings-accepted-checkpoint.md). Live website/Redis navigation,
Codex/Go MCP, enterprise business A/B, test deployment and production remain
NOT_RUN. No paid provider call or test-server operation was made.

This completes one already-reviewed implementation item; it does not add a new
upstream semantic-review count. Refresh its pinned local blobs after accepted
merge, preserving the wider retrieval/source guard dependencies.
