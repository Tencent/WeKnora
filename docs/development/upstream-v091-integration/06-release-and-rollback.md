# 发布与回滚

## 2026-12-07 production cohort

Frozen main source **019b117a7** is deployed across the existing production APP/Frontend/DocReader/MCP components after actual staging and production gates. Schema 3061 remains clean with no migration; current configurations, prior images and existing data are retained. Only release-owned pauses were resumed. Source review is complete at 1242/1242. Business-format and answer-quality limits remain explicit; see [current production state](184-production-release-state.md#2026-12-07-final-stable-cohort) and [actual evidence](evidence/production-019b117a7-acceptance.json). Earlier NOT_RUN statements below describe their historical checkpoints.

## Batch183 actual release checkpoint

Batch183 actual test release: frozen a6da18d9 (APP/Worker same verified image, Frontend and DocReader same full source) completed2026-12-06T05:06:48Z. Schema3061 clean; no migration delta vs5cb0ed1d. Rollback5cb images/configs retained; dirty recovery and rollback migrations disabled. Runtime IDs, image hashes, safe manifest hashes, zero-exit graceful stops and unchanged PG/Redis/entries are in evidence/a6da18d9-runtime-cohort.json. IO pressure blocked frontend preflight and post-DocReader load; no completed load replay, and no old service stopped until fresh admission plus two idle observations. Actual controlled acceptance passed; ordinary original-download access now works with supported X-API-Key and tenant headers after initial wrong-header401. Original attachment acceptance is PARTIAL (one real XLSX,28/28 text-cell values,27/28 row bindings), reviewed business quality A/B and production deployment remain NOT_RUN. #530/9462e10c stays outside this frozen test cohort. [Actual evidence](183-source-locator-release-checkpoint.md).


## Actual5cb0ed1d test deployment, 2026-12-06

APP/Worker/Frontend/DocReader unified on5cb0ed1d; schema3061 clean. Actual browser, existing viewer, Codex, draft MCP, parser RPC fixtures and retained evaluation/Wiki histories passed. One keyword-only uploaded file completed, fields/search/read passed and the test tenant physical-call ledger stayed0. Original source locator persistence FAILED in PostgreSQL/API/MCP;#527 fixes the dropped field handoff, with separate Markdown-format mapping still unresolved. Production, original business files, full identity regression, causal business A/B and real model-cost improvement remain NOT_RUN. [Evidence, intermittent-I/O pause and limits](179-candidate-deployment-and-database-upgrade-gap.md).


## Actual test deployment checkpoint, 2026-12-06

Test APP/Worker/Frontend/DocReader are unified onbde87019; schema3061 clean. Browser, Codex, viewer boundary, controlled parser RPCs, retained evaluation and manual Wiki API passed. Manual Wiki MCP FAILED despite KB authorization and remains an explicit provenance gap. Next frozen5cb0ed1d cloud artifacts are verified and bounded transfer is in progress, not deployed. Source inventory966/1242,276 pending. Controlled business A/B, full original-file/identity acceptance, real model cost and production remain NOT_RUN. [Evidence and limits](178-test-deployment-and-source-closure.md).


## Current running source13d6f019

The sole eight-container test environment now runs **13d6f01915d398b007589166619a4be2a2ae28a5**, including merged #515. APP/Worker/Frontend/DocReader sources are uniform; APP/Worker/DocReader healthy and actual served Frontend bytes match cloud artifacts. Schema3061 remains clean with no new migration. PostgreSQL/Redis/entry identities, configurations, business data and valid rollback images are retained. Actual browser, Codex MCP read, Viewer boundaries, completed/unknown evaluation retention, existing draft exclusion and bounded parser fixtures were revalidated on this cohort. DOCX/Markdown locators, OCR recognition, original business-file fidelity, real provider usage/billing and controlled business A/B remain incomplete. Production is NOT_RUN.

#517 exact head passed6 SUCCESS/4 SKIP and merged as0d66f8a7. Formal source audit remains952/1242 with290 pending, original853 pending0; this batch adds0 formal reviews. Resource refusals were obeyed, completed image loads not repeated, and switch executed only after fresh admission and two idle metadata samples. [Actual new-cohort evidence and remaining acceptance](170-uniform-test-deployment-and-acceptance.md#current-running-cohort13d6f019).

Earlier sections below are historical checkpoints.


## Current test cohort and retained rollback

The existing eight-container environment now runs verified cloud source **fc59286a71b99ac6b9abd9b43bf0c7463c8229ed**. APP/Worker/Frontend/DocReader are uniform; PostgreSQL/Redis/entries retain their identities and schema3061 is clean. Prior effective a06 images/manifests, business data/configuration and valid rollback material remain retained. Rollback execution/database downgrade are NOT_RUN. There was no host build, MySQL operation, additional environment or database.

The next frozen cohort13d6f019 includes merged #515; all cloud builds and independent artifact/image verification passed. Only bounded archive staging has begun; do not mix its components into running fc592. Resample existing resource admission before added load and continue guarded serial operations. Production release is NOT_RUN and requires applicable quality/fidelity/security acceptance; full290 source reviews and the full300-question benchmark are not universal release gates. [Deployment and acceptance evidence](170-uniform-test-deployment-and-acceptance.md).

Older release sections below are historical; their NOT_RUN entries describe their checkpoint times.

## Frozen fc59286a cloud cohort - not deployed

The next uniform source is fc59286a71b99ac6b9abd9b43bf0c7463c8229ed on release/upstream-v091-fc59286a. Native/Frontend material run47514627515, APP/Frontend image run47514633972 and DocReader run47514640461 were accepted and observed QUEUED. Build completion, artifact digests, runtime/source equality and deployment are NOT_RUN. Do not relabel a06 images as the new source or dispatch duplicate unknown builds.

Current test remains a06c65e6; keep its effective images, manifests and all earlier valid rollback material. The observed resource guard has readmitted bounded work, but must pass again before upload/load/start and during operation. Continue serial heavyweight steps, exactly one8-container environment, no host builds/new databases and no MySQL/backup/volume operations. The frozen cohort is independent of pending #515, full290 source reviews and the complete300-question benchmark. Applicable feature acceptance is still required before production; the previous business pilot is not a causal quality A/B. [Current exact run receipts](evidence/release-fc59286a-cloud-queued.json).


## Batch167 source checkpoint

952 REVIEWED / full1242 pending290; original853 pending0. This batch adds13 first independent original-purpose reviews,23 original changed-path instances; all13 decisions are ALREADY_PRESENT for those original purposes. Existing939 records remain unchanged. Frozen source is f3b569df, final v0.9.1 is71c32af; primary files also match publication main7b265643, but this does not claim fresh review of all dependencies or existing records. Follow-up compaction/history/graph/table gaps remain explicitly queued. [Batch and limits](167-retrieval-model-source-review.md), [per-commit source evidence](evidence/batch167-source-coverage.json). Source-only; runtime/business/deployment PASS is not implied.


## Candidate a06c65e6 test deployment and bounded pilot

The sole eight-container test environment now runs APP/Worker/Frontend/DocReader from `a06c65e6252eef6d275f526ad15d887acdbf3e3b`; schema3061 remains clean. Actual served HTML/version asset bytes match cloud material. Real Codex MCP read acceptance, existing Viewer403/404 boundaries, retained completed/unknown results and three DocReader XLSX modes passed. [Acceptance and limitations](165-uniform-test-release-and-ab-limits.md).

Two actual BM25 pilot observations used the same9 source-derived questions, all155 authorized indexed document projections and equal model/config pins. Literal Top5 hit stayed9/9, while first-match MRR changed0.9444→0.8889 (one question rank1→2); no algorithm-quality or latency improvement is claimed. Shared retrieval-index statistics were not recorded, and successful runs clean temporary indexes, so this is not controlled quality attribution. Production release, complete300 real-business evaluation, answer/citation correctness and physical costs remain NOT_RUN. Formal source review counts stay939/full1242 pending303; three newly completed root source notes extend the private preparation to13 but add no public count.


## Batch161 source checkpoint

939 REVIEWED; full1242 pending303; original853 pending0. This batch adds50 first independent source reviews and2 recovered complete reviews, covering366 original changed-path instances. All52 decisions are ALREADY_PRESENT for their original purpose; later final-chain gaps remain explicitly recorded and are not treated as implemented. Existing887 records are unchanged. Per-row source is frozen70be/1be; inventory baseline221 is preserved. This is not a global current-main freshness claim. See [161-module-batch-source-review.md](161-module-batch-source-review.md) and [source evidence](evidence/batch161-source-coverage.json). Source-only: no new runtime/business/production PASS.


## Batch159 source checkpoint

887 REVIEWED; original853 0 PENDING; full1242 355 PENDING.36 independent source reviews=16 original unresolved+20 ancestral;1436 literal paths.

Source bindings remain221/4d. Publication context `70be2902ea8c52bdbe30c5860623b38a443ec20b` is not a source rebind.19-row session/title and13-row evaluation revalidation are independent appendices only; existing851 registry rows unchanged. See [159-module-batch-source-review.md](159-module-batch-source-review.md) and [evidence](evidence/batch159-source-coverage.json).

SOURCE_REVIEW_ONLY. Tests/deployment/business/private-corpus acceptance NOT_RUN by this writer.

## Batch155 source checkpoint

Frozen local `221065525c6b3f67de36816db59d1f97eaf30b7a`; upstream final `71c32af9273482e0dad013d0e3bea2f4d719516c`. Registry **851 REVIEWED / 0 STALE**; original853 **16 PENDING**; full1242 **391 PENDING**.

25 first-public originals =24 first independent reviews +1 recovered private review. Five existing primary bindings and two dependency-only records add0 reviews. See [155-module-batch-source-review.md](155-module-batch-source-review.md) and [source receipts](evidence/batch155-source-coverage.json).

SOURCE_REVIEW_ONLY. Root CI/deployment/Orca/Codex/MCP/3059/RPC evidence remains separately attributed; no business A/B or production completion is asserted by this documentation batch.

## Batch153 source checkpoint

Frozen local `b16513074f7569d29a4c69610c99b1e716589e41`; upstream final `71c32af9273482e0dad013d0e3bea2f4d719516c`. Registry **826 REVIEWED / 0 STALE**; original853 **41 PENDING**; full1242 **416 PENDING**.

12 first-public originals =11 first independent reviews +1 recovered completed private review.50 actual primary-map rebindings add0 original reviews. See [153-module-batch-source-review.md](153-module-batch-source-review.md) and [concentrated receipts](evidence/batch153-source-coverage.json).

SOURCE_REVIEW_ONLY. Runtime/business A/B/deployment outcomes are supplied by separate root evidence; this writer asserts no runtime PASS.

## Batch151 source checkpoint

Frozen local `1d141cbf95b57c13fe4da119a7311feccdaaa691`; upstream final `71c32af9273482e0dad013d0e3bea2f4d719516c`. Registry **814 REVIEWED / 0 STALE**; original853 cohort **53 PENDING**; full1242 **428 PENDING**.

13 first public originals =7 first independent reviews +6 recovered private reviews.92 existing records inspected:84 primary-map rebindings and8 primary-unchanged dependency inspections; all add0 original reviews. See [151-module-batch-source-review.md](151-module-batch-source-review.md) and [concentrated source receipts](evidence/batch151-source-coverage.json). SOURCE_REVIEW_ONLY; no runtime PASS or business A/B outcome is asserted by this archival batch. Root supplies separate runtime evidence.

## Batch147 source checkpoint

Frozen local source `736519fabaa59e60d5d334fdde93dc1e9214511a`; upstream final `71c32af9273482e0dad013d0e3bea2f4d719516c`. Registry: **801 REVIEWED / 0 STALE**; complete1242 inventory: **441 PENDING**; original853 UNRESOLVED cohort: **66 PENDING**.

This batch first publishes12 original commits:5 first independent whole-original reviews and7 prior-private revalidations/revisions. It also rebinds33 existing registry records to reviewed current source; rebinding and purpose reclassification add0 original reviews. See [the concentrated batch report](147-module-batch-source-review.md) and [source receipts](evidence/batch147-source-coverage.json).

**SOURCE_REVIEW_ONLY.** This writer runs no tests or services. Business A/B remains NOT_RUN. Root-managed release evidence supplies runtime/deployment status; this batch does not create runtime PASS claims. The production dfcc baseline remains unchanged as reported by root.

## Batch143 source checkpoint

冻结 main `fe24226125f0ed7d6465ca1596f18a5c45b96918`；上游最终 `71c32af9273482e0dad013d0e3bea2f4d719516c`。789 REVIEWED/0 STALE；原853队列剩78，完整1242清单剩453 PENDING。首次公开新增53＝31全新独立审查＋22旧私有恢复；72旧行精确源码重验证、#485将89e3273d改ALREADY_PRESENT均新增0。来源审查冻结e4c，所有新增绑定在fe242仍相同。见 [集中模块报告](143-module-batch-source-review.md) 和 [逐提交收据](evidence/batch143-source-coverage.json)。

保留CallTool尝试后未知结果不自动重放、PG显式错误向量拒绝、Personal/sourceproof/checkpoint/SID/MCP只读权限、row-aware/OfficeIRM/Wiki和physical-ledger。单条keyword-only Index有空embedding参数契约缺口，当前未发现生产调用入口；当前MVP使用的BatchIndex不受该缺口影响，修复未包含。未合入#488不属于本批。

源码闭环不等于运行或部署：真实业务A/B、生产NOT_RUN；部署仍为b797；e4c构建产物PASS由root既有产物验核确认，但该候选部署尚未完成。本批未执行产品测试、模型、数据库或服务器动作。下文历史检查点保留原冻结时间和数量。

## Batch 141 source checkpoint

Frozen `7c8dc65739155da3654f81fd0860251374dc7a45`: registry736 REVIEWED/0 STALE, original131 remaining, full506 PENDING. Adds49 original reviews; #4095 remains pending. Source rebinding and #478/#480 purpose adoption add0 rows. See [module evidence](141-next-module-source-review.md) and [exact receipts](evidence/batch141-source-coverage.json). Actual deployed/tested packet remains b797; no new business AB or production completion.


## b797 测试环境统一部署与首次真实客户端验收（2026-12-04）

已在唯一既有测试环境部署 `b7970c514ed3a7bc6d0ad32e7310a56c9346089c` 同源 APP、worker2、Frontend、DocReader；8 个 Compose 服务，无测试机镜像构建。三个应用健康检查通过，四个替换容器均实际限制 swap；PostgreSQL、Redis、入口原实例及业务 MySQL 保持。完整镜像来源、运行状态和限制见 [实际验收证据](evidence/b797-test-rollout.json)。

真实 Orca 页面打开企业评测中心，现有管理员会话、数据集元数据和任务历史 API 返回 200。实际 Codex CLI 成功调用一次 Personal MCP `list_knowledge_bases`；Go MCP 初始化和 14 工具列表通过。数据库实际迁移为 3059、dirty=false，审计 actor 宽度为64。既有隔离 PostgreSQL 数据库中的完整干扰语料契约3个根测试、13个测试实例通过，无跳过、无残留测试表、无模型调用。这些结果不等于真实业务召回或完整评测通过。

切换出现过入口502：Nginx 静态解析缓存旧服务地址；验证原配置并平滑 reload 后真实网页恢复。入口容器及配置未更换。原生契约首次因缺少 SQLite 迁移输入失败，保留失败证据；补齐同源输入后执行相同测试通过。不得将这两次失败抹去或称为初次全通过。

生产部署、真实业务 A/B、原始业务 Office 文档保真、完整300题业务评测：**NOT_RUN**。新 SID/OA 登录链路：**NOT_RUN**，本次复用了既有验收会话。私有真实题集导入仍被已确认日志/追踪缺口及 BM25 入库 Embedding 范围问题阻塞；#481: 24 applicable checks PASS; merged into main `0ae991651276bb0cc14ee706e7c6cee84646d41d`; NOT_DEPLOYED in frozen b797. #480 SDK 修复也未进入本冻结版本。独立 Harness 已按用户授权跳过。

本发布证据新增语义复核计数0；公共注册表687、原853队列余180、完整1242语义余555仍按冻结源码统计。下一批26项源码证据已准备，尚未合入公共矩阵，不能预减队列。main 后续改动另行重验证。

## Ninth module source checkpoint

[Batch140](140-next-module-source-review.md):47 original unresolved whole-source reviews; registry687 REVIEWED/0 STALE atb7970c51, original853 queue180 remaining. Full1242 semantic PENDING555 includes ancestry not yet source-reviewed. Accepted476 and queued478 have separate actual evidence. Test-host authorized normal reboot restored MySQL+8existing containers and enabled enforced swap; currentresourceadmission passes. One environment only. b797 cloud packet/transfer verification precedes deployment; new-version business A/B and production NOT_RUN.

## Eighth module source checkpoint

[Batch139](139-next-module-source-review.md):86 original unresolved reviews; registry640 REVIEWED/0 STALE at frozen8a573ed6 after explicit source-delta revalidation, original853 queue227 remaining. Concurrent source deltas and final-tree metadata add0 reviews. Accepted470/471/475 have actual CI/database evidence;476 remains final-head gated. Latest8a573ed6 uniform cloud artifacts are requested; test deployment, real business A/B and production NOT_RUN. Existing test containers only; no automatic reboot or MySQL/recovery operation.

## Seventh module source checkpoint

[Batch138](138-next-module-source-review.md):69 genuine original unresolved whole-source reviews; registry554 REVIEWED/0 STALE, original853 queue313 remaining. Six pending originals excluded; no ancestry-only additions or repeated adoption counts. Earlier sections retain their own snapshots.

Accepted472 source coverage and documentation-only CI fast path have real gate evidence. Candidates470 audit provenance and471 FAQ content preservation remain final-head CI gated; actual PostgreSQL/SQLite evidence does not imply deployment. Existing environment unchanged, no reboot before19:00 Asia/Shanghai, MySQL/recovery/data preserved. New-version business A/B and production NOT_RUN; Harness waived.

## Sixth module source checkpoint

[Batch137](137-next-module-source-review.md) adds50 original unresolved whole-source reviews; registry485 REVIEWED/0 STALE, original853 queue382 remaining. No ancestry-only additions;14 source-delta revalidations/implementation adoptions add0. Earlier counters below retain their own snapshots.

Accepted463/464/466/468 have applicable CI and behavior evidence; no test or production deployment implied. Frozen2a378c66 material and existing-runtime targeted validation retained. Existing login rendering verified with Orca; authenticated/new-version clients and business A/B/production NOT_RUN. One existing environment, unchanged MySQL/recovery, no reboot before19:00 Asia/Shanghai; Harness waived.

## Fifth module source checkpoint

[Batch136](136-next-module-source-review.md):50 new whole-source reviews,39 original unresolved+11 ancestry. Registry435 REVIEWED/0 STALE; original853 queue432 remaining. History reviews and12 source-delta revalidations do not reduce that queue. Earlier checkpoints below retain their original revisions/counters.

Accepted463 and candidates464/466 are distinct from deployment acceptance. Frozen2a378c66 material verified; existing-runtime metric53/dataset4/ParadeDB2/DocReader17 targeted tests PASS. No new container/database, service switch, reboot or MySQL change. New-version business A/B/clients/production NOT_RUN; reboot floor19:00 Asia/Shanghai and waived Harness retained.

## Current fourth-module checkpoint 2d7db803

[Batch135](135-next-module-source-review.md) adds52 whole-commit source reviews. Registry385 REVIEWED/0 STALE; original853 queue471 remaining. Sixty-four actual shared-source delta revalidations add0. Accepted453/458/460/461 have native before/after and exact-head CI receipts; Rerank defaults462 is subsequently accepted at mainc0125113 (20 SUCCESS3SKIP/native69PASS); task-view lifecycle463 remains a candidate. The reused model/task/evaluation framework is retained.

Actual production keyword pilot:13 serial authorized-KB queries allCOMPLETE;12 answerable source-derived cases give known-doc hit11/12, known-chunk hit8/12, RPC median7.386s. It is not A/B, original-file fidelity, global no-answer/denial coverage, owner-reviewed gold or a complete300-business-question evaluation. Business content stays private. Frozen2a378c66 cloud builds and native-source verification PASS; image payload verification is NOT_RUN and the source excludes461/462/463; server keeps existing mixed-source containers. No boot/service change or reboot; user maintenance window begins19:00 Asia/Shanghai. Uniform deployment, new-version real clients, business A/B and production remain NOT_RUN; Harness is waived.

The following sections are historical checkpoints at their stated revisions.

## Current third-module checkpoint 6ede01ad

[Batch134](134-next-module-source-review.md) adds59 actual whole-commit reviews; registry333 REVIEWED/0 STALE, original853 queue523 remaining. Cumulative179 new reviews across three module batches. Three actual main-delta revalidations add zero. ADAPT/MERGE decisions enter independent development queues and are not counted as shipped capabilities.

PR457 is accepted with optional Personal MCP record metadata and18 total native race passes; immutable source version/original-file fidelity are not implied. PR453 citation fidelity is accepted at main eb4fa9d7a455700faaa992ee4b625658e5886cd1 (13 SUCCESS/3 SKIP). PR458 attempt-slot fencing remains a candidate until final-head gates and merge complete. Frozen2616e6a5 cloud native/image material is independently verified and excludes those later changes. Existing test services are mixed-source, not a uniform deployment. User permits reboot only after19:00 Asia/Shanghai; existing containers remain in use. No MySQL/recovery operations, server image builds or service switch. Test deployment, new-version client validation, real business A/B and production remain NOT_RUN. Harness is waived.

The following sections are historical checkpoints at their stated revisions.

## Current second module batch at2616e6a5

[Batch133](133-next-module-source-review.md) adds60 source reviews across models/data sources/Wiki: cumulative274 reviewed, original853 queue582 pending, full inventory968 semantic pending and zero stale. Two source-delta revalidations add zero; the prior batch132 adds60, so the two batches contribute120 actual new reviews. Implementations, CI, test deployment, real business acceptance and production remain distinct states.

Accepted451 ordinary OCR truncation has13 successful/3 skipped exact-head checks. Candidate453 source indexing/math citation remains subject to applicable CI, with duplicate manual runs explicitly cancelled in favor of late automatic PR/main-compatibility runs. Real existing-container PostgreSQL/ParadeDB eligibility and parent-slot/source contracts pass using fixed9639 binaries; live business A/B is NOT_RUN. Ten authorized business source windows and all pilot quotes revalidate;13 questions/65 passages pass the existing application JSONL parser/versioner offline, while API import, full corpus/permission cases/full300 and A/B remain NOT_RUN. Stable2616 cloud release materials are requested; they are not deployed. New-container swap-limit admission remains BLOCKED; bounded existing-environment validation has resumed and post-run resources remain low.

The following sections are historical checkpoints at their stated source revisions.

## Current module-batch checkpoint159d00a7

[Batch132](132-batch-retrieval-and-model-source-review.md) adds60 actual final-chain source reviews; original853 queue now642 remaining. The full inventory is214 REVIEWED/0 STALE/1028 PENDING; five source-delta revalidations add zero counts. Accepted446/448/449/450 include OCR validation, manifest repair, alternate spreadsheet bounds and canonical citation spans, with exact-head CI and retained failed-baseline evidence. Ordinary OCR truncation is now accepted as #451 at2616e6a5 (13 SUCCESS/3 SKIP); its native same-contract model120 and worker198 race PASS retain zero skips. The214-review inventory remains explicitly frozen at159d00a7; implementing/revalidating451 adds zero audit count.

Test host resource pressure is now low across sustained PSI windows, MySQL primary is healthy and the recovery-related copy is paused. Existing bounded environment reuse has resumed: immutable9639 Linux metrics53 totalPASS and actual PostgreSQL dataset persistence/version/tenant isolation/concurrent import4 totalPASS. The first service-binary attempt failed before tests due missing Jieba dictionaries; the corrected attempt uses the exact pinned module assets and the same binary/tests. One disposable test DB was reused, its random test schemas cleaned themselves, no business/model calls or service switch occurred. New-container swap-limit admission remains BLOCKED; uniform deployment, real business A/B/web/Codex/GoMCP and production are NOT_RUN. CI and synthetic/unit/fixture checks are not business acceptance.

The following sections are historical snapshots at their stated revisions.

## Current accepted checkpoint39468b10

#438-#444 are MERGED with applicable exact-head CI successful. Evaluation cancel settlement and readable item analysis, bounded PDF streaming and mixed-image source identity are accepted code. Audit154REVIEWED/0STALE; original queue702 pending; revalidations add zero counts. Stable9639 native and allthree runtime image materials are independently verified and exclude443/444. Actual existing IO-pressure guard blocks deployment; test/live business/production remain NOT_RUN, not CI PASS. [Full five-layer status, exact commits, test failures/skips, source evidence and remaining work](126-accepted-parser-evaluation-and-release-checkpoint.md).

Four additional spreadsheet final-chain reviews retain two better local implementations and identify two bounded adaptation gaps; no new edge-test PASS is claimed. [Exact source, tests, decisions and dependencies](128-spreadsheet-final-chain-review.md).

The sections below are historical snapshots at their stated source revisions.

## No deployment; preserve source identity

Accepted main53b950ea is newer than verified2d7c67e8 runtime archives. Existing earlier materials remain valid at their recorded source and exclude435/438/439/441 and current440/442. No relabeling, mixed-source deployment or test-host load. Last bounded historical observation20:17UTC did not prove recovery completion or grant admission. Freeze/build one candidate only after applicable CI; genuine deployment/business/production remain NOT_RUN. Full commits, five delivery layers, evidence, remaining work and server boundary: [123](123-memory-and-evaluation-development-checkpoint.md).

## Fixed2d7 source material and newer0179 code

Functional0179 includes accepted432–435; the matching fixed-source build batch
is earlier2d7 and excludes435. Native material47187845872 and image workflows
47187854153/47187861764 SUCCESS. Downloaded native material independently passes
actual payload/source/VCS/native/UI checks; allthree actual image archives also pass their
independent layer/runtime proof (structured65PASS2explicit SKIP). Keep older verified5e artifacts; never relabel2d7
as0179 or deploy mixed sources. Named release ref is pinned2d7; initial rejected
SHA-only dispatch and auxiliary dockerbuild-download error are retained.
No server/container/service/data/MySQL/recovery/backup cleanup operations. Resource
admission, real source/security/business A/B, deployment and production NOT_RUN.
Independent Harness remains waived; [116](116-confluence-and-feishu-accepted-checkpoint.md).

## New source and artifact admission boundary

Accepted functional source3afc contains #432/#434; #433/#435 remain candidates.
Verified5e809bc2 native material and allthree APP/Worker-common, Frontend and
DocReader images remain traceable preparation/rollback artifacts but exclude
these and #428/#429. CI image builds are not a deployed unified revision.
Build/freeze the later accepted source uniformly before any admitted deployment.
Prior resource observation did not prove MySQL recovery completion; no test-server
build, new DB/container, service switch, bulk evaluation, data/backup/volume or
recovery operation is performed. No blanket reparse/index rebuild; targeted lost
image/cursor inspection remains separately scoped. Real web/Codex/Go MCP,
source/security, targeted business retrieval/prompt-cost A/B, test deployment and
production NOT_RUN. Independent Harness remains waived. See [113](113-evaluation-and-parser-checkpoint.md).

## Independently verified5e809bc2 images; newer parser source79daa1db

Native material47165876285 and image runs47167136076/47167144524 completed.
All3 native/frontend/regression artifacts and all3 APP/Worker-common, Frontend,
DocReader image payloads are downloaded and independently verified against
source/checksums/config/layer/payload metadata. Preserve their distinct Go1.26.7
native and Go1.26.8 container provenance. The images include #426/#427 and exclude
newer #428/#429; do not describe them as containing79daa1db parser fixes.

One unprivileged read-only sample still sees a recovery-related copy process;
recovery completion and sustained resource admission are not proven. No SQL,
Docker/service switch, build, data/backup/volume or recovery mutation occurred.
Test/live/production deployment remain NOT_RUN; no rollback material was removed.
See [108](108-json-csv-accepted-and-service-material.md) for exact evidence/skips.

## Accepted question model 444e30fd; deployment NOT_RUN

#426 source/CI acceptance does not deploy a model binding. Verified04e75eb4
APP/Worker-native/frontend material predates #426/#427 and excludes candidate #428.
Freeze a new accepted source for matching APP/Worker/frontend and the remaining
DocReader/MCP packaging; native material alone is not the full container bundle.
Question/retrieval/cost A/B and JSON fidelity acceptance remain applicable.
No test-server build, DB/container/service switch, recovery/data/backup/volume or
rollback-image operation was performed. Test and production remain NOT_RUN;
Harness remains waived. See [106](106-question-model-and-parser-source-checkpoint.md).

Cloud-only material run47165876285 has been dispatched for immutable source
5e809bc2 (includes #426/#427; excludes #428/#429). Build, download and independent
payload/version verification remain PENDING. It does not deploy services and does
not establish complete DocReader/MCP container packaging or server admission.

## 2026-12-03: accepted Feishu/model batch 358fd1cc

358fd1cc run47072787932 SUCCESS; all three downloaded manifest payloads, actual binary VCS/CommitID/native inputs and frontend source match. It includes #402/#403/#405/#406 but excludes #408. Scope remains common APP/Worker native binary/frontend/regression material, not a complete DocReader/MCP image bundle. Test/prod deployment and current production revision NOT_RUN; rollback resources untouched.

Full matrix at358fd1cc: 125 REVIEWED, 0 STALE, 1117 PENDING; original queue122 reviewed / **731 remain**. Four existing review revalidations add no completion. See [85](85-accepted-feishu-model-batch.md).

## 2026-12-03: accepted required-search source e7f7933e

35035f1c cloud material run47061832078 SUCCESS; all three downloaded manifests/payloads, actual binary revision/native inputs and frontend embedded revision PASS. It includes #402 but excludes #403/#405/#406 and is not a complete DocReader/MCP container bundle. Test and production deployment remain NOT_RUN; recovery/rollback resources untouched.

Current main f8a21ef5 is checked as documentation-only after functional pin e7f7933e. Matrix: 125 REVIEWED, 0 STALE, 1117 PENDING; original queue 122 reviewed / **731 remain**. Three new source reviews and three existing revalidations are distinct. See [82](82-accepted-search-and-source-checkpoint.md).

## 2026-12-03: accepted Rerank source 35035f1c

Main 35035f1c includes #402 (16 SUCCESS / 3 SKIPPED at final head). Cloud material build 47061832078 is pinned to this exact source and is still pending. Previously verified 7e2a artifacts exclude #402. Neither represents a complete matching DocReader/MCP deployment bundle; test and production deployment remain NOT_RUN. No test-host changes.

Matrix pin 35035f1c: 122 REVIEWED, 0 STALE, 1120 PENDING; original queue 119 reviewed / 734 remain. Seven shared-path revalidations add no new completions. Exact source, CI attempts and limitations: [80](80-accepted-rerank-native-checkpoint.md).

## 2026-12-03: accepted Wiki/evaluation source 7e2a919d

Functional source freeze `7e2a919d182b80bab2805cf5d063b714104eba27` includes merged #397/#398/#399/#400. Complete 1,242-row inventory regenerated; 12 existing source reviews actually revalidated, plus one new source-only #4689 ADAPT review. Pinned totals: 122 REVIEWED, 0 STALE, 1120 PENDING; original 853 queue: 119 reviewed / 734 remain.

Pinned run 47046753250 completed APP and frontend jobs at this exact source.
All three downloaded artifact manifests, actual APP binary/VCS, native input
hashes and embedded frontend revision are verified PASS. Scope is the common
native APP/Worker binary, frontend and regression executables; no complete
matching DocReader/MCP container bundle is claimed. No test/production service
switch or migration execution occurred. Latest resource observation still shows
recovery/copy activity and high I/O wait; recovery completion/stability are not
proven. Preserve data, backups and rollback images; no build/deploy load is added
to the server. Independent Harness remains waived. See [77](77-accepted-wiki-evaluation-checkpoint.md).

## 2026-12-03: accepted 27c0ab37 and independently tracked candidates

Accepted source `27c0ab378cc931e932f9ab27703d57dc625c6604`; #394/#395 merged with final-head CI PASS. Full inventory regenerated and three changed reviews actually revalidated: 121 REVIEWED, 0 STALE, 1121 PENDING at this freeze. Original queue: 118 reviewed, 735 remain. Later candidate source is excluded from this audit pin.

Pinned source a6ae1e14 run 47033257057 completed both APP and frontend jobs;
all three downloaded payload manifests, actual binary/VCS, native input hashes
and embedded frontend revision are verified PASS. This excludes #394 and later
changes, and is not a matching DocReader/MCP container bundle. No test/production
deployment or migration execution is claimed. Recovery processes and high I/O
pressure remain observed; admission is NOT_GRANTED. Preserve original data and
rollback artifacts. Independent Harness remains waived. See [74](74-cloud-material-and-resource-admission.md).

Frozen accepted build source is now a6ae1e14; cloud material run 47033257057 has
frontend SUCCESS and native-app RUNNING at this checkpoint. Earlier b4b7b52a
material is fully hash/source/binary/frontend verified, but does not contain all
newer fixes and is not claimed current. New-source final artifact verification,
matching DocReader/MCP bundle, resource admission, live 003056/003057 upgrade,
targeted business A/B and deployment remain NOT_RUN. #394 is excluded from this
build and needs real retrieval/prompt-cost A/B before deployment. No server or
MySQL operation occurred. Evidence and limitations: [70](70-accepted-model-and-release-checkpoint.md).

Source checkpoint d26a52a2 includes merged #383/003057 through #390. Exact CI
and build/startup smoke success do not authorize claiming production deployment.
No test-server build, new database, service switching or MySQL/data/backup/volume
operation was performed. Unified APP/Worker/Frontend/DocReader/MCP deployment,
live 003056/003057 migration checks and real business acceptance remain NOT_RUN.
Keep existing rollback images and retention/no-op migration-down semantics.
The old b4b7b52a cloud material does not include all newer fixes; freeze and verify
matching artifacts for the eventual candidate before resource-approved deployment.

## 2026-12-03 增量发布边界

#375 已引入语义审查后的 003056 数据集版本表，不能继续用下方“第一批无迁移”概括全部新 main。PostgreSQL/SQLite 对应迁移、重复应用、保留数据及 native 升级治理均已检查；生产尚未执行。down 为保留数据的 no-op，不删除作者数据集；重新升级仍须使用原生迁移流程。

回滚必须在隔离环境验证配套镜像、迁移工具和 runtime/source/image 版本约束。旧镜像不包含 003056 的迁移文件，不能假设直接换旧 APP 就能接受更高数据库版本；若确需回退迁移元数据，必须使用包含该迁移的受控构件和原生迁移命令验证，不能手工改 schema_migrations 或恢复旧备份覆盖新增业务数据。该完整部署回滚演练仍 NOT_RUN。

切回旧 Worker 前还须确认它能识别未决任务归属和物理模型调用结果。无法识别时，不得把未决任务交给旧版重放、清队列或伪造完成；保留未决状态并选用兼容修复版本。APP、Worker、前端及 DocReader 等服务须记录同一源版本和各自实际身份。

固定 `d9b39b9e` 的云端发布材料构建 [46943180788](https://github.com/suoak/WeKnora/actions/runs/46943180788) 已 SUCCESS（native-app、frontend），尚未独立下载验收构件或部署，该批不含随后合入的 #378/#379。测试机只读采样见 [55](55-test-host-readonly-resource-followup.md)：当时主 MySQL active/3306 开放，但备份恢复和明显 I/O 等待存在，Docker 信息超时；部署前仍须重新核验资源，不追加构建、数据库或擅自切换服务。正式部署及生产验收继续 NOT_RUN。

2026-12-02 测试机失联后，重负载验证必须先执行 `upstream_v091_test_host.py` 的资源准入；详见 [故障调查与防护](37-test-host-incident-and-prevention.md)。当前 172.30.232.42 的 Docker 不支持 Swap 限额，新的重负载启动为 BLOCKED，不在该机恢复构建或绕过门禁直接运行旧脚本。只读排查、CI 与源码合入继续进行；不得擅自重启主机、改内核或操作其他项目。

遵循已有 `docs/operations/production-release-provenance.md` 与 `scripts/ops/verify_release_provenance.py`。
第一批无数据库迁移、无全库重解析、无生产权限变更。

1. 每专项 PR 记录源基线、上游最终修复链、实际 diff、回归证据和已知 NOT_RUN/FAIL/BLOCKED。
2. 在隔离测试数据运行单元/集成与 PostgreSQL/ParadeDB 验证，CI 通过后合入 main。
3. 每次切换前重新 fetch origin/main，固定完整 source SHA 与不可变镜像 digest。
4. APP、Worker、前端及相关服务以同一已验证源版本发布；现有 provenance 脚本覆盖 APP/前端，Worker 仍须另留实际身份凭据，不能伪称脚本已覆盖 Worker。
5. 先测试环境，再按现有流程分批生产。记录切换前后容器身份、镜像/二进制/前端静态资源版本、migration 版本及业务验收。
6. 真实网页、Codex、Harness 验证检索/权限/MCP 写入/Wiki/数据源；未执行项明确 NOT_RUN。

回滚以保留的上一个配套镜像版本恢复 APP/Worker/前端，读取旧解析数据仍兼容。
解析修复不会自动改历史文档；不以旧数据库快照覆盖新增业务数据，不反向执行未经语义审查的迁移。
未来定向重解析需独立保存原文档/版本与任务凭据，回滚单个受影响文档，不对全库重建。

环境发现：旧 SSH `10.51.195.100:9052` 超时；2026-12-02 用户提供测试服务器 `172.30.232.42`，连接与服务探测进行中。
当前部署版本、生产验收：NOT_RUN。获得服务器地址不等于连接或部署成功。

已用既有 CurrentUser DPAPI 凭据连接 `aqyfzx@172.30.232.42`，确认 `aqyfzx10`、UID 1000。
服务器约 3GB available memory、swap 已满、数据盘初始约 16GB 可用；编译转到 CI，测试机只运行预编译测试及小型独立 DB。
用户 2026-12-02 授权清理历史镜像/备份后，已成功清理超过 7 天的悬空镜像，释放 290,902,016 字节。
未删容器、数据卷或备份；历史镜像导出包扫描遇到不可读目录，清单标 FAIL，不能将其称为全盘扫描成功。
测试源码归档已在本专项目录暂存，暂存不等于部署；首次因服务器 Python 3.8 不支持 Path.is_relative_to 而失败，已修复兼容并重新校验归档哈希。

后续已按用户授权删除 16 份超过 30 天的历史镜像导出包，释放 2,243,023,011 字节；加悬空镜像累计约 2.36GiB。
删除前逐一验证绝对路径位于既有 build 根目录、无符号链接、文件属主、文件名、大小、mtime 和年龄；没有触及数据库备份、业务卷或其他容器。
已核查 Docker 211 个镜像、162 个容器引用，并保留各仓库最新三个镜像；该筛选下没有可进一步删除的历史镜像，未执行无差别 image/volume prune。

生产只读预检证据：`evidence/production-readonly-release-preflight.json`。实际 APP/前端 revision 为 `dfcc585b0a3f647f958bc27b9ae4cc29322bb1de`，schema 3055 且 dirty=false，pg_search 0.22.2/vector 0.8.1。
本批代码无新增迁移，与生产 schema 版本一致。新 APP/Worker/前端/DocReader 的配套制品、部署与真实客户端验收尚未执行，不能将容器 CI 烟测写为生产上线。

## Accepted shared-model owner checkpoint

Functional pin 09d812f3 / #408: source MERGED, applicable cloud CI PASS
(16 SUCCESS / 3 SKIPPED), native PostgreSQL/SQLite race 84 root passes.
Test deployment, real business acceptance and production remain NOT_RUN.
Inventory: 126 REVIEWED / 0 STALE; original queue **730 remaining**.
See [evidence and remaining limits](86-shared-owner-accepted-checkpoint.md).

## Citation and model-configuration source checkpoint

Functional pin 68db00df / #411: source MERGED, final-head CI PASS
(16 SUCCESS / 3 SKIPPED), native citation regression 39 root passes.
Inventory 128 REVIEWED / 0 STALE; original queue **728 remaining**.
Independent question model remains ADAPT; #412/#413 are separate candidates.
Deployment and real business acceptance remain NOT_RUN.
See [complete evidence and dependencies](90-model-config-source-review.md).

## Accepted evaluation/settings checkpoint

Frozen functional source 6395d5d8: #412 and #413 MERGED, final-head CI PASS.
All three native/Worker/frontend materials downloaded and verified; this is not
a complete DocReader/MCP container release. Test deployment, real business A/B,
cost comparison and production remain NOT_RUN. Inventory 128 REVIEWED /0 STALE,
original queue 728 remaining. See [accepted evidence and remaining work](91-evaluation-settings-accepted-checkpoint.md).


## 2026-12-03 corpus report accepted checkpoint

Accepted main `89063f84e996d1b2bdfe62a32913d7175d32645b`: [#415](https://github.com/suoak/WeKnora/pull/415) adds retained-corpus input verification to the read-only A/B export (base 29 PASS/2 actual FAIL; candidate 31 PASS; final-head CI 8 SUCCESS/3 SKIP). [#416](https://github.com/suoak/WeKnora/pull/416) preserves the preceding source/material/server evidence. Full pinned inventory and actual evaluation-chain revalidation: **128 REVIEWED, zero STALE, original queue 728 pending**, no added audit count. The corpus report does not run tasks or models.

Independent P1 [#417](https://github.com/suoak/WeKnora/pull/417) implements per-library auto-tag confidence and settings compatibility; it remains a separate candidate pending applicable CI/merge. Test deployment, real business A/B, actual model-cost comparison and production remain **NOT_RUN**. The previously verified `6395d5d8` material excludes #415/#417; do not present it as a new-source complete service bundle. See [94](94-corpus-and-tag-accepted-checkpoint.md).


## 2026-12-03 automatic tag and image-gate accepted batch

Frozen functional main `57054ead0c5119940e4ff517cfc7c23c00376f8e` includes accepted [#417](https://github.com/suoak/WeKnora/pull/417) per-library confidence (24 SUCCESS/3 SKIP; five actual baseline failures/two positive controls, candidate 31 groups × 3 race = 93 PASS), [#418](https://github.com/suoak/WeKnora/pull/418) source/report records (5/3), and [#419](https://github.com/suoak/WeKnora/pull/419) image-extension gate (14/3; two actual baseline failure groups/two controls, candidate 6 groups × 3 race = 18 PASS).

The complete 1,242-commit inventory was regenerated. Four changed existing review chains were actually revalidated, and #5371 is one newly reviewed final source chain: **129 REVIEWED, zero STALE at this pin; original 853 queue has 727 pending**. Patch IDs remain evidence of equality only, not a missing-feature rule. Model confidence does not implement the still-open OCR authorization, independent question model, or complete historical tagging work.

Cloud material run `47110619437` is pinned to this source; build/verification evidence is separate from complete service packaging and deployment. No provider or server operation was used for these native tests. Test deployment, real business A/B, actual model-cost comparison and production remain **NOT_RUN**. See [96](96-auto-tag-and-image-accepted-checkpoint.md) and its exact-head/native receipts. Do not infer a production quality improvement from these tests.


Pinned material acceptance: workflow [47110619437](https://github.com/suoak/WeKnora/actions/runs/47110619437) **SUCCESS**, functional source `57054ead0c5119940e4ff517cfc7c23c00376f8e`. Three downloaded artifacts pass independent checksums, actual binary full SHA/AnyDoc/toolchain/unmodified VCS, native inputs and frontend source/feature checks. See `evidence/release-57054ead-artifact-verification.json`. Scope is common APP/Worker binary, frontend and regression executables; complete DocReader/MCP container packaging, test deployment, real business quality/cost and production remain **NOT_RUN**. This result does not lift test-server restrictions.


## 2026-12-03 evaluation history and gallery accepted batch

Frozen functional main `839d26839ae0e451ede1dda6e5ed7933bc307f2a` includes accepted #421 (evaluation history,
23 SUCCESS/3 SKIP; SQLite/PostgreSQL/current+legacy HTTP each3 race PASS) and #422
(gallery request lifecycle; same9 tests7 assertion FAIL/2controls before,
9 PASS after, plus7 existing proxy controls; exact-head CI PASS).
Full inventory132 REVIEWED/0 STALE at this pin; original853 queue724 pending.
Existing evaluation source chain is revalidated, not counted as a new review.
See [accepted scope and source/artifact proofs](99-history-gallery-accepted-checkpoint.md).
No server/provider operations. Deployment, live business A/B, actual cost and
production remain NOT_RUN; older57054ead materials exclude these new features.


## 2026-12-04 accepted Wiki retention and unified-source material

Frozen functional main `04e75eb497dac29cbe358147bccc3555c5b5ee49` includes merged #423 source/evidence records and
#424 Wiki archive-first retention (14 SUCCESS/3 SKIP). Same native baseline3
assertion FAIL/3controls PASS; candidate7groups x3race=21PASS0skip; required
isolated PostgreSQL progress/claim/queue PASS. Initial App probe FAIL, unchanged
local30racePASS and full retryPASS are retained; probe root cause unconfirmed.
Full inventory132 REVIEWED/0 STALE at this pin; original853 queue724 remaining;
four actual revalidations add zero new counts.

Cloud material47142967573 SUCCESS: all3 downloaded and independently verified,
actual binary full SHA/AnyDoc/clean VCS/native inputs/archive guard and frontend
04e75eb. Common APP/Worker/frontend/regression material is not a complete
DocReader/MCP container bundle. Test deployment, real business quality/cost A/B
and production remain NOT_RUN. Server restrictions remain; Harness stays waived.
See [accepted scope, failures and proofs](102-wiki-archive-accepted-checkpoint.md).
