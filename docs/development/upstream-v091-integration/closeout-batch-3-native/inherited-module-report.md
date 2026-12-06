# Closeout batch 3 — independent read-only semantic review

Frozen source: bb8431d9c906371b325e2e71038877036375663b. Historical inventory baseline: 221065525c6b3f67de36816db59d1f97eaf30b7a.

**Incomplete batch: 53/90 reviewed; 37 uncompleted.** Only completed-commits.txt and semantic-reviews.fragment.json are eligible additions. Ninety captured patches do not mean ninety semantic reviews. Prior 972 rows and shared matrix/inventory/semantic-reviews.json were not edited. Assignment disjointness: exclusivity.json.

No production edits, tests, test servers, model API calls, deployment or publication occurred. Ancestor AGENTS.md/AGE3TS.md searches found none. cli/AGENTS.md does not govern these non-CLI writes. Orca orchestration and orca-cli guides were read.

## Independent development queue

B3-01: delete-queue probe error propagation. B3-02: atomic knowledge source-generation ownership. B3-03: conditional memory derived-vector synchronization. See development-queue.json; findings are not implemented fixes and do not block review.

## Evidence and scope

Complete original patches are in patches/<full-sha>.patch. coverage.json lists actual changed paths and review state for every assigned commit. Reviewed entries preserve parent/original/frozen blobs, purpose-specific source behavior and caller/boundary anchors. Hashes support provenance, never replace semantic reasoning. Referenced successor hashes outside the completed set do not increment their count. Historical baseline differences do not reconfirm previous reviews.

The large remaining chains require continued complete diff/caller/boundary reading. No absence, equivalence, suitability or safety conclusion is assigned to collected-only rows. They are explicitly returned unfinished rather than promoted to satisfy the requested count.

## model-output

### 1c448bf7 — ALREADY_PRESENT

