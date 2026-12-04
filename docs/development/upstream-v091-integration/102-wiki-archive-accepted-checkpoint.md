# Wiki failure-retention acceptance and pinned material

Frozen functional main: `04e75eb497dac29cbe358147bccc3555c5b5ee49`. #423 documentation merged at
`9e9985f9df9d859e88e93622c28b8e1cf64ad7c9`; #424 Wiki fix merged at the functional
pin above. Final-head receipts are `evidence/pr-423-acceptance.json` and
`evidence/pr-424-acceptance.json`. No review or check bypass was used.

| Item | Source | Cloud CI / material | Test deployment | Real business | Production |
| --- | --- | --- | --- | --- | --- |
| #424 terminal Wiki failure retention | MERGED | 14 SUCCESS /3 SKIP; native before/after and SQL/race PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| #423 full source/history/gallery checkpoint | MERGED | 5 SUCCESS /3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| Pinned04e75eb4 common APP/Worker/frontend/regression material | built | all3 downloaded, independent checks PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| Complete DocReader/MCP container bundle and unified deployment | NOT_RUN | NOT_RUN | NOT_RUN | NOT_RUN | NOT_RUN |

Ordinary terminal archive errors now retain pending work and its finalizing slot.
Source-generation lookup, attempt, original payload and accumulated failure count
are retained; ingest settlement follows durable archiving, retract never drains
an ingest slot, and within-budget retries retain the existing release mechanism.
No new claim framework, page write, queue clearing, model call or source grant.
Administrator terminal-retry UI, delegation, pause/cancel and atomic
archive/settlement/delete remain separate work; #4732 remains PARTIAL.

Same native tests on unchanged839d2683 reproduce three behavior assertion failures
(ordinary ingest, retract and missing archive), with three passing controls for
normal retry, source denial and personal first-add retention. Candidate7 root
groups each pass3 race repetitions: **21 root passes, zero skips**. Existing
SQLite, required isolated PostgreSQL/ParadeDB progress, whole-document claiming,
queue and API contracts also pass. Exact tested-source/artifact hashes and step
results: `evidence/wiki-archive-native-before-after.json`. The local interface-name
compile failure was corrected and retained; local native behavior remains BLOCKED
by the pre-existing Windows-rstrtmgr linker dependency, not counted as a PASS.

The first full App run failed the unrelated, unchanged
`TestConsumerProbeDoesNotBorrowAnUnrelatedControllerDeadline`. Retain that FAIL.
The unchanged test passed30 local race repetitions; one full failed-job retry
passed, including Docker/startup smoke. Assertions and timeouts were unchanged.
**Root cause is unconfirmed**, and no underlying probe fix is claimed. Its first
failure, log hashes and retry result are retained in the native proof.

The1,242-commit inventory was regenerated at the frozen source. Four existing
Wiki/OCR/image-rewrite/task-management reviews were actually revalidated against
the entire changed failure-settlement hunk and source/attempt/finalization paths.
This adds zero new audit counts: **132 REVIEWED /0 STALE; original853 queue724
pending**. Other unregistered gallery investigations do not increase coverage.

Cloud material run [47142967573](https://github.com/suoak/WeKnora/actions/runs/47142967573)
completed SUCCESS. Verify all three downloaded manifests, actual ELF Go1.26.7 /
AnyDoc/full CommitID and unmodified VCS, native source-input hashes, frontend
04e75eb and history/confidence/corpus markers. The actual native binary also
contains the terminal-archive guard. Proof:
`evidence/release-04e75eb4-artifact-verification.json`. Previously verified839d2683
material is separately recorded and excludes #424;57054ead material is unchanged.
These common-role binaries/archives are not a complete DocReader/MCP container
bundle or evidence of a deployed application.

No test-server build, new database/container, service switch, MySQL/data/backup/
volume/cleanup or real provider operation was performed. Existing server
restrictions remain. Resource admission, full service packaging, deployed webpage,
Codex/Go Personal MCP, actual source/fidelity/permission and targeted retrieval/
prompt-cost A/B remain NOT_RUN. Independent Harness stays waived. Generated
questions, native tests and private corpus windows are not real business quality
or measured model-cost improvement. Independent question-model integration is
separate ongoing work and is not contained in this frozen build.
