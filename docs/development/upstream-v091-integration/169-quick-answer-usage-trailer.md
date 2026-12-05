# Quick-answer completion must retain the provider usage trailer

Upstream 082830415161335c3ab3d0f2b2690755d0d9763c (#5253) fixes a narrow observability gap: a provider assembler can emit finish/Done without usage and then emit a second Done containing usage. Current main ignores the second message or exits the fallback consumer, so the answer can complete without its provider Token totals. The local typed final-answer Usage field and message assignment already exist; they are reused, without introducing the upstream interface-based event field or a second completion-handler framework.

The RAG stream retains the latest provider usage while suppressing duplicate terminal text, and emits exactly one closing answer when the channel closes or a finished turn is canceled. The fallback consumer uses the same finish-then-drain behavior, preserves decoded terminal content before deciding whether an empty-length explanation is needed, ignores post-finish duplicate content, and stops waiting on context cancellation. A completed answer can be retained after cancellation; an unfinished canceled turn does not manufacture a successful fallback. No additional provider/model request is introduced.

The existing quick-answer completion boundary now forwards the message's retained usage to AgentCompleteData. Nil remains absent; provider total/cache values are kept rather than recomputed or summed from duplicate trailers. Existing persistence-before-publish ordering, context.WithoutCancel for a finished answer, source/Personal exact-input preparation, physical invocation audit, ledger and unknown-result protections are preserved. This improves cost visibility; it does not implement prices, estimate missing provider usage or demonstrate a billing reduction.

The continuation of upstream truncation patches 78d7d862/407b1840 remains intact. Existing fallback tests are adapted to content events followed by one Done, preserving partial text, truncation flags, decoded resource tails and the premature-close fallback behavior.

## Validation state

Local gofumpt and git diff checks: PASS. Windows package execution: NOT_RUN due the documented native-link/preparation constraint. Linux workflow copies the identical three trailer/completion fixtures onto frozen main4af36d5c, requires the actual expected failures, then runs stream/fallback/truncation/completion race cases three times. Cloud result: NOT_RUN at preparation. All model streams are fixtures; no paid calls or business data are used.

Test deployment, real provider/client usage-trailer acceptance, model cost/billing comparison and production deployment: NOT_RUN. Running test release remains a06c65e6. This feature adds no migration, corpus/index rebuild, production data operation or source-review count. Formal reviewed952/full1242 remaining290 is unchanged; the private follow-up source batch is not yet published.

## Initial cloud compile correction

Run47514098734 failed before runtime because restoring native stream regressions also duplicated an existing finalAnswerEvents test helper. The duplicate was removed and the existing helper reused. The exact failed head/artifact receipt is retained under evidence/. No behavior assertion was relaxed; runtime remains NOT_RUN pending the corrected head.

## Actual Linux behavior result and lint correction

On head9e0da1b5, run47514519159 reproduced all three frozen-baseline defects and passed targeted candidate race x3, including retained native truncation, actual completion persistence and shared-owner fallback (192 pass events including subtests/repetitions, zero failure/skip). Named roots and artifact15930033148 SHA256 were verified; see evidence/quick-answer-usage-linux-race-success.json. Complete CI still rejected two121-column test expressions under lll (expanded tabs). Those expressions were wrapped without changing assertions; failure details are retained. The corrected head requires fresh applicable CI before merge. No live-provider, deployment, physical cost or production PASS is claimed.
