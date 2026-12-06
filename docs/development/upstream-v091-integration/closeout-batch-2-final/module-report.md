# Batch 2 final continuation

Frozen source `bb8431d9c906371b325e2e71038877036375663b`. This continuation actually reviewed **9** additional commits; **29** remain unfinished. Prior formal 41 and native 11 are excluded from additions. No runtime tests, servers, model API, migration, deployment or production edits.

## a84f86689265b3264dd208910bf553268f05dd51 — ALREADY_PRESENT

Read complete 181-line actual diff: adds seven OAuth labels and four outcome toasts in zh-CN/en-US/ja-JP/ko-KR/ru-RU, and replaces the leftover English refreshable message in Korean/Russian. All keys remain in frozen source and final McpServiceDialog references them in OAuth fields, status tags, authorization and revocation results.

Final caller is frontend/src/views/settings/components/McpServiceDialog.vue (moved from earlier location). Its startAuthorize polls authorization-attempt status, handleAuthorize saves before starting, and revoke updates state only after API success. This commit changes only localized strings, with no changes to credential scope, backend authorization or refresh semantics; unrelated MCP endpoint implementation is not covered.

Independently read all original 181 lines across all five locales; final locale keys and relocated McpServiceDialog 198-232/611-695 reviewed. Seven labels plus authorize/revoke outcomes resolve through the same namespace. startAuthorize uses an explicit server authorizationAttempt and per-service polling; handleAuthorize awaits saveConnection; revoke only resets the UI after success. No claim that the locale change fixes OAuth security.

Limits: Presence of translated labels does not validate OAuth security, provider behavior, or translation quality in a live browser. Those acceptances remain NOT_RUN.

Final source: frontend/src/views/settings/components/McpServiceDialog.vue:198, frontend/src/views/settings/components/McpServiceDialog.vue:631, frontend/src/views/settings/components/McpServiceDialog.vue:679, frontend/src/i18n/locales/en-US.ts:5758, frontend/src/i18n/locales/ja-JP.ts:5657, frontend/src/i18n/locales/ko-KR.ts:2380, frontend/src/i18n/locales/ru-RU.ts:2380, frontend/src/i18n/locales/zh-CN.ts:2453

Original full diff: [diffs/a84f86689265b3264dd208910bf553268f05dd51.diff](diffs/a84f86689265b3264dd208910bf553268f05dd51.diff).

## 5be8d13fc6252d5f1b0a653625b56cf2a046de68 — ALREADY_PRESENT

Read complete 479-line actual diff including locale additions and tests: CLI integration tab joins registered tabs, preview items and settings navigation; landing page displays install/connect/verify and stdio MCP examples with copy controls. Frozen Settings still derives integration groups from registry, now alongside additional MCP entries, and IntegrationSettingsSection renders CliIntegrationLanding for cli.

buildCLIConnectCommand accepts HTTP(S), resolves relative URLs, preserves proxy prefix, removes trailing api/v1, and POSIX-quotes host including embedded apostrophes; unresolved desktop URLs use an explicit placeholder. useApiBaseUrlDisplay supplies configured or Wails API base, computed steps update when bindings arrive. copyWithToast reports actual clipboard success/failure and does not execute commands. Navigation keeps existing role/capability filters; the informational CLI tab adds no API authority. Tests cover prefixes, Wails, literal shell metacharacters and sidebar visibility. Only frontend integration was reviewed; CLI implementation is outside this commit.

Independently read the complete 479-line original diff, including every locale, CLI source, route/navigation tests and layout caller. Final CLI is registered beside later mcpserver, sidebar derives entries from the same registry, settings route aliases stay recognized. cliIntegration.ts preserves a reverse-proxy prefix, removes only trailing /api/v1, accepts http(s), falls back for unavailable desktop origin and POSIX-quotes apostrophes. Read actual generated command string: the source contains one newline escape, not literal backslash-backslash-n. Landing copies command text; it does not execute it.

