# Consumer fixture waits for metadata registration

Accepted [#438](https://github.com/suoak/WeKnora/pull/438), final head
`517773fb24ccda7c703ad0465deb51512ffdeb11`, merged main
`151837cb0ddc6a87ad60b82ab0f430731955b64c`:12 actual CI SUCCESS/3 SKIP,
including full backend, startup smoke and isolated Feishu/Redis/queue coverage.
[Exact-head acceptance](evidence/pr-438-acceptance.json). No deployment or
business/production acceptance is implied by these CI results.

The accepted #433 App run initially failed unchanged `TestConsumerProbeDoesNotBorrowAnUnrelatedControllerDeadline` with a generic probe failure. Its original log, unchanged30-race local success and unchanged-head full-CI retry are retained in accepted evidence. That historical failure's exact cause remains UNCONFIRMED.

Separate source inspection found a real fixture readiness gap. Pinned Asynq v0.26.0 `internal/rdb/rdb.go:WriteServerState` writes the server and worker registry ZSETs in separate commands, then invokes a Lua script that SETEXes the server metadata. Its heartbeat calls this method on startup. Existing tests wait only for registry cardinality, so they can invoke the real probe while its required metadata is not written yet. Source ordering proves the precondition is insufficient; it does not prove this was the cause of every previous failure.

The shared test fixture now waits for its one actual server key and successful metadata GET before installing failure hooks or testing canceled controller contexts. Original per-test cardinality, single probe, error, identity, cancellation and registry-preservation assertions remain unchanged. The production500ms inspection budget and one-second source timeout remain unchanged. This adds no product code, startup retry behavior, new task/probe framework or server operation.

Local existing regressions PASS: four groups x30race=120rootPASS, zero failures/skips. All original test functions/assertions are byte-identical after newline normalization; [actual command/source/log receipt](evidence/consumer-fixture-readiness-local.json). Cloud exact-head CI passed as recorded above. Real Redis/miniredis and existing controller/context contracts remain applicable; no fake consumer success is substituted. This is test setup hardening, not evidence of repaired production synchronization, business quality or a confirmed server fault. Deployment and live business acceptance NOT_RUN; no semantic audit count added.
