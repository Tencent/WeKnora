# Batch 3 continuation: 60/90 eligible source records

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. No production source, formal inventory/matrix, server, database or model API was changed or executed. No commit, PR or deployment was created.

Count reconciliation: inherited HANDOFF=49, materialized fragment/completed=53, handwritten notes=58. The five unrendered notes were excluded until independently reading their complete original text diffs (binary icon additions by path/size metadata), final implementations and relevant callers/boundaries. The continuation completed those five and two additional commits. Therefore the deliverable retains 53 inherited records and adds seven verified continuations: 60 eligible, 30 unfinished. Inherited 53 records retain prior authorship; they are not 53 new reviews in this continuation.

The original 53 detailed module notes remain at `E:\AIData\orca\WeKnora\kh-closeout-audit-3\docs\development\upstream-v091-integration\closeout-batch-3\module-report.md`; original patches remain in that directory's `patches/` without a second copy. Absolute patch pointers in the native fragment resolve there. The coordinator can copy/rebase those pointers when publishing the batch. The historical inventory baseline remains separate from the frozen review SHA.

The inherited development queue has three findings: deletion-queue probe failure propagation, atomic document source-generation ownership, conditional memory derived-vector synchronization. No fix is implemented by this audit. No additional proven development gap was added by the seven continuations.

Three inherited source anchors deliberately have no symbol/line location: `scripts/dev.sh:case CMD` is a loose textual case-dispatch locator, and the deleted root `package-lock.json` and `docs/code-slimming-audit.md` are explicitly explained absences. These do not imply successful runtime checks. All continuation anchors resolve to the frozen tree.

Validation checks source pin, exact assignment partition, canonical original patch provenance, original changed-path coverage and final anchors. Provenance hashes supplement semantic notes and are not used as the equivalence conclusion. Product tests, PostgreSQL, browser, race, model calls and deployments: **NOT_RUN**.

## 9fc08c2079d89173c17c61356dee3838772931c5 — ALREADY_PRESENT

Read the complete 40-path original patch, including SDK additions, both API handlers and services, chat pipeline, agent tool, shared ranking/passage/MMR implementation, deleted/replaced tests, fixture interface adjustments and all three API documentation edits. A single model call now supplies scores for threshold degradation and top-one fallback; model passages include title except FAQ, cleaned code/math-preserving bodies, OCR/captions and generated questions. Scored copies preserve input rows. Hybrid defaults to raw recall unless a rerank object is supplied; knowledge-search defaults to tenant rerank with optional recall and rerank overrides, and both expose outcome/model/threshold diagnostics.

Frozen bb8431d9 retains the common reranking stage and active four caller paths. Request model IDs resolve in the caller tenant through active-model GetModelByID; hybrid shared-KB reads execute in the owner context but restore caller tenant for model resolution. API handlers retain KB and per-key target authorization and reject negative or over-limit result counts; top_k is bounded. Final code additionally bounds model candidate pools, fits vendor passage size, diversifies parent families, preserves FAQ preboost tie order and allows exact keyword hits to be ordered without semantic threshold erasure. Hybrid results are refreshed after the model call at scored content revisions, including skip-enrichment requests; exact-document fences and published-read bundles reject stale document authority. Chat pipeline now degrades unavailable model initialization to retrieval order, correcting the original call-stage mismatch. Knowledge-search propagates partial-read diagnostics. No migration was introduced.

Source: internal/reranking/rerank.go:Rerank; internal/reranking/rerank.go:applyThreshold; internal/reranking/rerank.go:topParentDiverseByScore; internal/reranking/passage.go:ModelPassage; internal/reranking/mmr.go:SelectMMR; internal/application/service/knowledgebase_search_rerank.go:resolveRerankModelID; internal/application/service/knowledgebase_search_rerank.go:hybridSearchWithRerank; internal/application/service/knowledgebase_search_rerank.go:refreshRerankedResults; internal/application/service/session_knowledge_qa.go:SearchKnowledge; internal/application/service/chat_pipeline/rerank.go:OnEvent; internal/agent/tools/search_knowledge.go:rerankResults; internal/handler/session/qa.go:knowledgeSearchOptions; internal/handler/knowledgebase.go:HybridSearch; internal/application/service/model.go:GetModelByID; internal/types/rerank.go:Validate.