Limits: Examples and docs still point to Tencent upstream, so this is source-presence rather than enterprise CLI distribution acceptance. No command, clone, build, login, external website fetch or model call was executed. Windows uses explanatory macOS/Linux instructions, not native PowerShell commands.

Final source: frontend/src/config/integrations.ts:9, frontend/src/config/settingsRoute.ts:43, frontend/src/views/integrations/cliIntegration.ts:2, frontend/src/views/integrations/CliIntegrationLanding.vue:80, frontend/src/views/settings/Settings.vue:357, frontend/src/views/settings/Settings.vue:428, frontend/src/views/integrations/IntegrationSettingsSection.vue

Original full diff: [diffs/5be8d13fc6252d5f1b0a653625b56cf2a046de68.diff](diffs/5be8d13fc6252d5f1b0a653625b56cf2a046de68.diff).

## 02c1759044fbc906914dfdaf63d26ed94aaadf0c — ALREADY_PRESENT

Complete 496-line diff read: removes immediate delete-success hook and consolidates single/batch deletion into request-submitted plus exact-ID polling. Final helper checks every requested ID in chunks of 50, accepts successful null/empty data, propagates invalid payload/query failures, distinguishes observed deleting-to-failed from preexisting failure, and returns pending after 30 attempts rather than false success.

Final KnowledgeBase.vue:2213..2289 captures KB and generation, aborts observation after navigation/unmount, and suppresses stale notices. API adds kb_id to /knowledge/batch. Router requires Viewer; handler validates explicit KB access, executes in effective tenant, intersects agent/API-key KB scope, and filters returned rows. Repository GetKnowledgeBatch includes deleting rows and filters tenant plus IDs, with normal GORM soft-delete exclusion; service has additional exact/document-ACL metadata paths. Tests pin hidden deleting rows until soft deletion and 200-ID chunking. UI success is absence from authorized metadata query, not proof of physical object/index erasure or immutable visibility during polling.

Independently read all 496 original lines, including deletion-observer tests and exact-ID tenant repository regression. Final waitForKnowledgeDeletion checks every 50-ID batch with explicit success/null-or-array validation, requires absence of all requested IDs, distinguishes timeout, seen-deleting-to-failed and navigation cancellation. The one/batch callers both use deleteKnowledgeDocuments with a generation fence and captured target KB; final additionally gates batchDownloading and invalidates Portal assets only after confirmed completion. Repository GetKnowledgeBatch retains tenant predicate and soft-delete filtering. This is observation, not an atomic operation receipt.

Limits: A scoped batch endpoint can omit inaccessible rows; this change is conditional observation of visible document removal, not an authoritative deletion receipt. No destructive operation or backend test was run. Adjacent bulk-download guards/portal invalidation remain intact.

Final source: frontend/src/utils/knowledgeDeletion.ts:16, frontend/src/views/knowledge/KnowledgeBase.vue:1607, frontend/src/views/knowledge/KnowledgeBase.vue:2213, frontend/src/views/knowledge/KnowledgeBase.vue:2220, frontend/src/views/knowledge/KnowledgeBase.vue:2286, internal/application/repository/knowledge.go:449, internal/application/repository/knowledge_list_filter_test.go:72

Original full diff: [diffs/02c1759044fbc906914dfdaf63d26ed94aaadf0c.diff](diffs/02c1759044fbc906914dfdaf63d26ed94aaadf0c.diff).

## 6a55860431629ad84c77802e5fd8b93f524a86a8 — BETTER_LOCAL

Complete 414-line diff read: frontend Docker assets now build in digest-pinned Node on BUILDPLATFORM and copy only dist into digest-pinned Nginx runtime. Dependency layer precedes commit ARG, uses npm ci with optional registry and configured heap; .dockerignore excludes host dist/dependencies/env. Final SheetJS uses a remote integrity-pinned tarball instead of removed local packages copy.

