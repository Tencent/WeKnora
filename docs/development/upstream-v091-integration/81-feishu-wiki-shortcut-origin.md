# Feishu Wiki shortcut origin: selective adaptation

## Source chain and actual local gap

Upstream #4565, `f0e93abafa7f51a1c2a67517640e6563ec17f0d5`, changes the provider
field to `origin_node_token` and expands shortcut descendants. Its final helper
chain through v0.9.1 includes #5027,
`110be5e87469ddbff0e26f4dfb0dab0d59876117`, which skips expansion when origin
metadata is missing. Both commits and the final helper were read. Later changes
on shared connector files remain separate reviews, not automatic coverage.

KnowHub already resolves shortcuts in its bounded personal resource browser and
collection discovery. However, WikiNode decoded only `origin_node_id`; the
canonical provider response left OriginNodeID empty and failed identity-bound
expansion. The existing HTTP-bound shortcut test had encoded only the legacy
spelling, masking this failure. Changing only its two wire fields reproduces
failures for children, cycle and denied-origin scenarios on accepted 35035f1c.

The candidate reads the canonical token, accepts legacy snapshots, prioritizes
an explicit canonical value (including empty), and writes the canonical spelling.
Malformed token types cannot partially overwrite a previously held node identity.
It does not change traversal, grants, OAuth references, folder paths or cursors.

## Final feature decision: ADAPT, not wholesale MERGE

| Upstream commit | Decision | Current implementation / remaining difference |
|---|---|---|
| f0e93ab / #4565 | ADAPT | Canonical origin-token gap repaired in candidate; retain bounded personal browser/collection traversal. Legacy wikiOps still uses RecursiveFrom and does not gain the upstream eager shortcut expansion. |
| 110be5e / #5027 | ADAPT | Read final missing-origin policy; retain local refusal to advance unresolved identity/frontier. Do not silently acknowledge an incomplete selected subtree or broaden access by an alias. |

The personal call chains are `ListResources -> ResolveCredentialReference ->
ReadResourcePage` and `advanceCollection -> batchContext -> credential/config
version check -> AdvanceDiscovery -> ReadResourcePage`. Shortcut resolution
continues to require the current user's identity, matching returned space/node,
eight-hop/cycle bounds, and stable resolved targets across pagination. Discovery
retains one-page frontiers, visited-target deduplication, depth/capacity bounds,
transactional batch admission and deferred denied children. Legacy recursive sync
and live personal discovery are not declared equivalent implementations.

No database migration/configuration/API-key/MCP tool change or additional approval
for already authorized daily sync is introduced. Existing selected-resource,
checkpoint, publication and source-permission mechanisms remain authoritative.

## Validation and delivery

Same existing canonical-response test: actual baseline FAIL in three named child
scenarios; candidate PASS. Six related top-level decoder/resource/discovery groups
pass three race repetitions (18 root passes). Legacy field, canonical priority,
empty identity and malformed-type cases are included. Full Core/Wiki/Drive race-three regression PASS on 0bcf2868b. A subsequent
JSON-null compatibility correction also passes the six targeted groups race-three;
the final-head full connector cloud CI must still pass. The focused
cloud workflow retains actual baseline assertion failures and full candidate
connector evidence. Compilation failures cannot count as behavior reproduction.

See `evidence/feishu-origin-token-local.json` for exact local evidence hashes.
These are loopback provider fixtures, not a live Feishu/OAuth acceptance. Live
business sync, test deployment and production are NOT_RUN. No actual provider
credentials, test-server operation, document reparse, index rebuilding, cursor
reset, source deletion or MySQL operation is involved.

Accepted update: #405 merged as463a4f963, final head11 SUCCESS/3 SKIPPED. Final-head
cloud Core/Wiki/Drive241 passed roots x3 race PASS (723 root passes); two live roots
SKIPPED. Same baseline three named subcase FAILs and source/artifact equivalence
verified. Live sync/deployment NOT_RUN. See [85](85-accepted-feishu-model-batch.md).