Limits: SOURCE_ONLY; no tests, model calls, database or server access. Rerank relevance and answer/citation quality require business A/B. Model failure fallback is intentionally different from a successful all-below-threshold result. Diagnostics count scored primary rows in hybrid while enrichment can add context rows. Existing model-error diagnostics contain provider error text; this audit does not certify secret redaction for every third-party adapter. Successor enhancements referenced here do not mark their source commits reviewed.

## b8f081f03ae4a841777dbb71f47b199b3e3fcca7 — ALREADY_PRESENT

Read all 14 original file diffs: five locale additions, preview and connection/settings presentation, browser fixture assertions, server version relay and local/cluster/reconnect tests. Preview uses source-image aspect ratio rather than fixed crop, compact status/actions and a responsive PiP/handoff layout. The extension handshake supplies a bounded trimmed version string; manager publishes it only after handshake succeeds, resets on disconnect/new attach and clears it when durable authorization or lease is invalid. Account resolves the live owner across replicas. Extension downloads add no-store and a frontend timestamp.

Frozen manager, Account/GetStatus, relayHandshake and download headers retain the complete version/connection lifecycle. Final connection UI intentionally has later enterprise styling, a minimum-version advisory and both Chrome/Edge store links while retaining authenticated configured-package download, cache busting, revocation and pairing controls. Preview still uses intrinsic image dimensions with PiP object-fit, text-only status/error binding and busy/revision/abort guards. browserPageAddress admits HTTP(S) only and strips credentials/query/fragment before display. API handlers derive tenant/user scope from authenticated context and require owned sessions for per-task actions; version is presentation metadata and grants no capability. User instructions remain bounded preferences with existing save/load guards; no migration.

Source: internal/browserskill/manager.go:relayHandshake; internal/browserskill/manager.go:disconnectDeviceLocked; internal/browserskill/authorization.go:Account; internal/browserskill/authorization.go:GetStatus; internal/browserskill/authorization.go:DownloadExtension; internal/handler/session/browserskill.go:browserSkillScope; internal/handler/session/browserskill.go:GetOwnedSession; frontend/src/views/chat/components/BrowserTaskPreview.vue:statusLabel; frontend/src/views/settings/BrowserConnectionSettings.vue:extensionOutdated; frontend/src/views/settings/BrowserSearchPreferences.vue; frontend/src/utils/browserToolDisplay.ts:browserPageAddress; internal/browserskill/shared_test.go:TestAccountReportsConnectedExtensionVersion; internal/browserskill/cluster_test.go:TestRequestsRouteToBrowserOwnerAcrossReplicas.

Limits: SOURCE_ONLY; browser fixture, device pairing and race/runtime tests were read, not executed. Extension version is self-reported and not an attestation of executable identity; minimum-version UI advice is not an authorization gate. External store/package compatibility is not verified. This source review does not mark the original larger browser feature commit reviewed.

## fbad5b3730f382140a43f715fbf4cb235c7848b1 — ALREADY_PRESENT

Read complete original nine-file diff, including 325-line deferred-response/parent-persistence tests and all five locale edits. Connection tests use draft values with separately stored edit credentials; revisions invalidate late success/failure even after field revert, close/reopen or dimension edit. Save awaits async parent callback, blocks duplicate save/cancel/overlay/Escape, checks validation result, retains draft and inline error on failure, closes only after success.

Frozen editor retains revision guards, credential-change invalidation, dimension apply guard and awaited saveModel. Watch set now also includes catalog/spec fields. Parent ModelSettings is the active saveModel caller, propagates API/validation failures, awaits create/update and reload; credentials remain on separate edit subresource. SettingDrawer retains cancelDisabled/footer-extra defaults, and errors render as interpolated text with scroll/copy controls rather than HTML. No backend auth semantics changed.

Source: frontend/src/components/ModelEditorDialog.vue:invalidateConnectionTest; frontend/src/components/ModelEditorDialog.vue:checkRemoteAPI; frontend/src/components/ModelEditorDialog.vue:handleConfirm; frontend/src/components/ModelEditorDialog.vue:handleSaveEscape; frontend/src/views/settings/ModelSettings.vue:handleModelSave; frontend/src/components/settings/SettingDrawer.vue; frontend/src/components/modelEditorFlow.test.ts.