Compose passes commit/registry/heap build args; Makefile and build_images no longer require host dist; start_all injects version into Compose with explicit override preserved. frontend CI performs image build, release UI job targets amd64/arm64 and retains layer cache. Frozen release job additionally requires KnowHub publication opt-in. Final Dockerfile adds registry-host replacement, excludes QA fixtures/tests from context, and preserves shared Nginx runtime files. Host build_frontend_dist remains for Lite/desktop. These are inspected source paths, not executed build/deploy commands.

Independently read all 414 original lines: Dockerfile, Dockerignore, workflow, Makefile, start/build scripts and all changed website explanations. Final Dockerfile still builds npm/Vite inside digest-pinned Node on BUILDPLATFORM and copies into pinned nginx; source commit ARG remains after npm ci. Final no longer copies packages before npm ci because the later lock uses remote SheetJS plus integrity; NPM_REPLACE_REGISTRY_HOST is an additional supported mirror setting. Existing Docker workflow and Makefile inject frontend commit. No host build was run and no image reproducibility or old-kernel compatibility was experimentally recertified.

Limits: No Docker build or image pull run; pinned image and dependency integrity do not prove network availability, cross-architecture runtime compatibility, or byte-reproducible assets. Commit display is metadata and explicit Compose build without injected arg can still show unknown.

Final source: frontend/Dockerfile:29, frontend/Dockerfile:43, frontend/Dockerfile:55, .github/workflows/docker-image.yml, Makefile:132, scripts/start_all.sh:62, scripts/build_images.sh:186, frontend/.dockerignore

Original full diff: [diffs/6a55860431629ad84c77802e5fd8b93f524a86a8.diff](diffs/6a55860431629ad84c77802e5fd8b93f524a86a8.diff).

## aaec920a9cf9c633f2affa276ab735d01f6886b8 — ALREADY_PRESENT

Read complete 624-line diff including five locale bundles, UI second-line actor presentation, audit/task metadata, authentication scope name projection and tests. Final recordKBActivity records API key ID/name from audit identity or request scope without overwriting explicit supplied details; person remains separate, and UI trims name, exposes ID in details and escapes interpolation.

Final TaskInitiatorFromContext snapshots key display identity while skipping synthetic human actors; Apply restores AuditAPIKey rather than TenantAPIKeyScope. Context clone retains audit identity independently of restrictions; Normalize preserves scope name. Middleware reads server key.Name into both platform/tenant key scope. FAQ import serializes Initiator and async delete/clone/process handlers apply it. Activity route retains OwnedKBOrAdmin plus KBAccessRead; handler additionally rejects nonowner workspace and noncreator/nonadmin. Display identity is not a scope/capability grant. Read tests cover scope source, initiator without scope, JWT omission and human plus key.

Independently read all 624 original lines, including all five locales, middleware/context/scope changes, task-initiator tests, audit tests and documentation. Final kbActivityAPIKey prioritizes audit identity then restricted request scope; recordKBActivity never replaces caller-supplied details. TaskInitiator snapshots human plus display Key ID/name but Apply restores AuditAPIKey only, never TenantAPIKeyScope. Final clone allowlist keeps display identity; Normalize keeps name. UI renders interpolated separate key line. Read activity route OwnedKBOrAdmin plus KBAccessRead, and handler current KB creator/admin checks. A historical display name is not credential authority.

Limits: Snapshot is historical key name, not a live credential lookup or key secret; record is best-effort and explicit details can override display fields. This audit does not certify all callers or prove immutable audit receipts. No live API or user-facing browser was used.

Final source: internal/application/service/kb_activity.go:43, internal/application/service/kb_activity.go:132, internal/types/context_helpers.go:106, internal/types/context_helpers.go:147, internal/types/context_helpers.go:173, internal/types/context_clone.go, internal/types/tenant_api_key.go, internal/middleware/auth.go:583, internal/middleware/auth.go:671, frontend/src/views/knowledge/settings/KnowledgeBaseActivitySettings.vue:163, internal/router/routes_knowledge.go:403, internal/handler/audit_log.go:127

