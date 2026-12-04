# CSV permanent failure and durable terminal state

Accepted #429, main `79daa1dbf439205008b51e5af159c70cd30dfd69`, final head
`51fba24210bcaa6303c602fcd8d40e9b13807152`. Initial base was accepted main
`5e809bc2b50b38ac8df00945501fbb6b52e62099`.
Upstream #4485 (`b595e874eabacf0685bbcbfa86fb7f3e5e1d9d29`) is partially
present: bounded streaming, preflight and cancellation already exist. The pending
gap is failure handling in the current enterprise service layout.

Recognize typed/wrapped `ErrCSVMarkdownTooLarge` in the existing knowledge parse
failure classifier. Reuse its durable write, original source/cancel/delete fences,
safe `parser_resource_limit` guidance and `asynq.SkipRetry` only after a successful
write. Do not synthesize a successful parser result or add another task framework.

Temporary documents use the existing trusted retry-context adapter in addition
to native Asynq metadata. A permanent CSV expansion saves failed state immediately
instead of consuming the remaining parse budget. Any `MarkFailed` error is
propagated and cannot be acknowledged as success. Transient failures with budget
retain their existing retry behavior. Bounded failure messages end on valid UTF-8.
Attachment ownership, resource-tenant resolution and Office restrictions stay in
the existing path. There is no new model request, migration, reparse or reindex.

Required native verification replays the exact old-type-compatible tests on the
accepted pre-fix source, requiring actual classifier, failed-state persistence,
transient retry and real SQLite/PostgreSQL failures. Successful old temporary
CSV rejection remains a positive control. Candidate tests run three race
repetitions and retain original source-replacement/cancel/delete/Office contracts.
Native repository tests persist real knowledge failure metadata and attachment
terminal state, retain process overrides and reject foreign-tenant reads. Failure
injection tests prove database-save failures remain visible.

| Stage | Status |
|---|---|
| Candidate source / unchanged baseline contracts | MERGED #429 |
| Local service vet / workflow YAML / whitespace | PASS |
| Initial native baseline/candidate/required isolated PostgreSQL | Actual six required failures before; seven root groups x3race=21PASS0skip after, including real SQLite/PostgreSQL |
| Final expanded Office/fork/source contracts |21groups x3race=63rootPASS0skip, required actual SQLite/PostgreSQL |
| Applicable cloud CI / merge |15 SUCCESS/3 SKIP; exact five changed-file blobs match native source/head/accepted merge |
| Test deployment / real business parsing / production | NOT_RUN |

Local service runtime linking has the recorded Windows dependency constraint;
native behavior evidence must come from the mandatory Linux job. This does not
claim exactly-once task delivery or alter all parser permanent-error categories.
Generic errors keep their finite retry budget, and late durable-save failures
may retry deterministic parsing. No historical or production task is dispatched.

Initial cloud lint flagged an unused fake-repository context parameter; rename
it `_` without changing assertions. The first native run included the existing
failure-policy/source controls; the final job also explicitly requires all three
real Office guards and six attachment fork-scope cases by their actual names.
Final applicable CI passed. Initial results remain distinct from that final gate.
See [native before/after/source proof](evidence/csv-terminal-native-before-after.json)
and [final-head CI receipt](evidence/pr-429-acceptance.json). Deployment and real
business acceptance remain NOT_RUN; frozen5e809bc2 materials predate this change.
