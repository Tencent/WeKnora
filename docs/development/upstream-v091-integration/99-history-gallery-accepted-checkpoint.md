# Accepted evaluation history and gallery lifecycle

Frozen functional main: `839d26839ae0e451ede1dda6e5ed7933bc307f2a`. Exact heads/checks/merges are retained in
`evidence/pr-421-acceptance.json` and `evidence/pr-422-acceptance.json`.

| Capability | Source | Cloud CI | Test deployment | Real business | Production |
| --- | --- | --- | --- | --- | --- |
| #421 durable evaluation history and cross-page A/B | MERGED | PASS, 23 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #422 scoped gallery fetch cancellation | MERGED | PASS; exact-head receipt retained | NOT_RUN | NOT_RUN | NOT_RUN |

Evaluation history reuses the existing engine, run store and receipts. Immutable
tenant-owned cursor anchors avoid shifting old pages when new tasks arrive; old
Go interface implementations remain compatible. Current-page memory is bounded
to100 rows plus two selected A/B snapshots. Existing expired-owner recovery stays
in List; history does not start/resume/replay paid work. Native isolated SQLite,
PostgreSQL and current/legacy HTTP contracts each pass three race repetitions;
36 actual controller/report/comparison tests and type checking pass. First local
fixture failure and first Less timeout remain recorded separately; the corrected
fixture and identical serial build pass. The optional interrupted local service
vet is not counted as PASS; mandatory cloud App checks passed. See the complete
source/artifact proof in `evidence/evaluation-history-native-acceptance.json`.

Gallery cancellation adapts upstream #4588 to existing manual pages. The same
nine tests on unchanged `76090938` have seven assertion failures/two controls;
all nine pass with the candidate, alongside seven protected-proxy controls.
Cloud Node24 logs and exact source/artifact hashes are retained in
`evidence/gallery-lifecycle-native-before-after.json`. Local type/build pass.
The initial upstream suite's infinite-scroll missing-method failures are not
product defect evidence. Backend fail-closed document policy and protected-file
proxy behavior remain intact. No source permissions or database migrations change.
These deferred-response tests are not deployed-gallery or business authorization
acceptance; source selection, source-page ordering and OCR editing remain separate.

The full1,242-commit inventory is regenerated against the frozen source above.
One existing evaluation review is revalidated from actual changed source/tests;
three new commit reviews cover #4588 and the combined #4942/#5032 OCR edit chain.
**132 REVIEWED, zero STALE; original853 queue has724 pending.** The latter chain
is ADAPT, implementation and behavior validation NOT_RUN; its two commits are
one feature with a final UI fix. This does not count tests or local PRs as source
reviews. Other partial gallery investigations do not increase completed coverage.

Verified57054ead native/Worker/frontend materials remain valid for their old pin
and exclude #421/#422. A release including these features requires corresponding
unified material and admitted deployment; the material workflow alone is not a
complete DocReader/MCP container release. Test-server builds, service changes,
containers, MySQL/data/backup/volume operations and live provider calls: zero in
this batch. Independent Harness remains waived.

Wiki delegation/lifecycle/manual content, additional evaluation modes and hard
financial budgets, source-authorized gallery/OCR, remaining P1 and source reviews,
actual corporate datasets, targeted retrieval/prompt-cost A/B and production
acceptance remain open. Mock/native checks do not prove measured knowledge
quality or cost improvement. Existing300 source-derived questions and private
pilot are not completed real-business evaluation.
