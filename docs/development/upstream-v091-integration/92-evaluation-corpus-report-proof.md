# A/B reports verify retained corpus-input identity

Accepted report source `6395d5d8` verifies dataset/model configuration and standard
question inputs, but does not compare the corpus invocation's retained input.
Consequently mismatched or missing corpus-input evidence can still produce a
report. This is an export-validation gap, not a measured business recall result.

The backend already records `corpus_sha256 = SHA256(JSON(passages))` on its index
`-1` receipt in EvaluationService; no new index or evaluation engine is needed.
The candidate requires a well-formed retained SHA256 on each run and agreement
between them, and includes that input fingerprint in the report. Missing or
different evidence aborts export without replaying a task or fabricating metrics.
Generated knowledge IDs remain outcomes and can differ normally between runs.

## Native contract verification

Fixtures now use the real backend's corpus-receipt shape. The same 31 actual
frontend utility/component tests on accepted code yield 29 PASS and two actual
FAIL: differing retained corpus input and missing/malformed corpus hashes.
After the fix, all 31 PASS with zero skips/failures. TypeScript and Vite build
PASS. See [local before/after receipt](evidence/evaluation-corpus-report-local.json).

Existing page bounds, 16 MiB aggregate UTF-8 budget, unknown-outcome refusal,
standard-evidence comparison, scope/role epoch and current-workspace download
checks remain. Public APIs, permissions, database schemas, task controls and
model factories are unchanged; no provider calls or test-server operations.

The fingerprint proves agreement of recorded indexing inputs. It does not by
itself prove index completeness, identical preprocessing, citation correctness,
answer quality or live business performance. Full business A/B, test deployment
and production remain NOT_RUN. Final-head cloud CI is PENDING until observed.


Acceptance: #415 merged `b341ae400107051f4fbbbe029059f2a9cc033e68`, exact head `928796d3dc02901526e39ad0fb628518ab3d7ac6`, final 8 SUCCESS/3 SKIP. See `evidence/pr-415-acceptance.json`; deployment and real business acceptance remain NOT_RUN.