Original full diff: [diffs/aaec920a9cf9c633f2affa276ab735d01f6886b8.diff](diffs/aaec920a9cf9c633f2affa276ab735d01f6886b8.diff).

## 061df8efdc25f7dde2e95a5d14f03efb8d5d8db5 — PARTIAL

Read full 346-line diff: FetchedItem gains CreatedAt; ordinary ingestion formats nonzero creation/update timestamps in UTC RFC3339; Feishu Wiki chooses valid obj timestamps before node fallbacks, Drive propagates created time, shared docx blocks/attachments/images/export preserve it. GitLab file fetch leaves unknown UpdatedAt unset rather than assigning fetch time. Final helpers retain these semantics.

Final DataSourceService.ingestItem now routes safe legacy Wiki/Drive through StageFeishuLegacyItem before the ordinary metadata construction. Stage -> stageFeishuLegacyItem validates source/KB/storage and builds candidate metadata by copying item.Metadata, assigning source_updated_at as RFC3339Nano, but never maps item.CreatedAt to source_created_at. Connector base metadata does not supply that field. Replay of an existing identical Feishu source returns after reconciliation before ordinary metadata persistence. Therefore ordinary ingestion presence does not establish source-creation metadata on all current Feishu paths. Preserve staging/source fencing rather than replacing it with old delete/create.

Independently read complete 346-line original diff and final ordinary ingest, Feishu shared blocks/attachment/image/export, Wiki/Drive timestamps and GitLab return value. Final ingestItem routes legacy-safe Feishu items into StageFeishuLegacyItem before ordinary RFC3339 metadata construction. Final staging copies item.Metadata and sets source_updated_at with RFC3339Nano but does not map item.CreatedAt. Current connectors provide CreatedAt in the FetchedItem field, not in Metadata. This confirms inherited source_created_at coverage gap rather than promoting ordinary-ingest presence to all active paths.

Limits: Concrete source-level metadata coverage gap, not a production observation. Timestamp metadata is not an ACL, authoritative revision proof or change-detection security token. Unknown times should remain absent; connector metadata overwrites ordinary generated keys, so it is trusted connector data rather than client proof. No sync, source read, parser/model call or migration run.

Final source: internal/types/datasource.go, internal/application/service/datasource_service.go:1963, internal/application/service/datasource_service.go:2007, internal/application/service/feishu_legacy_staging.go:158, internal/application/service/feishu_legacy_staging.go:637, internal/datasource/connector/feishu/wiki/connector.go:457, internal/datasource/connector/feishu/wiki/connector.go:589, internal/datasource/connector/feishu/drive/connector.go:494, internal/datasource/connector/gitlab/connector.go:403

Original full diff: [diffs/061df8efdc25f7dde2e95a5d14f03efb8d5d8db5.diff](diffs/061df8efdc25f7dde2e95a5d14f03efb8d5d8db5.diff).

## 6afb6ca9d541a5ad630895d8f20b40d3b3ca5518 — PARTIAL

The complete original 2144-line/27-path feature diff was read, including all five locales, Vue list/card/timeline styles and poller changes, LastActivity SQL aggregate parsing, housekeeping stage/subspan diagnosis and closure, shared queued-ID scan, handler verdicts and every new/changed regression. Final source retains last_activity_at, the 20-minute hint, 15-second backoff, explicit queued/stalled verdicts, TASK_STALLED preference and stage fallback. Later execution-aware UI additionally suppresses stall hints for blocked/retrying state and distinguishes live leases from polling.

KnowledgeHandler attaches activity only after current scoped knowledge selection. LastActivity aggregates span writes for those selected IDs, spans endpoint uses its authorized attempt rows, stallVerdicts delegates to HousekeepingService.QueuedWork; durable Wiki IDs combine with one mutex-protected 60-second queue snapshot. Redis list errors propagate and are not cached. Final stage diagnostics use the latest attempt, bounded parent walk, innermost running subspan fallback, ordered stage names, duration and best-effort cancellation. UI makes no automatic stop request; stop retains existing owner/write gates. The much larger later parse-finalization change ab115c09 is referenced only for successor behavior and remains independently pending.