Limits: No browser/model request or test execution. Revision invalidation ignores stale responses but does not abort transport. A successful write followed by reload failure can still show save error; this review does not claim transactional UI/server save semantics. Continuation independently reread complete nine-path original diff, including full original 325-line fixture/test and final active editor/parent save/credentials code before accepting this formerly unrendered note.

## b60351f86128d22bfa998b13989530917d32ef2b — ALREADY_PRESENT

Read complete original 11-file patch including all source/engine/fallback regression assertions. Separates addressable navigation handles from citable current evidence, marks bound-KB directory/history/arguments noncitable, promotes successful current source results, and adds at most 50 deduplicated literal HTTP(S) MCP links as external wN candidates without rewriting external IDs or claiming all linked pages were read.

Frozen AgentEngine creates one registry per engine; observe registers directory chunks through RegisterContextChunk and current results through ModelToolResultForTool. Explicit tool-policy allowlist prevents MCP IDs from entering KB source registration. MCP successful results alone get candidate sidecar; URL credentials and malformed/non-HTTP links excluded, attributes escaped. sources.citable gates ExpandText; stream expander invokes the same gate before emitting tags, dropping partial/unknown/public model-written tags. Fallback constructs a fresh registry and historical citations remain noncitable. Current reread promotes stable handles without renumbering.

Source: internal/agent/engine.go; internal/agent/observe.go:registerRuntimeReferences; internal/modelcontext/registry.go:ModelToolResultForTool; internal/modelcontext/tool_policy.go; internal/modelcontext/mcp_sources.go:mcpSourceCandidates; internal/modelcontext/sources.go:registerChunk; internal/modelcontext/citations.go:ExpandText; internal/modelcontext/citations.go:Feed; internal/modelcontext/stream.go; internal/application/service/session_knowledge_qa.go:prepareFallbackMessages; internal/modelcontext/mcp_sources_test.go.

Limits: No tests/model calls executed. Eligibility is current-source provenance, not semantic entailment enforcement; model still selects supporting link. Candidate count is capped but FindAllString scans/allocates matches for the whole tool body first. No fetch occurs in sidecar. Continuation independently reread complete 11-path original patch and final source-policy, registry, MCP sidecar, final/stream expansion and fallback registry boundaries before accepting the unrendered note.

## 9aa63c866ff4570767110a6c7d3cf477a4ab955b — ALREADY_PRESENT

Read complete 12-file original diff including golden/vendor assertions. Restricts DeepSeek tool_choice to none/auto, preserves Zhipu GLM-5.2 minimal rather than rewriting it to low, sets NVIDIA GLM/Kimi graded requests to top-level effort, and adds explicit budget/effort exclusion for Qwen3.8 with effort precedence.

Frozen providers/deepseek.go retains the allowlist and request.applyTools enforces it; model overrides now live in catalog/data/overrides.json and generated catalog, preserving NVIDIA formats and GLM minimal inheritance. API compat settings carry ThinkingBudgetExcludesEffort; runtime.ApplyCompat copies pointer overlays by field name and request.applyThinking suppresses budget only when a nonempty supported effort is emitted. Non-stream disabling and ungraded budget-only paths remain. Provider restructuring is semantic relocation rather than absence.

Source: internal/models/providers/deepseek.go; internal/models/providers/zhipu.go; internal/models/providers/nvidia.go; internal/models/providers/aliyun.go; internal/models/catalog/data/overrides.json; internal/models/catalog/data/models.generated.json; internal/models/api/compat_settings.go; internal/models/runtime/compat.go:ApplyCompat; internal/models/api/openaicompletions/request.go:applyTools; internal/models/api/openaicompletions/request.go:applyThinking; internal/models/api/types.go:Clamp; internal/models/providers/providers_test.go; website-docs/03-features/06-models.md.

Limits: No vendor API or external documentation checked; original NVIDIA Kimi field assumption remains explicitly Unverified in source. DeepSeek restriction is conservative even when thinking disabled. No runtime test execution. Continuation independently reread the complete original 12-file diff and final protocol tool/thinking builder, runtime pointer-overlay mapping, provider defaults and exact nvidia/zhipu/aliyun catalog override objects before accepting this unrendered note.

