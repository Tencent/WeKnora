# Evaluation runtime model identity and retained recovery

Candidate based on `9d5bd9636317cf97ff1f8ffb3234fb2dcef02f55`.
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
| Candidate code and unchanged baseline contract | DEVELOPED |
| Local service vet / workflow YAML / whitespace | PASS |
| Native baseline reproduction / candidate race / required PostgreSQL | NOT_RUN |
| Applicable cloud CI / merge | NOT_RUN |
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