Read original patch in disjoint line windows 1-670,671-1395,1396-2144 with no unobserved omitted production/test path. Re-read final knowledge_housekeeping.go 470-576/591-747/827-882, handler stallVerdicts and attachLastActivity, repository LastActivity and ParseAggregateTime, task inspector full QueuedKnowledgeIDs, frontend stall helpers, plus active caller gate. Hashes and ancestry are supplementary bindings only.

Limits: Source-only implementation audit, no race/Redis/PG/browser acceptance. Two concrete remaining safety limits: span heartbeat query failure still returns all candidates as stuck, and recoverStalled UPDATE predicates ID and in-flight status without snapshot updated_at/attempt fencing. Progress or a reparse between selection and update can therefore be failed by a stale decision; error-to-unknown queue behavior does not cure this separate heartbeat/CAS gap. A 60-second queue snapshot is a bounded stale hint, not a durable execution receipt. Preserve current source-ownership protections when adapting recovery.

Final source: frontend/src/utils/knowledgeProcessingStall.ts:19, frontend/src/utils/knowledgeProcessingStall.ts:36, frontend/src/components/knowledge-processing-timeline.vue, frontend/src/views/knowledge/components/DocumentCardView.vue, frontend/src/views/knowledge/components/DocumentListView.vue, internal/application/repository/knowledge_span_repo.go:284, internal/application/service/knowledge_housekeeping.go:470, internal/application/service/knowledge_housekeeping.go:534, internal/application/service/knowledge_housekeeping.go:591, internal/application/service/knowledge_housekeeping.go:710, internal/application/service/knowledge_housekeeping.go:827, internal/application/service/knowledge_housekeeping.go:858, internal/handler/knowledge.go:59, internal/handler/knowledge.go:2236, internal/router/task_inspector.go:213

Original full diff: [diffs/6afb6ca9d541a5ad630895d8f20b40d3b3ca5518.diff](diffs/6afb6ca9d541a5ad630895d8f20b40d3b3ca5518.diff).

## 0a99a2850baaef2b2f1cf3c114815202b6db1914 — PARTIAL

Complete original 1055-line/12-path follow-up diff read, including DB transaction/finalizing changes, transient status/read and store-order regressions, all processChunks error-return rewrites, manual/document callers, Wiki drain and restart-language paths. Final source retains unknown-read abortRetryErr propagation, store resolution before old chunk cleanup, scoped Wiki deletion plus finalizing release inside one transaction, whole live sibling-key exclusion, and language restoration. Later source adds parse-attempt and personal/exact-protocol preservation guards; those do not require reimporting earlier destructive cleanup.

isKnowledgeAborted distinguishes gone/cancelled/deleting from interruption/unreadable and abortRetryErr returns an error only for unknown outcomes. ProcessDocument and ProcessManualUpdate return processChunks/triggerManualProcessing errors; detached manual creation logs them. failKnowledgeAtEmbedding propagates failed settlement writes rather than acknowledging unknown terminal state. DrainUnclaimedAndRelease calls finalizeSubtask(tx) after DELETE RETURNING; any error rolls the delete back, and the promote is a guarded primary write, not a read-replica decision. Current repository also rejects PersonalExactReceiptScope. WikiPendingLanguage reads the newest tenant/KB-scoped ingest op; housekeeping and startup use it to construct triggers.

Read original windows 1-560 and561-1055 in full, then final knowledge.go 470-535, knowledge_process.go 297-333/368-489/700-745/855-925 and the exact handler return statements, repository finalizing function and whole drain transaction, language helper and startup caller. Inherited original batch source notes were not used as a completion substitute.