fix(chat): send one completion-token field per provider (#3082)

Agent think/finalize now pass only MaxCompletionTokens; CompletionBudget gives the newer alias precedence; original Anthropic/Ollama/request/debug/tracing consumers use that one value. Read complete original production and regression diffs, including provider classification and serialized outbound assertions.

The old remote_api/completion_budget/anthropic files have been replaced by api.Options and protocol clients. chat.ChatOptions aliases api.Options; NewRemoteChat resolves runtime settings; openaicompletions.buildBody writes one configured field and removes the mutually exclusive alternate even when extra_body supplied both. Anthropic, Gemini, Responses and Ollama map the same budget to their own wire field. This is successor-based equivalence for the one-budget purpose, not approval of the entire large catalog refactors.

Source: internal/agent/think.go:streamThinkingToEventBus; internal/agent/finalize.go:streamFinalAnswerToEventBus; internal/models/api/options.go:CompletionBudget; internal/models/chat/chat.go:NewRemoteChat; internal/models/api/openaicompletions/request.go:buildBody; internal/models/api/anthropicmessages/request.go; internal/models/api/googlegenai/request.go; internal/models/chat/ollama.go.

Limit: No real provider request executed. Catalog facts may differ from the original hardcoded mapping; the single-field invariant is the reviewed scope.

### 8356742d — ALREADY_PRESENT

fix(llm): treat cut-off streams as broken and tighten LLM retries

EOF without a vendor finish reason becomes incomplete in Gemini, Completions and Responses; agent converts incomplete to a retryable stream error and RAG emits error instead of a completed answer. Typed HTTP 400 is not retried just because its text mentions timeout/500; canceled calls stop. Read all original changed production and tests, including DONE-only compatibility, terminal-frame cases and event-bus assertions.

EndAtEOF, all three protocol EOF call sites and the two consumers remain. Completions [DONE] still uses End rather than EndAtEOF; Responses terminal events return before fallback. Retry wait is cancellation aware and now also honors bounded Retry-After. Retries are within one LLM round, before dispatching returned tool calls.

Source: internal/models/api/stream_assembler.go:EndAtEOF; internal/models/api/openaicompletions/client.go:processStream; internal/models/api/openairesponses/client.go:processStream; internal/models/api/googlegenai/client.go:processStream; internal/agent/const.go:isTransientError; internal/agent/think.go:callLLMWithRetry; internal/application/service/chat_pipeline/chat_completion_stream.go:OnEvent.

Limit: Partial answer deltas may have already reached UI before retry; no model/API or live retry acceptance performed.

## web-search-providers

### 15727591 — ALREADY_PRESENT

feat(web-search): add Bocha AI Search provider (#3036)

Read complete original Bocha patch, including three generated Swagger enums, frontend union, service create/update whitelist, factory, metadata, adapter and all tests. Adapter fixes endpoint, trims key/query, clamps count to 50, bounds body to 4 MiB, prefers summary, supports mixed numeric/string code and distinguishes published timestamp from legacy UTC+8 mislabeled crawl timestamp.

Frozen Bocha implementation retains all behavior and registrations. Search resolves configuration by execution tenant plus provider ID and invokes a context deadline; provider CRUD validates parameters. NewSearchHTTPClient uses guarded outbound round trip and safe dial with validated optional proxy. Returned URLs are evidence, not automatically trusted fetch targets. No new migration.

Source: internal/infrastructure/web_search/bocha.go:Search; internal/infrastructure/web_search/bocha.go:parseBochaLastCrawled; internal/infrastructure/web_search/proxy.go:NewSearchHTTPClient; internal/application/service/web_search.go:resolveProvider; internal/application/service/web_search_provider.go:validateProviderParameters; internal/container/container.go:registerWebSearchProviders; internal/types/web_search_provider.go:GetWebSearchProviderTypes; frontend/src/api/web-search-provider.ts; docs/swagger.json; docs/swagger.yaml; docs/docs.go.

Limit: Source only; no API probing. Unknown/malformed code string becomes zero and is treated as success; parsed upstream error messages can approach the 4 MiB cap. These tolerance/diagnostic limits are recorded, not a claim of exhaustive provider validation.

### e80f5dfb — ALREADY_PRESENT

feat(web-search): add Serply provider

Read complete original adapter, service/filter wiring, tool descriptions, metadata/UI union, tests and two docs diffs. Serply maps country to gl, ALL omits region, relative freshness to tbs and rejects unsupported date ranges before sending; num capped to 10, 4 MiB body bound, key header and no-redirect policy.

Frozen adapter and registrations remain; search service requires FilteredWebSearchProvider when filters are provided and resolves tenant provider config. Shared guarded client protects request target/proxy, while Serply overrides redirects to return the original response without forwarding API key. Non-2xx emits status only; linkless rows are skipped. includeDate has no date output for this adapter.

Source: internal/infrastructure/web_search/serply.go:NewSerplyProvider; internal/infrastructure/web_search/serply.go:SearchWithFilters; internal/infrastructure/web_search/proxy.go:NewSearchHTTPClient; internal/application/service/web_search.go:Search; internal/application/service/web_search_provider.go:validateProviderParameters; internal/agent/tools/web_search.go; internal/types/web_search_provider.go; internal/container/container.go:registerWebSearchProviders; frontend/src/api/web-search-provider.ts; website-docs/03-features/11-web-search.md; website-docs/04-api/02-api-infra.md.

Limit: No live Serply request. Requested num is capped but if upstream returns more than num the final loop trims to caller maxResults, not 10; normal service/tool limits still apply. No claim of upstream schema/date guarantees.

## mcp-boundaries

### 4b04cd83 — ALREADY_PRESENT

fix(mcp): normalize JSON-encoded argument envelopes

Only call_mcp_tool.arguments accepts one JSON string layer containing a complete non-null object. RawMessage retains numeric literals and nested business strings; malformed, scalar, array, null and additional encoding layers remain invalid. Read complete patch and tests, including unknown handles and actual proxy validation/audit assertions.

Registry saves ModelArguments before normalization, decodes resource/source/MCP handles afterwards and records resolution state. MCPCallTool.resolve authorizes the scoped catalog, requires a known described reference, refreshes policy and delegates to registry.execute; target MCPTool retains approval and modified-argument validation. Normalization creates no new authorization grant.

Source: internal/modelcontext/mcp.go:normalizeMCPCallArguments; internal/modelcontext/registry.go:DecodeToolCalls; internal/agent/tools/mcp_catalog.go:decodeMCPCall; internal/agent/tools/mcp_catalog.go:MCPCallTool.resolve; internal/agent/tools/mcp_tool.go:MCPTool.Execute.

Limit: Existing JSON map decoding at the target uses normal Go JSON rules; this review does not assert arbitrary external schemas are safe.

### 2d37f8fd — ALREADY_PRESENT

fix(container): wire shared agent lookup for MCP handler

Dig composition provides MCP handler through an explicit adapter so AgentShareService satisfies the narrower SharedAgentLookup; original dry-run router graph tests cover lite and Redis.

Container still provides the typed closure and constructor stores access.SharedAgentLookup. Existing sharing service is injected rather than a permissive replacement.

Source: internal/container/container.go:BuildContainer; internal/handler/mcp_service.go:NewMCPServiceHandler; internal/container/router_wiring_test.go.

Limit: Dependency graph tests were read, not executed.

### 8a75bece — ALREADY_PRESENT

fix(mcp): close MCP connections on shutdown without blocking exit

Resource cleanup invokes MCPManager.Shutdown. CloseAll cancels pending connects, detaches clients under lock, disconnects concurrently outside lock and waits at most five seconds. Original hung/fast-client test reads this bound.

Container registration and cleanup function remain; Shutdown cancels manager context first. CloseClient remains separately synchronous; the reviewed bound applies to process shutdown CloseAll.

Source: internal/container/container.go:registerMCPCleanup; internal/mcp/manager.go:CloseAll; internal/mcp/manager.go:Shutdown.

Limit: Hung disconnect goroutines can outlive the five-second wait until process exit; no shutdown run performed.

### 0cb1e57f — ALREADY_PRESENT

fix(container): propagate host project lookup errors (#3611)

Desktop host-project lookup distinguishes gorm record-not-found from infrastructure/canceled errors. Original added test checks a canceled database context.

Desktop lookup returns errors; workspaceResolver.Resolve propagates them before allocating a fallback session workspace. Bound directories are still checked against approved directories and resolved through EvalSymlinks.

Source: internal/container/host_project_lookup.go:ProjectDirForSession; internal/localsandbox/core/workspace.go:workspaceResolver.Resolve.

Limit: Desktop-tag source reviewed; no native host or filesystem operation performed.

### 2e712a97 — ALREADY_PRESENT

fix(mcp): return accessible image URLs from existing tools (#3650)

Adds a common tool-result outbound URL rewrite for text and normalized structured JSON, using UseNumber and copies rather than mutating persisted values. Ask keeps URL/caption/OCR separately from bounded excerpts, deduplicates images and does not expose OriginalURL. Read complete original production/docs patch and all fixture/transport/image tests.

Final enforceGuardTool calls rewrite only after endpoint tool allowlist/rate checks. Reverse bindings identify candidate live KBs; each is re-authorized, endpoint allowlist checked, and ResolveKBFile requires original caller identity, API-key KB scope, owner tenant, exports namespace and explicit live binding. Repository joins reject deleted document/KB; editable chunk text alone grants nothing. Owner context reaches GetFileURL, and an explicit missing backend disables global fallback. Unauthorized/unavailable references remain unchanged rather than minting grants.

Source: internal/mcpserver/server.go:enforceGuardTool; internal/mcpserver/resource_urls.go:rewriteResourceURLs; internal/mcpserver/resource_urls.go:ResolveFileService; internal/mcpserver/scope.go:authorizeKB; internal/application/access/files.go:ResolveKBFile; internal/application/repository/resource_references.go:IsReferencedByKnowledgeBase; internal/application/service/resource.go:GetMessageFileBindings; internal/utils/presign.go:ValidateKBScopedStoragePath; internal/application/service/file/resolve_tenant.go:ResolveTenantFileServiceWithFallback; internal/mcpserver/tools_ask.go:summarizeReferenceImages; internal/storageurl/request.go:CopyValue.

Limit: No grants minted or server started in this audit. Result depth cap can leave deep references unchanged; current authorization is enforced at link creation, and later link expiry/revocation lifecycle is outside this commit scope.

### 7feac9c5 — ALREADY_PRESENT

fix(mcp): resolve MCP endpoint sessions by their storage ID

Adds PrincipalMCPEndpoint to the principal-derived session storage-ID switch; complete original one-line logic patch and surrounding principal storage/owner methods read.

Final SessionOwnerIDFromContext still returns StorageID for MCP endpoints, keeping tenant+endpoint namespace aligned with creation. Tenant API keys retain per-key identity and other fallback users remain unchanged.

Source: internal/types/principal.go:SessionOwnerIDFromContext; internal/types/principal.go:StorageID; internal/types/principal.go:MCPEndpointPrincipal; internal/mcpserver/tools_ask.go:resolveAskSession; internal/middleware/mcp_endpoint_auth.go; internal/application/service/session.go:sessionUserIDFromContext.

Limit: No new original test in this commit; endpoint tool invocation NOT_RUN.

## memory-ranking

### 17f89386 — PARTIAL

fix(memory): rank memories by the query, not by importance

Read all 18 changed-path diffs: repository ranking/upsert, recall/search/extraction selection, fusion trace, maintenance, interfaces/vector serialization, four migrations and all SQLite/Postgres/scope tests. Ranking now searches subject vectors before limiting, not importance-selected candidates; SQL and portable paths filter tenant, subject, model/dimension, active status, expiry and requested kinds. Recall excludes resident IDs; extraction shows at most 15 nearby memories, with explicit importance fallback.

Frozen code retains the complete ranking chain; ResolveScope derives tenant and principal StorageID, enabledScope gates memory, and semantic matches can grow the lexical pool without mutating caller backing arrays. Migrations were renumbered from 000095/000016 to 003003 in both trees; they add optional halfvec plus scope index and preserve binary vectors on rollback. One concurrency gap remains: SyncVectorColumn reads old blob then updates embedding by item_id alone. A concurrent UpsertItemEmbedding may commit a new model/dims/blob/halfvec before sync overwrites halfvec with the old vector; non-null repair is never selected again. This breaks the stated in-step derived-vector invariant despite normal upsert being transactional.

Source: internal/application/repository/memory_vector.go:SearchItemsByVector; internal/application/repository/memory_vector.go:rankInDatabase; internal/application/repository/memory_vector.go:rankInProcess; internal/application/repository/memory_vector.go:SyncVectorColumn; internal/application/repository/memory.go:UpsertItemEmbedding; internal/application/service/memory/scope.go:ResolveScope; internal/application/service/memory/service.go:enabledScope; internal/application/service/memory/recall_trace.go:selectRecallWithTrace; internal/application/service/memory/extract.go:relevantExisting; internal/application/service/memory/consolidate.go:reviewStore; migrations/versioned/003003_memory_vector_search.up.sql; migrations/versioned/003003_memory_vector_search.down.sql; migrations/sqlite/003003_memory_vector_search.up.sql; migrations/sqlite/003003_memory_vector_search.down.sql.

Limit: B3-03 queues conditional/locked derived-vector synchronization with deterministic interleaving acceptance. No migration/database/model call executed; optional PostgreSQL test remains NOT_RUN. Portable scan caps at 5000, beyond configured normal capacity, and is not literally unlimited.

## skill-installer-ui

### 5bcc43d7 — ALREADY_PRESENT

refactor(frontend): share skill installer model configuration

Read all original five-path diffs, including removed duplicated load/save/change functions in both panels, new composable and all ten behavior tests. Each invocation keeps its own refs; configured installer model wins over last chat model, load/storage failures fall back without writing, save changes model_id while spreading existing config and metadata, and errors propagate to install callers.

Frozen composable remains shared by SandboxSkillsPanel and SkillSettings. Both await persistence before upload/install; panel reset clears its own state. API uses existing agents PUT and OwnedAgentOrAdmin route; UI extraction introduces no permission bypass. Original audit Markdown was later removed, while implementation and tests persist.

Source: frontend/src/composables/useSkillInstallerModel.ts; frontend/src/composables/useSkillInstallerModel.test.ts; frontend/src/components/SandboxSkillsPanel.vue:uploadFile; frontend/src/components/SandboxSkillsPanel.vue:installFromSource; frontend/src/views/settings/SkillSettings.vue:ensureInstallerModelIfNeeded; frontend/src/api/agent/index.ts:updateAgent; internal/router/routes_agent.go.

Limit: Reset does not cancel in-flight load/save, and simultaneous panels still update the same installer agent; these are preserved pre-existing async semantics, not newly claimed race safety. No browser/test/install execution.

## retrieval-maintenance

### 4b0dc3b6 — ALREADY_PRESENT

fix: satisfy revive unused-parameter and gofumpt in #3493 review findings

Complete patch removes unused context parameter only from private collectImageInfoByChunkIDs and formats shared-parent test literals; public closures still capture their context and tenant.

Final public scoped and shared-ID variants still call their respective repository methods through captured ctx; private helper delegates to collectChildEvidence. No tenant filter was removed by this style commit; the shared variant existed before it.

Source: internal/searchutil/imageinfo.go:CollectImageInfoByChunkIDs; internal/searchutil/imageinfo.go:CollectImageInfoByChunkIDsOnly; internal/searchutil/imageinfo.go:collectImageInfoByChunkIDs; internal/application/service/chat_pipeline/merge_parent_shared_test.go.

Limit: Source review limited to this maintenance diff; does not mark original shared retrieval feature reviewed.

## delivery-docs

### 9253b2c1 — ALREADY_PRESENT

fix(frontend): link docs to the public docs site instead of GitHub

Centralizes UI documentation links in docsUrl/DOC_PAGES, updates eleven component/integration/settings consumers and issue template, and adds local page/anchor tests plus editor fixture import. Complete original diff read.

Final helper and active component links remain, models compat/database-migrations anchors exist. Graph custom VITE_KG_GUIDE_URL override is retained. UserMenu intentionally removed public help/GitHub entries in enterprise shell; an unused import remains, but no old GitHub docs behavior needs restoration there.

Source: frontend/src/utils/docsUrl.ts; frontend/src/utils/docsUrl.test.ts; frontend/src/components/UserMenu.vue; frontend/src/components/ModelEditorDialog.vue; frontend/src/components/SandboxConfigEditorDrawer.vue; frontend/src/views/integrations/ApiIntegrationSettings.vue; frontend/src/views/integrations/IntegrationSettingsSection.vue; frontend/src/views/knowledge/settings/GraphSettings.vue; frontend/src/views/settings/ModelSettings.vue; frontend/src/views/settings/SandboxSettings.vue; frontend/src/views/settings/SystemInfo.vue; frontend/src/views/settings/TenantMembers.vue; .github/ISSUE_TEMPLATE/config.yml.

Limit: External site availability and visual navigation NOT_RUN; enterprise menu suppression preserved as a deliberate local difference.

### 9fcc2c67 — ALREADY_PRESENT

fix(dev): propagate dev.sh exit status and pull MinIO from pgsty/minio

Replaces MinIO image source with community pgsty builds in Compose/Helm/docs and removes unconditional final exit 0 from dev.sh. Complete seven-path patch read.

Both Compose MinIO variants and Helm repository use pgsty; final shell case dispatch ends at esac, propagating the selected function exit status. This supersedes earlier quay.io image fixes without modifying secrets, ports or storage mounts.

Source: scripts/dev.sh:case CMD; docker-compose.yml; docker-compose.dev.yml; helm/values.yaml; website-docs/01-getting-started/02-installation.md; website-docs/01-getting-started/05-troubleshooting.md; website-docs/06-development/01-dev-guide.md.

Limit: Registry availability/provenance and image digest acceptance were not verified; no pull/deploy.

### 3a8ce97c — ALREADY_PRESENT

fix(docker): pull MinIO image from quay.io

Changes four Compose MinIO images from Docker Hub to quay.io and updates development guide. Read complete patch.

Final images use the later pgsty successor; the intent is retained as a subsequent registry migration, not literal equality with obsolete quay.io tags.

Source: docker-compose.yml; docker-compose.dev.yml; website-docs/06-development/01-dev-guide.md.

Limit: No registry network verification.

### 8783a993 — ALREADY_PRESENT

fix(helm): point the MinIO image at quay.io

Single Helm image repository change from minio/minio to quay.io/minio/minio; no chart value or secret behavior change.

Final optional MinIO remains disabled by default and repository is successor pgsty/minio. No reintroduction of an obsolete image source needed.

Source: helm/values.yaml:minio.image.repository.

Limit: Source only; runtime not run.

### 2c5f90b7 — ALREADY_PRESENT

chore: remove empty root package-lock.json

Deletes the six-line root npm lock with empty packages, not an application dependency lock. Complete original deletion read.

Root package-lock.json is absent; website-docs and frontend own their package configuration/locks. No runtime code or dependency version change in this commit.

Source: package-lock.json.

Limit: No installation executed.

### 2514e424 — ALREADY_PRESENT

docs: remove unsupported Homebrew installation guidance

Removes unsupported Homebrew distribution table, formula/install/service commands and architecture references across installation/overview/CLI docs. Complete three-file patch read.

Final target docs have no Homebrew/Formula references and preserve source-build/Compose/Helm/Lite guidance. No packaging implementation is introduced by this documentation deletion.

Source: website-docs/01-getting-started/02-installation.md; website-docs/02-architecture/01-overview.md; website-docs/05-clients/02-cli.md.

Limit: Source only; runtime not run.

### 9cab2268 — ALREADY_PRESENT

docs: extract active tenant ID in the API quickstart

Quickstart captures one login response, extracts token and active_tenant.id for API-key creation, and states Bash/curl/jq and joined-workspace prerequisites. Complete patch read.

Final quickstart retains those exact steps and Owner requirement; it does not infer tenant ID from home tenant or ask readers to alter authentication state.

Source: website-docs/01-getting-started/03-quickstart.md; internal/application/service/user.go.

Limit: No curl commands executed; shell sample assumes a successful login and does not programmatically reject jq null.

### d9444683 — ALREADY_PRESENT

docs(dev): 补充 Swagger 容器访问与空白页排查步骤 (#3620)

Documents backend Swagger endpoint, release-mode guard, Compose environment recreation, backend-port distinction and blank-page troubleshooting. Complete two-file patch read.

Final router registers Swagger only outside gin.ReleaseMode, Compose defaults GIN_MODE to release, and frontend/Vite do not provide the stated Swagger proxy. Guide keeps debug as explicit temporary development setting.

Source: website-docs/04-api/01-api-overview.md; website-docs/06-development/01-dev-guide.md; internal/router/router.go:NewRouter; docker-compose.yml; frontend/nginx.conf; frontend/vite.config.ts.

Limit: No server/container started and no external URL verification performed.

### d5efe5ce — ALREADY_PRESENT

feat(website): add WeChat and Tencent Cloud usage options (#3314)

Adds WeChat/Tencent cloud promotion cards, static brand binaries, three-column desktop/one-column mobile CSS and anchor CTA. Complete text patch and binary path changes read.

Final homepage still contains both external options and self-deployment card; assets moved under public/docs/_home/brands and paths use homeAssets prefix. This is an isolated public upstream marketing site; not evidence of enterprise app integration or an invitation to copy external promotion into enterprise navigation.

Source: website-docs/homepage/app/page.tsx; website-docs/homepage/app/home.module.css; website-docs/homepage/BRAND-ASSETS.md; website-docs/homepage/public/docs/_home/brands/wechat-dialog.png; website-docs/homepage/public/docs/_home/brands/tencent-cloud.ico.

Limit: Binary visuals and external destination availability not rendered/verified; no product behavior claimed.

### 0c6b30cf — ALREADY_PRESENT

fix(docs): spawn nested npm through Node on Windows

Nested npm runs through process.execPath and npm_execpath without shell invocation; missing npm context and spawn errors fail explicitly. Complete original patch read.

Final build-site run helper retains array arguments, cwd and inherited stdio, checks error/status, and website-docs/package.json invokes it through npm build. No build executed.

Source: website-docs/scripts/build-site.mjs:run; website-docs/package.json.

Limit: Direct node scripts/build-site.mjs intentionally requires npm_execpath; Windows packaging acceptance NOT_RUN.

### b6b32c24 — ALREADY_PRESENT

test(website-docs): update integration test for the v0.8.2 header and release gallery

Updates documentation integration expectations for version nav item and last release-gallery link leading to chat-experience article. Complete patch read.

Final SiteHeader has version link; homepage releaseSlides and integration test target 18-chat-experience and its heading. This is test expectation maintenance; no runtime new feature.

Source: website-docs/scripts/test-integration.mjs; website-docs/.vitepress/theme/SiteHeader.vue; website-docs/homepage/app/page.tsx; website-docs/03-features/18-chat-experience.md.

Limit: No browser launched and no visual acceptance claimed.

## test-lifecycle

### 10973ed3 — ALREADY_PRESENT

test: isolate fork reset Git environment

isolatedGitEnv removes inherited GIT_* before supplying isolated config and author values; original test explicitly poisons GIT_DIR/worktree/index to protect the actual repository. Complete test and audit-document diff read.

Helper persists and is used by splitGitDirs in workspace_git_layout_test; reset/prune test moved to split Git layout and commands use isolated env. Original single-layout test is superseded, not evidence that fork protection vanished. The original docs/code-slimming-audit.md is absent from the frozen tree; its deletion does not remove the active test helper.

Source: internal/application/service/fork_bootstrapper_test.go:isolatedGitEnv; internal/application/service/workspace_git_layout_test.go:splitGitDirs; internal/application/service/workspace_git_layout_test.go:runWorkspaceGitScript; docs/code-slimming-audit.md.

Limit: No git reset/test helper executed.

### ac4dd597 — ALREADY_PRESENT

test(mcp): stabilize concurrent policy updates on SQLite

Approval repository test uses unique UUID shared-memory SQLite DSN, cleanup close, one DB connection and simultaneous caller start. Read full original patch and final test file.

Concurrent patches still preserve separate enabled/require_approval columns; test pool matches production SQLite SetMaxOpenConns(1) in container. No production policy relaxation.

Source: internal/application/repository/mcp_tool_approval_repository_test.go:newMCPToolApprovalTestRepo; internal/container/container.go.

Limit: PostgreSQL concurrent behavior is not established by a serialized SQLite pool; tests NOT_RUN.

### 0b463e45 — ALREADY_PRESENT

test(skills): wait for the host install to release its lock before asserting

Fake host tree counts held locks with WaitGroup; test helpers wait for ready/failed or deleted row and then actual unlock, covering tail prune/unbind operations. Read complete patch including all changed callers.

Final host test helpers retain held.Add/Done, two-second bounded wait and each updated call. This addresses the test fixture observation race; no production lock semantics changed.

Source: internal/application/service/tenant_skill_host_test.go:waitHostInstallDone; internal/application/service/tenant_skill_host_test.go:waitHostSkillUnlocked; internal/application/service/tenant_skill_host_test.go:waitRemoveDone.

Limit: Race detector NOT_RUN.

### fc7f37da — ALREADY_PRESENT

fix(skills): stop racing background install in retry tests

Retry tests stop asserting transient installing immediately after enqueue; wait for ready plus nonempty installed snapshot and cleared error/install timestamp. Complete helper and four caller diffs read.

waitBackgroundInstallReady and all corrected retry/repair/removal cases persist. A real new snapshot distinguishes retry from skip; readiness remains fixture evidence only.

Source: internal/application/service/tenant_skill_install_test.go:waitBackgroundInstallReady.

Limit: Does not establish host post-ready tail completion; separate host wait addresses that.

### 110134f1 — ALREADY_PRESENT

test(im): close the lifecycle test database and keep its name unique (#3433)

IM lifecycle fixture adds atomic sequence in memory DB name and registers connection cleanup before later service cleanup. New tests cover parallel fixtures, repeated helper calls and connection closed after subtest. Complete patch and final helper/tests read.

Final helper retains name isolation and LIFO cleanup contract; no production schema or channel permission changes.

Source: internal/im/service_lifecycle_test.go:newLifecycleTestDB.

Limit: Tests were read, not run.

## auth-lifecycle

### c591f16d — ALREADY_PRESENT

refactor(system): drop idempotent flag from create-user response body

Removes idempotent from create-user response type, Swagger and tests but retains audit noop metadata and HTTP 200 existing-user / 201 created distinction. Complete seven-file diff read.

CreateSystemUserResponse still contains only user and optional generated_password; handler duplicate branch returns no generated password; generated secret is only returned on fresh creation. This is a response-shape simplification, not a mutation on duplicate identity.

Source: internal/handler/system.go:CreateSystemUserResponse; internal/handler/system.go:CreateSystemUser; internal/handler/system_user_create_test.go; docs/swagger.json; docs/swagger.yaml; docs/docs.go.

Limit: SPA status-code visibility is not restored by this patch; no browser/admin provisioning acceptance.

### 2ec17746 — ALREADY_PRESENT

fix(auth): 令牌写入失败不再当成登录成功，查询失败不再谎称已撤销

Both token inserts now propagate failure and return empty tokens; lookup failures retain their cause rather than claiming revocation. Original tests explicitly cover access-write/refresh-write errors, login response, persisted success, infrastructure lookup errors and real revocation.

generateTokensForTenant keeps the checked fallback; current transactional token-pair branches precede it. ValidateToken and RefreshToken still split lookup failure from absent/revoked records. Login consumers check issuance errors. This improves truthful failure handling without bypassing token type, membership or signature checks.

Source: internal/application/service/user.go:generateTokensForTenant; internal/application/service/user.go:ValidateToken; internal/application/service/user.go:RefreshToken; internal/application/service/user_token_persistence_test.go.

Limit: Non-transactional fallback can leave an undisclosed access row when the second insert fails; it returns no pair. No SID/OA/login runtime acceptance claimed.

## knowledge-lifecycle

### 55ec13ac — ALREADY_PRESENT

fix(knowledge): stop deleting rows from blocking duplicate uploads

Duplicate query excludes both failed and deleting rows, retaining tenant and KB filters; original matrix tests cover hash and filename/size branches for five parse states.

Final CheckKnowledgeExists retains NOT IN failed/deleting and file-type/source identity filters. This allows a replacement upload while the old ID is asynchronously deleted; it does not deduplicate concurrent new creates transactionally.

Source: internal/application/repository/knowledge.go:CheckKnowledgeExists; internal/application/repository/knowledge_duplicate_test.go.

Limit: Concurrent first-time upload uniqueness is outside this patch.

### c8ebb9ed — PARTIAL

fix(knowledge): recover stranded deleting rows and align the KB count (#3367)

Count excludes deleting rows; housekeeping attempts to fail old deleting rows only if no live batch-delete task exists. Original tests cover stale/fresh/queued/nil-inspector/error stubs and batch payload matcher.

Count and sweep exist, but production HasQueuedDeleteTasksForKnowledge calls queueStateHasMatch, which logs a backend error and returns false. The wrapper therefore returns false,nil and sweep may mark a live deletion failed during a queue probe outage; fakeTaskInspector error tests bypass this adapter. Actual final caller/callee bodies confirm the mismatch.

Source: internal/application/repository/knowledge.go:CountKnowledgeByKnowledgeBaseID; internal/application/service/knowledge_housekeeping.go:runSweep; internal/router/task_inspector.go:HasQueuedDeleteTasksForKnowledge; internal/router/task_inspector.go:queueStateHasMatch; internal/types/interfaces/task_inspector.go.

Limit: Confirmed source-level contract defect; queue outage reproduction NOT_RUN. Queue B3-01 separately, do not block audit.

### 079e96ae — PARTIAL

fix(knowledge): make in-place file replacement race-safe

Adds dequeue, pending/disabled atomic column set, ambiguous-write readback, stale payload checks, and repeated source comparisons around parsing/chunk/index stages. Original tests pre-change source before calling guard; they do not interleave a replacement between read and write.

isKnowledgeSourceReplaced returns false on lookup errors; updateKnowledgeUnlessSourceReplaced reads then calls repo.UpdateKnowledge, which uses Save without expected file_path in its predicate. Schedule: worker reads old path, replacement commits new path and deletes old blob, worker Save restores old path. Chunk guards have analogous gaps; source update/rollback is ID-only absent exact-document scope and has no generation compare. This is a static interleaving finding, not an executed race test.

Source: internal/application/service/knowledge.go:isKnowledgeSourceReplaced; internal/application/service/knowledge.go:updateKnowledgeUnlessSourceReplaced; internal/application/repository/knowledge.go:UpdateKnowledge; internal/application/service/knowledge_process.go:processChunks; internal/application/service/knowledge_process.go:ProcessDocument; internal/application/service/knowledge_replace.go:ReplaceKnowledgeFile.

Limit: B3-02: atomic expected-source/generation writes and fail-closed read errors; preserve existing exact-document/KB write boundaries.

### 419ff250 — PARTIAL

feat(knowledge): add in-place file replacement primitive

Introduces same-ID file replacement: validate KB write and format, save new blob, update source, reparse, then delete old blob; on failure restore old source and keep any blob that may still be referenced. Read full original implementation, interface and all tests.

Final path adds ValidateKnowledgeReparse, JSON/Office guards, Feishu staging restriction, pending/disabled transition, cancellation-independent compensation and backend-specific old-file resolution. Primitive is present but shares the non-atomic source update/rollback and stale-worker race discussed for 079e96ae. No claim of complete atomic replacement.

Source: internal/application/service/knowledge_replace.go:ReplaceKnowledgeFile; internal/application/service/knowledge_replace.go:discardReplacementFile; internal/application/service/knowledge_write.go:loadKnowledgeWrite; internal/application/repository/knowledge.go:UpdateKnowledgeColumns.

Limit: B3-02 covers atomic generation ownership and conditional rollback; no replacement performed.

### d8126455 — ALREADY_PRESENT

fix(knowledge): allow XMind files in knowledge imports

Adds xmind to supported import extensions and lowercase/uppercase tests in both filename and extension entry points. Full original patch read.

Final allowlist retains xmind; builtin DocReader registry routes to XMindParser, whose archive content is bounded and rejects encrypted/missing content. This is import admission plus existing parser binding, not broad support for every IM-specific allowlist.

Source: internal/application/service/knowledge_util.go:supportedImportFileExtensions; docreader/parser/registry.py; docreader/parser/xmind_parser.py.

Limit: No actual archive parsed in this audit.

### 5f1b7a2b — ALREADY_PRESENT

style: trim the comments added in this branch to the repo's cap

Entire original patch trims comments around missingStageStatusFunc and four span tests; expressions, statements and expectations are untouched.

Final handler and tests retain the stage failure dependency explanation in concise comments. This commit adds no new stage-state behavior and must not be counted as a separate feature implementation.

Source: internal/handler/knowledge.go:missingStageStatusFunc; internal/handler/knowledge_spans_test.go.

Limit: Source only; runtime not run.

## storage

### e5a301ed — ALREADY_PRESENT

fix(files): accept canonical storage:// paths in bare provider services (#3166)

Raw object providers unwrap canonical storage://backend/provider://path before their existing scheme/bucket/key parsing. Read all seven parser edits and complete test matrix, including foreign-bucket S3, resource handle and foreign-provider COS rejection.

storageBackendInnerPath remains used in S3/MinIO/OSS/KS3/TOS/OBS/COS. Scoped service unwrap checks its backend identity before delegating, while raw providers retain existing parser semantics and SafeObjectKey at operation sites. The change fixes representation compatibility rather than granting arbitrary backend selection.

Source: internal/application/service/file/backend_scoped.go:storageBackendInnerPath; internal/application/service/file/s3.go:parseS3FilePath; internal/application/service/file/minio.go:parseMinioFilePath; internal/application/service/file/obs.go:parseObsFilePath; internal/application/service/file/cos.go:parseCosObjectName; internal/application/service/file/oss.go:parseOssFilePath; internal/application/service/file/tos.go:parseTOSFilePath; internal/application/service/file/ks3.go:parseKS3FilePath.

Limit: OBS legacy passthrough and driver-specific bucket policies are unchanged; do not treat normalization as an access check.

### 22404e92 — ALREADY_PRESENT

style(files): wrap long test case to satisfy lll

Complete patch only reformats the legacy-URL test tuple across lines; test strings and expectations remain identical.

Final canonical_path_parse_test retains the multiline tuple and real parsing cases. No production behavior or dependency change.

Source: internal/application/service/file/canonical_path_parse_test.go:TestStorageBackendInnerPath.

Limit: Source only; runtime not run.

### a5bdf82a — ALREADY_PRESENT

fix(storage): let object storage transfers outlive 30 seconds (#3368)

Remove whole-request 30-second timeout from COS/KS3/OBS/OSS/S3; use bounded setup, handshake and header wait plus caller deadline or 30-minute fallback. GET retains cancellation until reader Close; KS3 operations switch to context-aware SDK methods; only missing bucket triggers create. Original complete diff and helper/client regression tests read.

All five drivers retain shared objectStorageHTTPClient and per-transfer context calls. BoundReader cancels at Close, failures cancel immediately, and container local-image resolver sets a 60-second deadline. Setup contexts get independent 30-second budgets; transfer does not overwrite a caller deadline. OBS constructor still warns rather than fails for probe errors, an existing behavior outside the timeout purpose.

Source: internal/application/service/file/object_storage_http.go; internal/application/service/file/cos.go; internal/application/service/file/ks3.go; internal/application/service/file/obs.go; internal/application/service/file/oss.go; internal/application/service/file/s3.go; internal/container/container.go:registerChatLocalImageResolver.

Limit: A caller must close GET bodies; an already longer caller deadline is retained. Live large-transfer acceptance NOT_RUN.

### bcfb6dfc — ALREADY_PRESENT

fix(storage): keep the SSRF redirect policy on the KS3 client (#3440)

KS3 SDK construction mutates CheckRedirect; save the safe policy before construction and restore afterwards. Original test invokes the resulting policy to reject loopback and strip cross-host Authorization.

newKS3Client still restores policy from objectStorageHTTPClient; utils now additionally rejects cross-origin body replay and validates each outgoing target through SSRFValidatingRoundTripper. Endpoint and dial validation remain, rather than replacing SSRF protection with a longer timeout.

Source: internal/application/service/file/ks3.go:newKS3Client; internal/application/service/file/object_storage_http.go:objectStorageHTTPClient; internal/utils/security.go:newSSRFCheckRedirectWithResolver; internal/utils/security.go:SSRFValidatingRoundTripper.RoundTrip.

Limit: No live KS3/DNS request performed.

### cab16dca — ALREADY_PRESENT

fix(storage): strip storage-backend scope in local provider path normalization (#2979)

Strip backend scope before raw local normalization, accepting cleaned single-slash forms, so delete does not silently address a nonexistent path containing storage:. Original full patch and four path tests read.

normalizePathForBase retains storage/local scheme trimming; GetFile/DeleteFile still call SafePathUnderBase after normalization. Backend-scoped wrapper independently rejects a mismatched backend ID; raw driver is a compatibility parser and not a tenant authorization boundary.

Source: internal/application/service/file/local.go:trimStorageScope; internal/application/service/file/local.go:normalizePathForBase; internal/application/service/file/local.go:GetFile; internal/application/service/file/local.go:DeleteFile; internal/application/service/file/backend_scoped.go:unwrap.

Limit: Raw CopyFile checks provider scheme before normalization and does not accept a storage:// wrapper directly; correctly scoped copy passes through unwrap. No new cross-backend authorization inferred.

### bca3a9f4 — ALREADY_PRESENT

fix(storage): use virtual-hosted addressing for OBS bucket requests (#3273)

OBS domain endpoints use virtual-hosted style and BaseEndpoint without HostnameImmutable; IP endpoints keep path style. GetFileURL mirrors addressing and preserves port/proxy/http passthrough. Read full original SDK transport-capture and URL regression tests.

obsS3Options remains shared by constructor/connectivity and uses the later transfer-safe SSRF client. URL construction prefixes bucket only on domain endpoints; keys stay in path. Both domain and IP requests are covered in test source, beyond simply checking the UsePathStyle flag.

Source: internal/application/service/file/obs.go:obsUsePathStyle; internal/application/service/file/obs.go:obsS3Options; internal/application/service/file/obs.go:GetFileURL; internal/application/service/file/obs_test.go.

Limit: No Huawei Cloud network acceptance; malformed endpoints must still pass constructor SSRF validation.

## stream-clients

### 1b360305 — ALREADY_PRESENT

perf(chat): replay a stored stream a segment at a time

Coalesce only consecutive unfinished delta events with same ID/type; concatenate content, last timestamp, copied data-map union. Done/type/segment boundaries remain separate. Read original algorithm, call-site and all 214 test lines.

ContinueStream validates session/message before retrieving events, coalesces replay only and keeps currentOffset from raw storage; live polling uses original event offsets. Resource holdback rewriter spans replay/live boundary. The stored map is copied only when changed.

Source: internal/handler/session/continue_stream_coalesce.go:coalesceReplayEvents; internal/handler/session/stream.go:ContinueStream; internal/handler/session/continue_stream_coalesce_test.go.

Limit: No runtime throughput or browser replay measurement; merged segment size is not separately capped.

### 2c6ae0c2 — ALREADY_PRESENT

fix(session): reject invalid QA queries before session lookup (#3477)

Checks query syntax and nonblank text before owned session lookup while permitting frontend-code discussion in agent mode; ValidateInput still layers XSS-pattern check on syntax. Complete original patch and two-endpoint validation matrix read.

Final parseQARequest retains ordering and original nonblank query text; later upload-only handling allows blank text only when inline uploads yield a localized fallback question. Client image URLs are stripped before processing. No arbitrary script execution is authorized by accepting conversation text.

Source: internal/handler/session/qa.go:parseQARequest; internal/handler/session/qa.go:uploadOnlyQuery; internal/utils/security.go:ValidateInputSyntax; internal/utils/security.go:ValidateInput.

Limit: No live query/model request; upload-only successor behavior is recorded rather than incorrectly requiring the old blanket empty rejection.

### 273db881 — ALREADY_PRESENT

fix(mcp): assemble multiline SSE events before parsing

Python MCP shared consumer assembles data lines until blank frame, removes at most one space, ignores comments/metadata, discards unterminated EOF data and caps accumulated data at 8 MiB. Read complete patch, all SSE tests and final consumer/callers.

chat/agent_chat both invoke _consume_sse_stream with current auth headers; frame reset, server error propagation and response context-manager close remain. The new cap applies to assembled frame data, not total answer/debug events or requests.iter_lines pre-line buffering.

Source: mcp-server/weknora_mcp_server.py:_consume_sse_stream; mcp-server/weknora_mcp_server.py:chat; mcp-server/weknora_mcp_server.py:agent_chat; mcp-server/test_chat_sse.py.

Limit: No HTTP server/test execution; one unbounded wire line can be buffered by requests before frame-cap check, so do not claim whole transport memory bounded.

### 1ef38fdb — ALREADY_PRESENT

feat(mcp): pass fileName and folder filters to knowledge APIs

Adds optional upload fileName multipart field and list folder_path/folder_scope query passthrough in client and MCP tool signatures. None versus empty folder distinguishes no filter from root. Read complete patch and client tests.

Final Python wrappers retain forwarding; Go CreateKnowledgeFromFile reads fileName and list handler uses GetQuery to preserve empty root. Backend remains responsible for folder normalization and KB permission checks; client changes do not bypass them.

Source: mcp-server/weknora_mcp_server.py:create_knowledge_from_file; mcp-server/weknora_mcp_server.py:list_knowledge; internal/handler/knowledge.go:CreateKnowledgeFromFile; internal/handler/knowledge.go:ListKnowledge.

Limit: Mocked Python tests cover client serialization, not end-to-end backend authorization; NOT_RUN.

## im-lifecycle

### b23ae055 — ALREADY_PRESENT

fix(im): finalize replies after agent QA returns (#3261)

Extends returned-AgentQA fallback completion to runQA, matching streaming path, while preserving asynchronous KnowledgeQA. Read complete added qa_exit_test matrix: no events, completion-only, partial/final answer, errors, held Complete-before-error, pending events and cancellation.

Both final consumers closeComplete/closeDone only in the agent-return defer or error/terminal event paths; Complete handler retains final answer but does not alone close done. Mutex-protected error is read for finalization. No IM authentication/routing change.

Source: internal/im/service.go:runQA; internal/im/service.go:handleMessageStream; internal/im/qa_exit_test.go.

Limit: Source-level lifecycle acceptance only; platforms and cancellation timing NOT_RUN.

### e07e782b — ALREADY_PRESENT

fix(im): preserve errors emitted after agent completion

Removes closeDone from AgentComplete so an error emitted while AgentQA unwinds is collected. Original producer-return synctest waits on a controlled release and proves Complete alone must not cancel producer.

Final EventAgentComplete only closes completeDone; AgentQA return defer closes done after synchronous error events. Engine.Execute emits errors after executeLoop completion defer, matching the repaired ordering. Tests preserve cancellation, terminal answer and asynchronous KnowledgeQA cases.

Source: internal/im/service.go:handleMessageStream; internal/agent/engine.go:Execute; internal/im/stream_exit_test.go:TestHandleMessageStreamCompletionWaitsForProducerReturn.

Limit: This does not prove every hypothetical terminal-Answer-Done/Complete/error permutation; no synthetic or platform acceptance executed.

### ffe1d730 — ALREADY_PRESENT

fix(im): stop streaming when agent execution completes

Original stream path closes on Complete and also closes on AgentQA return as fallback, avoiding hangs when no terminal answer arrives; KnowledgeQA asynchronous return must not end its stream. Read complete original 371-line tests and successor edits.

The unsafe early Complete close was deliberately removed by e07e782b; final streaming and nonstream consumers close fallback on AgentQA return, preserve completion data and keep KnowledgeQA alive. Thus presence is established through the corrected chain, not the original premature-close line.

Source: internal/im/service.go:handleMessageStream; internal/im/service.go:runQA; internal/im/stream_exit_test.go; internal/im/qa_exit_test.go.

Limit: Runtime/event ordering NOT_RUN; final-answer Done and Complete are still separate event signals.

### 98e21684 — ALREADY_PRESENT

fix(im): recover stale Yunzhijia WebSocket connections

Adds six-hour forced connection rotation, health timestamps/counters and control-frame metadata/ACK handling; channel ID reaches constructor. Read full diff, final Start/connect/read/heartbeat/stop and parser, plus max-age and ACK regression tests.

Factory derives/validates WebSocket URL and supplies Stop plus cancel; client uses safeDialContext, proxy disabled, handshake/read/frame/queue limits and bounded reconnect delay. Max-age timer closes only the connection it was given and connection-scoped cancellation ends its helper goroutines; message processing remains ordered.

Source: internal/im/yunzhijia/factory.go:NewFactory; internal/im/yunzhijia/websocket.go:Start; internal/im/yunzhijia/websocket.go:connectAndRun; internal/im/yunzhijia/websocket.go:maxConnectionAgeLoop; internal/im/yunzhijia/websocket.go:parseWebSocketFrame.

Limit: No Yunzhijia connection or six-hour soak; only frame metadata is logged by new logFrame, not business content.

## request-boundaries

### 6057a810 — ALREADY_PRESENT

fix(middleware): stop buffering whole request bodies in the access log (#3927)

The logger consumes at most 10 KiB plus one byte instead of all request bytes and replays consumed prefix plus unread original body. Original body Closer is retained; route MaxBytesReader continues to observe the full body. Read all original regression tests and patch.

readRequestBody preserves the limited peek/replayedBody mechanism; final code further restricts logging to JSON and skips evaluation/private payload routes. Logger remains before auth; the bounded peek matters before route caps are installed.

Source: internal/middleware/logger.go:readRequestBody; internal/middleware/logger.go:Logger; internal/router/router.go:NewRouter.

Limit: This bounds the logger peek, not the eventual route allocation or total request duration; source-only.

### d1691cbc — ALREADY_PRESENT

fix(upload): clean multipart temporary files

Request-wide defer removes standard-library multipart spill files after handlers, including unwinding; it does not delete persisted business objects. Original 2 MiB/one-byte-memory-threshold test checks disk spill and cleanup.

MultipartFormCleanup is registered immediately after gin.New, before Recovery and routes, and defers Request.MultipartForm.RemoveAll only when parsed. Existing synchronous SaveFile copies uploads before the request returns.

Source: internal/middleware/multipart_cleanup.go:MultipartFormCleanup; internal/router/router.go:NewRouter; internal/application/service/file/local.go:SaveFile.

Limit: Only the original success/spill test exists in this patch; panic/error variants are supported by defer semantics but were not executed.

## Uncompleted commits — do not count

- 647848f3954dae34473b8a8d0e0eef5e0fb3a58e — fix(agent): improve web search and persistent page reading (#3086)
- 694f0413ddc395a93673ebef629b5dcabea5af90 — refactor(agent): discover and invoke MCP tools on demand
- 85b76d1a3012df37377065aaad21eff1578b6506 — feat(mcp)!: persist tool catalogs and add guided configuration (#3118)
- 73462de222d6ca0b2db65bfacb37b66f839c7740 — feat(mcp)!: streamline setup and use short routing handles
- b60351f86128d22bfa998b13989530917d32ef2b — fix(agent): prevent MCP answers from citing unrelated KB sources (#3144)
- 7a98a8e3de5a9aa85c8f1fa6b02772986cb435d0 — feat(browser): polish connection settings, open tasks in a new window, and streamline prompts (#3193)
- fbad5b3730f382140a43f715fbf4cb235c7848b1 — fix: improve model editor connection tests and save flow
- d7ccd5ba517cc3968e6d5000a2ab0f4b51ef1dda — fix: align client sessions and integration request handling (#3305)
- bfa7f0ed696765791dacc24e8a6e9a21dac0c620 — refactor(frontend): remove unused components and share tag selection logic
- 42e61639819d934fea837d3849c7d0a8020c9cb9 — feat(session): fork conversations from a historical user message (#3304)
- 5780cb0a71b114f57fc66f5683b9149cd672ab4c — fix(sandbox): separate file access from artifact publishing (#3356)
- 5574ebc0118e862ee1519d3700b8e73eb5b13c5b — feat(knowledge): derive knowledge base descriptions from document profiles (#3370)
- 6db8fdd60172449839f128928a2303f652a253b2 — feat(artifacts): artifacts library page backed by a message_artifacts table (#3384)
- 62f7da5eea3c52fd1887bdb0ef114562ce924a98 — feat(agent): persist compaction checkpoints across turns (#3407)
- eec236b27f9613d264be3a52b74c8f0322aca20c — fix(ui): 优化资源卡片、标签分组与共享空间创建布局
- c40a9dd1940f85d85a59787bd532eb0f290cb176 — refactor(models): rebuild vendor integration on protocol + catalog + vendor layers (#3470)
- 9aa63c866ff4570767110a6c7d3cf477a4ab955b — fix(models): correct four vendor request shapes that contradict the docs (#3489)
- d6c7665cb581908ebdd236b3b53596b97a63464e — refactor(rerank): move the wire formats into protocol packages, and correct the vendor facts (#3488)
- 9030f556f2daaf67d9a1387e26aa01450674b75d — refactor(embedding): move the wire formats into protocol packages, and correct the vendor facts (#3500)
- 4a9aa06274e69f8a12a809210a67f833323c90be — refactor(asr): move the wire format into protocol packages, and cover every vendor whose docs offer ASR (#3503)
- b8f081f03ae4a841777dbb71f47b199b3e3fcca7 — fix(browser): refine connection and preview UI with extension version
- e179f4444592929f9e95be98713883d6c14a7677 — refactor(models): separate provider definitions, model catalogs, and runtime configuration (#3589)
- 02734d74991adb5d55f2eac2f4333e7158c7f621 — feat(chat): add session reasoning controls and polish model configuration
- 967ed097062c61723045ae103b665982728dc572 — feat(models): add system admin model catalog console (#3662)
- 9fc08c2079d89173c17c61356dee3838772931c5 — feat(retrieval): unify rerank across search APIs and expose diagnostics (#3675)
- 1bf717a54d4413e0e5cfe5e2b7ff008489b97c04 — feat(chat): open cited documents at the cited passage (#3700)
- 745a22d066cab0dc555372a7510c017c5ddb9c6a — refactor(frontend): drop TTL resource caches and remove duplicate startup requests (#3562)
- c91a8d11f8eaa1370970355019a001a36e993117 — feat(plugin): plugin system foundation — builtin plugins, config schemas and workspace switches (#3711)
- ed63e35cc7d49856c562b9f519534cba6d6b9ee8 — feat(plugin): install declarative plugins — MCP servers, skills and model vendors (#3716)
- 4328ab26a942a3fb9c397dbea57b41ac1074cc46 — feat(plugin): code plugins — extension protocol, Go SDK, plugin host, web search and data source adapters (#3720)
- da4ef68d9d5327dfd236299d882f092943a1a165 — feat(plugin): standalone plugin hosts with Redis discovery (P2 batch 4) (#3725)
- 01222aac8e884f9a14db531072c6074f059beb4a — feat(plugin): dynamic form options, OAuth connections and resource limits (P2 batch 7) (#3729)
- 6c83d7ab479212c136094182a68ac6e238ea370c — revert: take the plugin system back out of main
- 9114e4e4f905be71976a77c684d3f92731e6f9a6 — fix(citations): 修复原文定位、高亮范围与 DocReader 启动失败 (#3794)
- 4f5d475c3eebe47d7c0e921799bfdb8337f6a024 — feat(examples): Jira Cloud plugin with OAuth, dynamic options and a skill (#3730)
- 7c4b5f1bfef709ca27c5d36d252f498786659543 — feat(miniprogram): add zh/en i18n, tab icons, and base library compatibility
- 7e82ee33dcefc398ca455775700bdf8730054aa5 — docs(misc): add intro video source
