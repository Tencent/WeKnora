# Evaluation corpus isolation

Source baseline: `70be2902ea8c52bdbe30c5860623b38a443ec20b`. This fixes an enterprise evaluation prerequisite discovered while exercising the existing evaluation center; it is not a new upstream review count.

The evaluator previously created an ordinary workspace document KB. Its creator identity and temporary-list filtering do not prevent same-workspace readers from accessing known document IDs, raw search candidates or retained failed-run corpora. Only public repository fixtures have been imported through the test center. No private business corpus has been submitted through this API, and the three-question smoke failed before corpus creation. This is a source-confirmed boundary defect, not evidence of a production disclosure.

The candidate reserves KB type `evaluation`, independently of `is_temporary`. Only a server-created exact tenant/KB context scope grants internal evaluation reads. The scope survives background context cloning and cannot follow an execution-tenant switch. New corpora are marked at creation; retained historical corpora are recognized by their exact tenant/run association and permanently adopted under the existing run lease on resume. KB creation, copy and stale updates cannot remove or forge the reserved marker. No new task framework, user impersonation, data deletion or database migration is introduced.

Application metadata guards cover ordinary GORM reads and known-ID checks. PG/ParadeDB lexical and vector SQL and SQLite FTS/KNN filter candidates before LIMIT. Composites resolve an allowed corpus scope against the application DB before dispatching to independently connected or remote stores, including bound-store and narrowed routing views. Empty allowed scopes fail closed. The application requires migrated evaluation metadata at startup, independently of optional Feishu tables; existing Feishu owner checks remain separate.

Evaluation APIs require live active workspace Admin/Owner membership even when general RBAC enforcement is in log-only mode. Configured cross-workspace superusers and existing evaluation-capable tenant keys retain their authorization paths. Dataset evidence already persists as `standard_evidence`; it has not been rebuilt here. Passage-level original source/version/locator projection and citation/permission quality metrics remain separate incomplete work.

## Validation and limits

- Local Windows native SQLite targeted cases: three repetitions, 60 test-pass events, zero failures. Three PostgreSQL branches were explicitly skipped because no local DSN was configured. Actual SQLite keyword/vector TopK tests passed; this is not business retrieval A/B.
- Changed-source lint: final check **PASS, 0 issues**. Earlier compile/style failures were corrected and their private logs retained.
- New cloud workflow copies the identical ordinary-read and native-PG contracts onto frozen baseline70be, requires actual assertion failures, then runs candidate privacy, retained-run, permission and retrieval tests under race detection with isolated PostgreSQL/ParadeDB. Cloud results: **NOT_RUN** at commit preparation.
- Remote dispatch, repository downgrade and live-role cases are included in the candidate source; runtime results beyond the local scope above remain **NOT_RUN** until CI executes them.
- No model/provider calls, test-server builds, extra test-server containers or MySQL operations were performed for this change. No production deployment is claimed.

Remote allow-set resolution has a bounded 10,000-KB/document scope and rejects over-limit searches rather than truncating them. Document-only queries resolve only their owning KBs. Unscoped remote searches over more than 10,000 KBs require a narrower scope. Historical pre-persistence corpora without a run association are not guessed from a KB name; any such data needs explicit provenance-led inspection. The legacy evaluator's existing cleanup behavior remains unchanged; retained center runs keep their existing results and no-replay rules.

The test environment remains `1b811524`. The separate70be APP/Frontend, native-material and DocReader cloud builds succeeded, but artifact integrity and deployment are **NOT_RUN**. New private-business evaluation and related production acceptance remain blocked until this isolation candidate passes its applicable checks and live acceptance. Independent fixtures, generated questions, CI and formulas do not establish real business knowledge-quality or cost improvement.
