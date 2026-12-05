# Uniform test release and real client acceptance

This is actual test-environment evidence for `1b811524eeef3e64ad88b3c236e62fed53b3113a`, not a production release or a business-quality improvement claim. The source/source-review checkpoint is independently tracked in [batch155](155-module-batch-source-review.md). Source, CI, deployment, client acceptance and production states must remain separate.

## Deployed source and migration

The existing single eight-container environment now uses the same source revision for APP, Worker, Frontend and DocReader. APP and Worker share image `sha256:adc2c08f3bae706e6bf6f89750a90e31021884648dee0e1288c30bd88c51adf2`; Frontend uses `sha256:a0cdf4670f5f68a060ca671fce88735a52171dd68b74227acbd689eb7b82bd73`; DocReader uses `sha256:cfb83ac158ffe1da4c4ead3caf9f0b97988dfea31be9502074a7981619b23526`.

Cloud [native validation](https://github.com/suoak/WeKnora/actions/runs/47426711418), [APP/Frontend images](https://github.com/suoak/WeKnora/actions/runs/47426725827) and [DocReader image](https://github.com/suoak/WeKnora/actions/runs/47426740730) succeeded. Archive, config, layer, executable/frontend payload, DocReader source/generated-code derivation and 459 migration file identities were independently checked before deployment. This reused built artifacts; no test-host image build or extra database/container was introduced.

Actual PostgreSQL reports schema **3061, dirty=false**, both content-clock tables, three clock triggers and five OAuth timestamp-with-time-zone columns. The APP alone ran migration; Worker migration and automatic dirty recovery were disabled. Historical OAuth timestamps were not asserted to have a known originating timezone.

Before migration, a 2,034,174-byte custom-format application database backup was retained with SHA256 `faf9c03fa282826a34d33ab9ce1b7ac0c29849307e7737334767027ed2f71d36`; archive listing passed. Actual restoration is **NOT_RUN**. Old rollback images/configuration remain retained. Rollback does not automatically run down migrations, force a dirty version or restore a database; schema compatibility must be checked first.

## Actual acceptance and its limits

| Item | Result | Scope |
|---|---|---|
| APP, Worker, DocReader health | PASS | Actual new containers; frontend has no Docker healthcheck, so HTTP/browser checks are used |
| Frontend and authenticated evaluation APIs | PASS | Real Orca browser reload, auth, dataset listing and run listing |
| Public dataset UI import/export/version roundtrip | PASS | 300 draft questions, 240 passages, one canonical version; duplicate import did not create another version |
| Dataset PostgreSQL retention | PASS | Read-only metadata query independently confirms one exact version with 300/240 counts; no payload or business data read |
| Personal MCP protocol | PASS | Real HTTP initialize/notification/list-tools, all 14 existing tools retained |
| Actual Codex client | PASS | One bounded actual Codex CLI invocation completed `list_knowledge_bases`; no claim of business retrieval quality |
| Actual DocReader Read RPC | PASS | Small XLSX fixture in row-aware, auto and legacy modes retained dates, leading zero, percentage display, technical punctuation and valid source ranges |
| Business original Office fidelity | NOT_RUN | Parser fixture is not a customer-document acceptance result |
| New-source business A/B and full 300-question business evaluation | NOT_RUN | Public repository drafts are not real NTOS/software/test questions |
| Model cost improvement | NOT_RUN | No enterprise backend model calls were requested by these probes; Codex invocation is not a billing measurement |
| Wiki strict-review live role/source matrix | NOT_RUN | Cloud regressions and deployed source do not replace live authority acceptance |
| Production deployment | NOT_RUN | This record deploys only the test environment |
| Independent Harness client | WAIVED | Explicit user authorization; HTTP probes are not represented as that client |

The initial dataset version is `320ef260b72b810bebfc3bdb56c99652470fc4d64389256281a0f5a631d12ba3`. All 300 questions remain unreviewed. No evaluation run was created. Browser export triggered two downloads and canonical exported-stream re-import passed; actual OS-saved download bytes are **NOT_RUN**.

The earlier limited ParadeDB component A/B used nine source-derived questions and 155 authorized passages, with identical baseline/candidate rankings and zero model calls. It showed no metric improvement and is not a new-1b run, a full RAG evaluation, a citation/permission evaluation or the completed business benchmark.

## Resources and operational safety

The latest bounded read-only observation in the linked receipt found eight containers, MySQL 3306 listening, no recovery-reference/force-recovery command flags, about 20.4 GiB available memory and 450 GiB available data disk. IO PSI full avg10/60/300 was 3.36/2.20/1.66; two interval I/O-wait samples were 0.11% and 2.58%. Existing stage/start resource admission returned no blockers. This is a sampled observation, not a guarantee that pressure cannot recur.

Image import previously raised I/O pressure, so later archive feeds were serial, bounded and paused on pressure; no later action treated a completed image load as incomplete merely because its post-load admission gate failed. All three images were independently verified before switching the single environment. No additional reboot, MySQL operation, business-data deletion, volume cleanup, queue clearing or bulk reindex was performed by these deployment/acceptance steps.

## Next release boundary

The deployed `1b811524` includes #491-#495, including UTC OAuth persistence, no-answer metrics, Wiki retained-review metadata and image embedding-input preflight. [#497](https://github.com/suoak/WeKnora/pull/497) is merged into later main but **not deployed here**. [#499](https://github.com/suoak/WeKnora/pull/499) and [#501](https://github.com/suoak/WeKnora/pull/501) have since merged with their final applicable CI passing, but are **not deployed here**. Current source and CI status is maintained separately in the progress tracker. Do not attribute those behaviors to this test release.

Next: finish exact-head CI for #499; run bounded authorized business and original-file acceptance; choose a frozen uniform candidate and use the existing production release process for independently accepted changes. Neither the unfinished full audit nor the full 300-question benchmark is a blanket blocker for unrelated validated fixes. Permission/security and retrieval/parser-specific acceptance still apply.

Machine-readable, sanitized evidence: [runtime receipt](evidence/1b811524-unified-test-runtime.json). Private full receipts and secrets remain outside version control; public hashes bind the original evidence without publishing credentials or business text.