## 02734d74991adb5d55f2eac2f4333e7158c7f621 — ALREADY_PRESENT

Read all original 22-path production and test diffs. Adds optional reasoning_effort to both QA requests, runtime agent/RAG options and last-request JSON; rejects unknown levels before session lookup. Composer offers model capability levels, inherits agent default when empty, clears unsupported overrides on model switch while guarding session hydration, and resets on agent/navigation changes. Also fixes activity indicator to follow generation rather than SSE transport, cloud empty-catalog aliases, password autocomplete and KB icons.

Frozen parseQARequest uses ParseReasoningEffort then GetOwnedSession and existing shared-agent resolution. buildAgentConfig and knowledge QA apply overrides after agent defaults without modifying stored agent. LastRequestState stores the optional value; frontend override remains outside persisted settings, with first-send preservation and embedded mode omission. Protocol ThinkingLevelMap clamps graded values and avoids pretending always-on models can disable thinking. Final UI and tests retain the complete control path.

Source: internal/handler/session/qa.go:parseQARequest; internal/handler/session/qa.go:persistLastRequestState; internal/application/service/session_qa_helpers.go:applyRequestReasoningEffort; internal/application/service/session_agent_qa.go:buildAgentConfig; internal/application/service/session_knowledge_qa.go; internal/models/api/types.go:ParseReasoningEffort; frontend/src/components/Input-field.vue; frontend/src/stores/settings.ts; frontend/src/views/chat/index.vue; frontend/src/views/creatChat/creatChat.vue; frontend/src/components/ModelEditorDialog.vue; frontend/src/utils/reasoningEffort.ts.

Limits: Source review only; extracted-code tests were read, not run. Parser is intentionally case-sensitive and accepts legacy aliases. UI capabilities express selectable preferences, not proof of remote vendor acceptance. Continuation independently reread all 22 original path diffs and final runtime override helper, QA parser ownership order, session-only store/hydration, composer capability filtering and outbound SSE override omission before accepting this unrendered note.

## 7c4b5f1bfef709ca27c5d36d252f498786659543 — ALREADY_PRESENT

Read complete original 24-path patch: six binary icon additions by metadata, every JS/WXML/config/docs change and all tests. Adds zh/en dictionaries/local preference, flattened WXML labels, per-show nav/tab updates, settings language picker, null-safe API response handling and removal of unsupported optional/nullish syntax. Language changes merge existing stored endpoint/key/KB state.

Frozen miniprogram retains the code with KnowHub branding substitutions. config normalizes only en versus default zh; request still sends X-API-Key to the configured base URL and same backend endpoints, no client-generated tenant authorization. Pages render text bindings, preserve query/answer while switching locale and catch optional platform title/tab calls. Selected locale is persisted immediately; API key remains in existing platform local storage and password field. Shared project still contains upstream AppID despite README claiming it is absent, a preserved packaging inconsistency rather than an authorization secret.

Source: miniprogram/utils/i18n.js; miniprogram/utils/config.js:saveSettings; miniprogram/utils/request.js:request; miniprogram/pages/index/index.js; miniprogram/pages/chat/chat.js; miniprogram/pages/settings/settings.js; miniprogram/pages/index/index.wxml; miniprogram/pages/chat/chat.wxml; miniprogram/pages/settings/settings.wxml; miniprogram/project.config.json; miniprogram/README.md; tests/miniprogram/miniprogram.test.js.

Limits: No WeChat DevTools/device test or binary visual rendering. Client uses tenant API key and user-configured endpoint as existing trust boundary; this change adds no user-level principal isolation. Cached chat session across endpoint/key changes is pre-existing and not claimed fixed. Continuation independently read all original text diffs and six binary path/size metadata, the complete later branding diff and final config/request/settings logic before accepting this formerly unrendered note.

## Unfinished — do not count

