# Evaluation runtime model identity and retained recovery

Accepted #427, merged main `5e809bc2b50b38ac8df00945501fbb6b52e62099`,
final head `0d12f008ab97bb41e5bf4344f5e85411aed5e639`.
No source-review completion count is added by this fix.

The existing center persists exact invocation receipts, freezes selected model
IDs/configuration and rejects resume after a configuration change. Its model
configuration hash previously covered ID, type and parameters, while native
embedding/chat/rerank clients also select the physical model using `Name` and
`Source`. Editing those fields on the same row could leave the hash unchanged,
allowing incompatible results to be compared or retained work to resume.

Add those two runtime fields to the existing hash. Display names and descriptions
remain metadata and do not invalidate comparability. Reuse the existing admission,
resume guard, immutable configuration and exact-receipt storage; introduce no new
task, migration, provider invocation, model governor or replay mechanism.

The same old-type-compatible tests run against frozen `04e75eb4` and the candidate:

- All three model roles must change identity when their name or source changes.
- Display metadata alone must preserve identity.
- Real SQLite and required isolated PostgreSQL runs retain a completed receipt
  and pause. Changed chat name/source must reject the actual service resume
  before changing control or starting work. Restoring the selection permits
  resume and retains the identical original receipt and step count.

The baseline workflow requires ten specific assertion failures and the metadata
positive control. Build failure or skipped PostgreSQL does not count. Candidate
contracts run three times with the race detector alongside the existing center,
native Rerank/search, historical recovery and HTTP regressions.

| Delivery stage | State |
|---|---|
| Candidate code and unchanged baseline contract | MERGED #427 |
| Local service vet / workflow YAML / whitespace | PASS |
| Native baseline reproduction / candidate race / required PostgreSQL | Ten leaf assertion FAILs plus metadata PASS before; 24groups x3race=72rootPASS0skip after; native durable stores PASS |
| Applicable cloud CI / merge | 14 SUCCESS /3 SKIP; accepted5e809bc2 |
| Test deployment / live center / real quality and cost A/B | NOT_RUN |
| Production | NOT_RUN |

The hash format changes intentionally: older stored configurations cannot prove
which physical name/source was used and are not silently upgraded. Their data
and outcomes remain queryable; resume across this boundary fails the existing
configuration guard. To execute a new run, administrators use a new retry identity
and explicit budget. This change does not schedule such runs or bill providers.

This bounded hash covers persisted model selection and parameters, not a complete
snapshot of externally mutable provider catalogs, deployment defaults or upstream
model weights. It does not establish a hard financial budget or business quality
improvement. Additional Wiki/MCP/negative/permission evaluation modes and the
recorded financial-governance work remain separate outstanding requirements.

Evidence: [native before/after and exact source](evidence/evaluation-runtime-identity-native.json),
[final-head CI receipt](evidence/pr-427-acceptance.json). Initial run47155393680
failed only its evidence script's nonexistent intermediate test names; actual
leaf contracts passed. The corrected checker requires the four actual SQLite/
PostgreSQL leaves, with original tests and assertions retained.