Limits: Runtime, PG/race and queue acceptance NOT_RUN. A remaining ordinary-pipeline gap is explicit: the writeChunks/CreateChunks failure and ordinary BatchIndex failure paths still ignore repo.UpdateKnowledge errors and return nil. A simultaneous failure to persist the terminal failure can acknowledge the task with the row left in flight. Thus the abort/store-lookup and Wiki transactional fixes exist, but a blanket claim that every failure-persistence path now retries is unsupported. This does not imply replaying any unknown physical model invocation or changing protected/exact source protocols.

Final source: internal/application/service/knowledge.go:483, internal/application/service/knowledge.go:503, internal/application/service/knowledge_process.go:297, internal/application/service/knowledge_process.go:368, internal/application/service/knowledge_process.go:461, internal/application/service/knowledge_process.go:725, internal/application/service/knowledge_process.go:855, internal/application/service/knowledge_process.go:3953, internal/application/service/knowledge_process.go:4714, internal/application/repository/task_queue.go:454, internal/application/repository/knowledge.go:804, internal/application/service/wiki_ingest.go:564, internal/application/service/wiki_ingest.go:815, internal/container/recover_pending_wiki_tasks.go:100

Original full diff: [diffs/0a99a2850baaef2b2f1cf3c114815202b6db1914.diff](diffs/0a99a2850baaef2b2f1cf3c114815202b6db1914.diff).

## 38be45c9d1c331ff27256fc078e75b3bacfe2410 — ALREADY_PRESENT

Read all 534 original diff lines across 19 paths, including developer audit prose and changed website guidance. Removes eighteen unexported unused helpers and stale imports, while retaining active same-named helpers in different packages. Final source has the removals. The source cleanup does not introduce a replacement feature or authorize broad future slimming.

Original removed wrappers only forwarded to active functions or had no actual consumer. Final TodoWrite Execute decodes typed TodoWriteInput directly and formats typed PlanStep data; no map getStringField/getStringArrayField dependency is needed. Weaviate still sends the raw query through WithQuery, while Qdrant retains its own live tokenizeQuery and caller. Milvus still uses parameter-name/value construction. Chunking callers use buildSplitterConfigFromChunking->NormalizeSplitterConfig; tenant skill fetch directly returns normalizeFetchedSkill; gateway pool directly uses newGatewayDataTransportWithPolicy with the configured policy. Final SQL validation retains its active recursive protobuf traversal/predicate rewriting rather than the unused alias-map helper. Download MIME safety remains at the storage/read boundary; deleting an uncalled MIME wrapper is not a loosening of its policy.

Read full original patch, searched all current internal Go references to every removed symbol, then read final TodoWrite typed entry, Weaviate query site, Milvus parameter path, chunk-config callers, normalizeFetchedSkill caller, active SQL traversal and guarded gateway data transport. No file hashes were used as the only equivalence basis.

Limits: No Go compile/test/AST sweep was executed in this continuation, and upstream historical test totals quoted in its audit are not reused as our validation. Search confirms scoped removed symbols have no current Go call sites (Qdrant same-name tokenizeQuery deliberately retained), but absence alone is not the semantic proof: the full removal patch and surviving active consumers were inspected. No runtime authorization, upload, gateway or JSON-quality certification follows from dead-code deletion.

Final source: internal/agent/tools/todo_write.go:151, internal/application/repository/retriever/weaviate/repository.go:661, internal/application/repository/retriever/qdrant/repository.go:766, internal/application/repository/retriever/qdrant/repository.go:1113, internal/application/repository/retriever/milvus/filter.go:208, internal/application/service/knowledge_process.go:343, internal/application/service/tenant_skill_source.go:145, internal/sandbox/gateway_transport.go:148, internal/sandbox/gateway_transport.go:159, internal/utils/inject.go:978, internal/infrastructure/docparser/json_converter.go

Original full diff: [diffs/38be45c9d1c331ff27256fc078e75b3bacfe2410.diff](diffs/38be45c9d1c331ff27256fc078e75b3bacfe2410.diff).