- `647848f3954dae34473b8a8d0e0eef5e0fb3a58e` fix(agent): improve web search and persistent page reading (#3086)
- `694f0413ddc395a93673ebef629b5dcabea5af90` refactor(agent): discover and invoke MCP tools on demand
- `85b76d1a3012df37377065aaad21eff1578b6506` feat(mcp)!: persist tool catalogs and add guided configuration (#3118)
- `73462de222d6ca0b2db65bfacb37b66f839c7740` feat(mcp)!: streamline setup and use short routing handles
- `7a98a8e3de5a9aa85c8f1fa6b02772986cb435d0` feat(browser): polish connection settings, open tasks in a new window, and streamline prompts (#3193)
- `d7ccd5ba517cc3968e6d5000a2ab0f4b51ef1dda` fix: align client sessions and integration request handling (#3305)
- `bfa7f0ed696765791dacc24e8a6e9a21dac0c620` refactor(frontend): remove unused components and share tag selection logic
- `42e61639819d934fea837d3849c7d0a8020c9cb9` feat(session): fork conversations from a historical user message (#3304)
- `5780cb0a71b114f57fc66f5683b9149cd672ab4c` fix(sandbox): separate file access from artifact publishing (#3356)
- `5574ebc0118e862ee1519d3700b8e73eb5b13c5b` feat(knowledge): derive knowledge base descriptions from document profiles (#3370)
- `6db8fdd60172449839f128928a2303f652a253b2` feat(artifacts): artifacts library page backed by a message_artifacts table (#3384)
- `62f7da5eea3c52fd1887bdb0ef114562ce924a98` feat(agent): persist compaction checkpoints across turns (#3407)
- `eec236b27f9613d264be3a52b74c8f0322aca20c` fix(ui): 优化资源卡片、标签分组与共享空间创建布局
- `c40a9dd1940f85d85a59787bd532eb0f290cb176` refactor(models): rebuild vendor integration on protocol + catalog + vendor layers (#3470)
- `d6c7665cb581908ebdd236b3b53596b97a63464e` refactor(rerank): move the wire formats into protocol packages, and correct the vendor facts (#3488)
- `9030f556f2daaf67d9a1387e26aa01450674b75d` refactor(embedding): move the wire formats into protocol packages, and correct the vendor facts (#3500)
- `4a9aa06274e69f8a12a809210a67f833323c90be` refactor(asr): move the wire format into protocol packages, and cover every vendor whose docs offer ASR (#3503)
- `e179f4444592929f9e95be98713883d6c14a7677` refactor(models): separate provider definitions, model catalogs, and runtime configuration (#3589)
- `967ed097062c61723045ae103b665982728dc572` feat(models): add system admin model catalog console (#3662)
- `1bf717a54d4413e0e5cfe5e2b7ff008489b97c04` feat(chat): open cited documents at the cited passage (#3700)
- `745a22d066cab0dc555372a7510c017c5ddb9c6a` refactor(frontend): drop TTL resource caches and remove duplicate startup requests (#3562)
- `c91a8d11f8eaa1370970355019a001a36e993117` feat(plugin): plugin system foundation — builtin plugins, config schemas and workspace switches (#3711)
- `ed63e35cc7d49856c562b9f519534cba6d6b9ee8` feat(plugin): install declarative plugins — MCP servers, skills and model vendors (#3716)
- `4328ab26a942a3fb9c397dbea57b41ac1074cc46` feat(plugin): code plugins — extension protocol, Go SDK, plugin host, web search and data source adapters (#3720)
- `da4ef68d9d5327dfd236299d882f092943a1a165` feat(plugin): standalone plugin hosts with Redis discovery (P2 batch 4) (#3725)
- `01222aac8e884f9a14db531072c6074f059beb4a` feat(plugin): dynamic form options, OAuth connections and resource limits (P2 batch 7) (#3729)
- `6c83d7ab479212c136094182a68ac6e238ea370c` revert: take the plugin system back out of main
- `9114e4e4f905be71976a77c684d3f92731e6f9a6` fix(citations): 修复原文定位、高亮范围与 DocReader 启动失败 (#3794)
- `4f5d475c3eebe47d7c0e921799bfdb8337f6a024` feat(examples): Jira Cloud plugin with OAuth, dynamic options and a skill (#3730)
- `7e82ee33dcefc398ca455775700bdf8730054aa5` docs(misc): add intro video source
