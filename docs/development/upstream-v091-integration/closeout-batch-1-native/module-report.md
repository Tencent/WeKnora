# Closeout batch 1 source review continuation

Pinned source `bb8431d9c906371b325e2e71038877036375663b`; actual reviewed coverage **50/90**, **40 pending**.

35 prior completed notes are preserved with explicit provenance and verified assignment/source bindings. 15 additional dispositions were independently reconciled against original diffs and final behavior. The existing 972 matrix and production source were not changed. No tests, model calls, servers or deployments were run.

PARTIAL is an audited feature gap, never a claim that implementation/runtime acceptance passed. The browser extension half and successful blob-cache scope gap remain explicit follow-ups. The latter already exists at production dfcc585b; the frozen candidate does not introduce it.

## 1. 5b057af4674a8c7114936cb3ed09ed20998d6a2d — fix(agent): web_fetch 兼容 LLM 双重序列化的 items 参数

**ALREADY_PRESENT** · agent-runtime

Double-serialized items are unwrapped in WebFetchTool.Execute; final registry also CastParams array strings before validation. Final web fetch replaces prompt extraction with bounded page snapshots, 1-8 items, public HTTP(S) URLs and continuation. Original direct Execute regression alone is weaker than final model-context/registry round-trip regression.

Final caller/boundary: Agent runToolCall -> model-context decoded args -> registry CastParams/ValidateParams -> web_fetch.Execute -> fetchItem. Read schema, array cast, bounds, final integration regression. This is compatibility, not permission to fetch arbitrary networks; fetcher outbound policy is independent.

Limit: Source presence only; outbound policy and live web fetching not executed.

Final source: `internal/agent/act.go:251`, `internal/agent/act.go:291`, `internal/agent/act.go:558`, `internal/agent/tools/registry.go:210`, `internal/agent/tools/registry.go:298`, `internal/agent/observe.go:424`, `internal/agent/engine.go:967`, `internal/agent/tools/web_fetch.go:198`, `internal/agent/tools/param_cast.go:67`, `internal/agent/tools/sanitize_messages.go:18`, `internal/agent/think.go:546`, `internal/handler/session/agent_stream_handler.go:258`

[Original full diff](diffs/5b057af4674a8c7114936cb3ed09ed20998d6a2d.diff).

## 2. 1e36e071ec156d98a970b497f1a228516200e60e — feat(mcp): add per-tool enable toggle (#2989)

**PARTIAL** · mcp-policy

Per-tool enabled policy is preserved end to end in final McpToolsList, admin route, pointer patch DTO, tenant/service/tool unique upsert and discovery catalog. Numbered migrations moved from SQLite 13/Postgres 91 to SQLite 14/Postgres 92. However Execute checks enabled before RequestAndWait and does not recheck after human approval or OAuth reconnection before CallTool: a disable during that wait does not revoke the pending call.

Final caller/boundary: McpToolsList.savePolicy -> setMCPToolEnabled -> routes_infra Admin -> handler SetPolicy -> tenant-scoped service GetByID -> partial ON CONFLICT updates. Catalog visibleTools/checkEnabled plus MCPTool.Execute fail closed on missing tenant/policy errors. Container wires gate/checker. Approval wait is downstream of enabled check and can be long; no subsequent enabled check before connectAndCall. Queue Q1 separately; no production change.

Limit: Residual revocation window for calls waiting on approval; default missing policy remains enabled, nil checker/gate remains opt-out by design. Migration execution NOT_RUN.

Final source: `frontend/src/views/settings/components/McpToolsList.vue:139`, `internal/router/routes_infra.go:198`, `internal/handler/mcp_service.go:674`, `internal/application/service/mcp_tool_approval_service.go:36`, `internal/application/repository/mcp_tool_approval_repository.go:58`, `internal/agent/tools/mcp_tool.go:142`, `internal/agent/tools/mcp_tool.go:169`, `internal/agent/tools/mcp_tool.go:259`, `internal/agent/tools/mcp_catalog.go:318`, `internal/container/container.go:351`

[Original full diff](diffs/1e36e071ec156d98a970b497f1a228516200e60e.diff).

## 8. 4d95cd4581a82fa148e5972d8335792d96b49a60 — fix(mcp): require schema discovery before calls and render tool results (#3113)

**ALREADY_PRESENT** · mcp-schema-discovery

New undisclosed MCP proxy references fail before tool execution and target UI promotion. list/search expose summaries without callable refs; successful describe records the full service/name/schema reference. Object-only arguments get an actionable hint. Final code adds direct full-definition publication and persisted session-history compatibility, so same-engine describe is deliberately not an absolute requirement for definitions already advertised or called in that authenticated session.

Final caller/boundary: Read all 21-file original diff: locale/embed labels, UI display/parser/renderer, catalog and registry plus all changed integration/regression tests. Final mcp_catalog.go 237-351/357-395/675-721/865-954 and mcp_exposure.go 170-250 inspected. Schema reference includes raw schema, not just a sanitized name. History compatibility is populated from session ToolCalls; it does not bypass live service/policy checks. Final knownCallableRef differs from original describedRef-only gate and is recorded rather than inferred equivalent by hash.

Limit: Source review only. No Go/HTTP/browser tests executed. Existing approval-wait revocation gap remains the separate inherited Q1; this commit does not repair it. History restoration is an explicit behavioral relaxation and is not proof every restored call previously returned a successful describe.

Final source: `internal/agent/tools/mcp_catalog.go:237`, `internal/agent/tools/mcp_catalog.go:357`, `internal/agent/tools/mcp_catalog.go:675`, `internal/agent/tools/mcp_catalog.go:865`, `internal/agent/tools/mcp_exposure.go:170`, `frontend/src/utils/mcpToolDisplay.ts:28`, `frontend/src/views/chat/components/tool-results/McpToolResult.vue:1`

[Original full diff](diffs/4d95cd4581a82fa148e5972d8335792d96b49a60.diff).

## 9. 918c20342cb28812df46414d7ee7455c65a6230d — fix(skills): accept UTF-8 BOM in skill manifests

**ALREADY_PRESENT** · skills-env

Only leading UTF-8 BOM stripped in ParseSkillFile, version parser and remote Markdown detection; original archive bytes and interior BOM remain unchanged. Metadata delegates to ParseSkillFile.

Final caller/boundary: Remote fetch classification -> ParseSkillBundle -> ParseSkillFile plus parseSkillBundleVersion; LF/CRLF and missing frontmatter tests read. No new network permission or manifest execution.

Limit: Does not accept arbitrary whitespace before BOM; remote archive/SSRF policy unchanged and not fully re-audited by this narrow fix.

Final source: `internal/agent/skills/skill.go:161`, `internal/application/service/tenant_skill_bundle.go:309`, `internal/application/service/tenant_skill_source.go:906`, `internal/application/service/agent_service.go:853`, `internal/application/service/user_env_resolver.go:73`

[Original full diff](diffs/918c20342cb28812df46414d7ee7455c65a6230d.diff).

## 14. b01abb6374e8f1f13723d95c6bb64c4cc4521314 — fix(chat): reconcile steered messages and artifact ownership

**ALREADY_PRESENT** · steering-artifact-identity

HTTP steering receipts reconcile client and server steer IDs regardless of SSE arrival order, retaining optimistic mentions while removing duplicate pending bubbles. Synthetic continuation IDs are kept for Vue display only; artifact collection and both answer drawers use persistedAssistantId for actual message addressing.

Final caller/boundary: All seven-file diff read, including SSE-before/after HTTP, distinct concurrent identical-content messages and persisted artifact owner regressions. Final steerStreamFork.ts 23-50/75-150, sessionArtifacts.ts 14-48, chat/index.vue 1108-1170 and renderer owner anchors inspected. Filename never selects authorization; backend file ownership checks still decide access. This does not independently certify the large initial steering feature #3123, which remains a separate pending audit.

Limit: Source-only review; no steering HTTP/SSE/browser execution. Trusted IDs from server receipts preserve addresses; resolving a persisted owner in the UI is not an authorization grant and does not replace backend checks.

Final source: `frontend/src/utils/steerStreamFork.ts:23`, `frontend/src/utils/steerStreamFork.ts:47`, `frontend/src/utils/steerStreamFork.ts:143`, `frontend/src/utils/sessionArtifacts.ts:14`, `frontend/src/views/chat/index.vue:1108`, `frontend/src/views/chat/components/AgentStreamDisplay.vue:1081`, `frontend/src/views/chat/components/botmsg.vue:301`

[Original full diff](diffs/b01abb6374e8f1f13723d95c6bb64c4cc4521314.diff).

## 16. 2d7df096ca30a4a2edc531c64286703049014186 — fix(skills): pin install guidance and generalize runtime prompts

**ALREADY_PRESENT** · installer-guidance-runtime-prompt

Installer/repair prompts describe generic actual runtime prerequisites and a required commands/blockers report instead of prescribing BrowserSkill-specific example entries. Skill guidance input is a sticky footer outside transcript content, with focused panel flex/layout support.

Final caller/boundary: Read all five-file original diff, including prompt anti-placeholder tests, UI template rearrangement and CSS. Final tenant_skill_runtime_verify.go 14-121 and call sites tenant_skill_verify.go 97 / tenant_skill_install.go 1172,2020 inspected; focused panel and timeline styles remain. This narrow prompt/presentation fix is separate from the still-pending larger prerequisite/installer-steering feature a826a1f1.

Limit: Source review only; no installer, external dependency, model, browser or sandbox execution. Report completeness and readiness checks are still agent-supplied evidence; command -v proves availability, not correctness of every dependency or service. No blanket runtime readiness assertion.

Final source: `internal/application/service/tenant_skill_runtime_verify.go:14`, `internal/application/service/tenant_skill_runtime_verify.go:48`, `internal/application/service/tenant_skill_verify.go:97`, `internal/application/service/tenant_skill_install.go:1172`, `internal/application/service/tenant_skill_install.go:2020`, `frontend/src/components/SkillInstallTimeline.vue:33`, `frontend/src/components/SkillInstallTimeline.vue:352`, `frontend/src/components/SandboxSkillsPanel.vue:1672`, `config/prompt_templates/agent_system_prompt.yaml:195`

[Original full diff](diffs/2d7df096ca30a4a2edc531c64286703049014186.diff).

## 17. 7b36b4315efa1f97fe03b4357ebb6ef7f4f26d38 — fix(preview): align header controls and artifact cards

**ALREADY_PRESENT** · artifact-preview-presentation

Preview actions are teleported into each artifact host header in normal mode and remain within the preview root in fullscreen. Exit/fullscreen/source actions are icon buttons with localized title/aria labels. Inline Markdown artifact cards and Vue file rows use one trusted SVG renderer and shared styles.

Final caller/boundary: Full ten-file original diff read including original fullscreen/source assertions and adversarial filename icon/card tests. Final document-preview.vue 65/371/865-886/924-934, artifactFileIcon.ts 5-16, files.ts 19-43, sandboxArtifactRefs.ts 269-282 and both drawer/panel toolbar-target bindings inspected. This presentation commit does not change backend file request scope, artifact identity or preview permission policy.

Limit: No browser/fullscreen or CSS rendering acceptance run. v-html receives only the trusted renderer output, not an unescaped filename; this does not imply all arbitrary HTML preview content is safe in every configuration.

Final source: `frontend/src/components/document-preview.vue:65`, `frontend/src/components/document-preview.vue:865`, `frontend/src/utils/artifactFileIcon.ts:5`, `frontend/src/utils/files.ts:19`, `frontend/src/utils/sandboxArtifactRefs.ts:269`, `frontend/src/views/chat/components/ChatArtifactsDrawer.vue:92`, `frontend/src/views/chat/components/ChatArtifactsPanel.vue:52`

[Original full diff](diffs/7b36b4315efa1f97fe03b4357ebb6ef7f4f26d38.diff).

## 20. 8c2c97612784b7ef4fde5a23e31884b60b6b1116 — fix(agent): honor MCP service advanced_config.timeout for CallTool window

**ALREADY_PRESENT** · mcp-policy

Service advanced_config.timeout widens engine execution window only when longer, both after approval and on ordinary CallTool path. Final call checks cancellation before connecting. Shorter values remain transport enforced, not blanket engine shortening.

Final caller/boundary: runToolCall stores round context in ApprovalCtx then derives per-tool deadline; MCPTool derives service window from that cancellation-bearing parent. Read helper table regression and final approval/ordinary branches. User cancellation still flows via round parent.

Limit: Helper tests alone do not prove live transport deadlines; direct calls lacking exec metadata cannot widen their caller deadline. No model/MCP call run.

Final source: `frontend/src/views/settings/components/McpToolsList.vue:139`, `internal/router/routes_infra.go:198`, `internal/handler/mcp_service.go:674`, `internal/application/service/mcp_tool_approval_service.go:36`, `internal/application/repository/mcp_tool_approval_repository.go:58`, `internal/agent/tools/mcp_tool.go:142`, `internal/agent/tools/mcp_tool.go:169`, `internal/agent/tools/mcp_tool.go:259`, `internal/agent/tools/mcp_catalog.go:318`, `internal/container/container.go:351`

[Original full diff](diffs/8c2c97612784b7ef4fde5a23e31884b60b6b1116.diff).

## 24. 3db7fd53897be584c2c813ed4f1bdaf0fd119593 — fix(tracing): keep sandbox RPC spans under their owning operations

**ALREADY_PRESENT** · sandbox-observability

Sandbox RPC wrappers use StartChildSpan; no trace is created for untraced polling. Install/remove/maintenance own root boundary. Final tracer also suppresses private-payload tracing.

Final caller/boundary: prepareSessionDirs and wrapped RPCs -> startSandboxSpan -> StartChildSpan -> reestablishParentSpan -> startSpan(false); no parent gives no-op Span safe Finish. StartSpan(true) remains for skill.install/remove/maintenance. Read hierarchy, async WithoutCancel and external OTel parent tests.

Limit: Metadata still records operation context; private-payload suppression present, observability backend export not executed.

Final source: `internal/tracing/langfuse/tracer.go:209`, `internal/sandbox/langfuse.go:284`, `internal/sandbox/session_manager.go:332`, `internal/application/service/tenant_skill_install.go:419`, `internal/application/service/tenant_skill_remove.go:63`, `internal/application/service/tenant_skill_reaper.go:832`, `internal/sandbox/e2b_remote_client.go:253`, `internal/handler/session/sandbox_desktop_ws.go:431`

[Original full diff](diffs/3db7fd53897be584c2c813ed4f1bdaf0fd119593.diff).

## 25. a799f23b26511193f1870644ae12ac7362294b27 — feat(sandbox): stream live shell and install command output

**ALREADY_PRESENT** · sandbox-live-output

Pending shell calls and skill-install transcripts have bounded human-facing cumulative stdout/stderr tails, with call IDs and elapsed time, while final tool results remain the only command results in model history. Docker observes multiplexed output via MultiWriter; E2B receives provider stdout/stderr callbacks; session manager forwards the context observation hook without changing execution privilege.

Final caller/boundary: All 29-file original diff read including frontend locale/CSS, actual callback transports, event projections, both output stream tests, bounded tail/timer tests and UI stale/final-result tests. Final shell_exec.go 582-613 and optional output-snapshot path, shell_command_output.go 17-85, session_manager.go 881, docker_remote_client.go 703/767/1310, e2b_remote_client.go 940, AgentStreamHandler 989 and installer transcript 561 inspected. Callback bytes are converted/copied into the tail, not retained as mutable provider buffers.

Limit: Source-only; no shell, provider, server or browser tests executed. The displayed command is assignment-masked; arbitrary process stdout is not guaranteed credential-redacted. The 8KiB per-event tail and emission rate do not constitute a hard total durable stream-history budget. This commit establishes Docker/E2B support; later host backends and unrelated lifecycle features need their own review.

Final source: `internal/agent/tools/shell_command_output.go:17`, `internal/agent/tools/shell_exec.go:582`, `internal/sandbox/session_manager.go:881`, `internal/sandbox/docker_remote_client.go:703`, `internal/sandbox/docker_remote_client.go:1310`, `internal/sandbox/e2b_remote_client.go:940`, `internal/handler/session/agent_stream_handler.go:989`, `internal/application/service/tenant_skill_transcript.go:561`, `frontend/src/composables/useChatStreamHandler.ts:822`, `frontend/src/components/SkillInstallTimeline.vue:247`

[Original full diff](diffs/a799f23b26511193f1870644ae12ac7362294b27.diff).

## 26. 815d32d3a9976b51f186dbfa97e76d4c8f437147 — fix(sandbox): use E2B BuildID as template version

**ALREADY_PRESENT** · sandbox-observability

E2B ListTemplates exposes provider BuildID rather than EnvdVersion as template version. Docker integration factory disables its own idle sweeper so fixture activity cannot reclaim unrelated developer containers.

Final caller/boundary: Read actual two-file patch; final ListTemplates maps BuildID, and test factory still disables sweeper. Template identity/name/status and timestamps are separate fields.

Limit: Provider integration and shared Docker daemon behavior NOT_RUN.

Final source: `internal/tracing/langfuse/tracer.go:209`, `internal/sandbox/langfuse.go:284`, `internal/sandbox/session_manager.go:332`, `internal/application/service/tenant_skill_install.go:419`, `internal/application/service/tenant_skill_remove.go:63`, `internal/application/service/tenant_skill_reaper.go:832`, `internal/sandbox/e2b_remote_client.go:253`, `internal/handler/session/sandbox_desktop_ws.go:431`

[Original full diff](diffs/815d32d3a9976b51f186dbfa97e76d4c8f437147.diff).

## 28. 801ae18f91b3d1cb370ccbe38ed987eaff9f9d5e — fix(embed): enforce host origin allowlists on framed pages

**ALREADY_PRESENT** · embed-security

Host allowlist enforced in HTML frame-ancestors through Go Lite middleware and Nginx policy subrequest, while token-authenticated same-origin iframe APIs are allowed. Invalid/empty/disabled channel policies fail closed. Exact origins normalize default ports, wildcard requires proper subdomain suffix and preserves explicit port. Public policy endpoint returns CSP only.

Final caller/boundary: Read all original 22-file diff including tests and Nginx fixture. Final NormalizeOrigin/Pattern/Allows/FrameAncestors, middleware transport-origin path, route policy and static entry inspected. Nginx preserves public Host port, keeps embed.html internal, no-store and auth_request; router middleware installed before static. Token and rate limits remain independent authorization.

Limit: Origin/Fetch Metadata are forgeable outside browsers; this deliberately enforces browser framing, not visitor identity. Custom proxy/CDN must preserve CSP and fail-closed serving. No browser or server acceptance run.

Final source: `internal/embedpolicy/origin.go:14`, `internal/middleware/embed_auth.go:210`, `internal/router/routes_agent.go:344`, `internal/router/routes_agent.go:374`, `internal/router/router.go:182`, `frontend/nginx.conf:72`, `internal/handler/embed_channel.go:395`, `internal/handler/embed_channel.go:619`, `internal/runtime/startup.go:147`, `cmd/desktop/main.go:236`, `internal/handler/session/qa.go:134`, `internal/handler/session/qa.go:188`, `internal/handler/session/qa.go:1094`, `internal/handler/session/steer.go:921`, `internal/application/service/agent_history.go:472`

[Original full diff](diffs/801ae18f91b3d1cb370ccbe38ed987eaff9f9d5e.diff).

## 30. b94612a7ecf286f1e3bcc15de638d9c7d1e66ba8 — fix(agent): PUT no longer erases the avatar, and driver errors stay server-side (#3230)

**ALREADY_PRESENT** · agent-management

Avatar pointer presence spans client DTO, handler and service: nil/null preserve, explicit empty clears, 64-rune bound rejects oversized input. Driver fallback errors become operation-specific generic messages while typed errors remain distinct. CLI copy/edit requests omit untouched avatar.

Final caller/boundary: Read full 11-file change including client, CLI and handler regression. Final service loads by tenant, rejects built-in status/name invalidity, changes avatar only when supplied and checks shared KB scope before update. Handler has validation and masked fallback errors; auth route permissions separate.

Limit: This remains PUT semantics for name/config, not a universal PATCH. Built-in agents follow their separate updater. No DB or HTTP tests run.

Final source: `client/agent_manage.go:168`, `internal/handler/custom_agent.go:389`, `internal/application/service/custom_agent.go:259`, `internal/types/custom_agent.go:108`

[Original full diff](diffs/b94612a7ecf286f1e3bcc15de638d9c7d1e66ba8.diff).

## 31. 780f2beb5af306fce79b0a7ab0b396a4c8aa28b1 — fix(agent): stop emitting terminal answer events for retryable empty stops

**ALREADY_PRESENT** · agent-runtime

Empty natural stops emit no terminal answer and retry; exhausted retries emit one fallback content/Done pair. Final nonempty path further defers Done until steering drain and closes the selected answer ID.

Final caller/boundary: Read observe/engine patch and all three terminal event regressions. Final runReActIteration empty retry loop and analyzeResponse natural-stop branch inspected together with tool-result SSE consumers; preserve original input on retries.

Limit: Exactly-one terminal invariant scoped to these empty-stop paths; no blanket claim for every cancellation path or IM runtime.

Final source: `internal/agent/act.go:251`, `internal/agent/act.go:291`, `internal/agent/act.go:558`, `internal/agent/tools/registry.go:210`, `internal/agent/tools/registry.go:298`, `internal/agent/observe.go:424`, `internal/agent/engine.go:967`, `internal/agent/tools/web_fetch.go:198`, `internal/agent/tools/param_cast.go:67`, `internal/agent/tools/sanitize_messages.go:18`, `internal/agent/think.go:546`, `internal/handler/session/agent_stream_handler.go:258`

[Original full diff](diffs/780f2beb5af306fce79b0a7ab0b396a4c8aa28b1.diff).

## 32. f2606629b3204b6e7f07f024e1ee247bbf810f80 — refactor(frontend): share skill install progress subscriptions

**ALREADY_PRESENT** · skill-progress

Panel and catalog share useConfigSkillInstallProgress; scoped config:skill identities, controller identity guards and panelGeneration prevent old callbacks or promises from corrupting replacement streams. Detail terminal errors remain until explicit retry/reset. Final code additionally distinguishes detached stream caps from a finished installation and reconnects detached runs.

Final caller/boundary: Full five-file diff reviewed, including replacement behavior tests, removed regex assertion and audit-document claims. Panel load/image/retry/stop/remove capture generation; config watch increments/reset/stops polls, unmount invalidates. SSE forwards bearer, tenant, locale, request ID and AbortSignal; EOF releases only its own controller. Documentation test totals are historical claims, not executed validation.

Limit: No frontend tests or browser rendering executed. This review does not assert server SSE authorization, which this commit does not change.

Final source: `frontend/src/composables/useConfigSkillInstallProgress.ts:75`, `frontend/src/components/SandboxSkillsPanel.vue:732`, `frontend/src/components/SandboxSkillsPanel.vue:1462`

[Original full diff](diffs/f2606629b3204b6e7f07f024e1ee247bbf810f80.diff).

## 34. 8fbee673e69dc56b84de83df10965127e0e07ca5 — fix(browser): soften handoff UI and prevent preview overlay flicker

**PARTIAL** · browser-preview

The handoff card appearance remains locally (outline locate action and neutral theme styles). The overlay-flicker half changed a vendored patch: UI capture directly uses CDP captureScreenshot instead of hiding/restoring extension overlays; agent screenshots retain suppression. Final local tree has removed the entire patch directory in favor of official BrowserSkill 0.3.1.

Final caller/boundary: Complete three-file original diff reviewed (including patch-of-patch test and README). Local BrowserTaskPreview final styles inspected. The final extension source da6bf4eed2dd7256567e152df8c903c87f6598c3 is outside this repository, so its actual preview capture implementation cannot be established from version pins or removal alone. Preserve relation to 640e356e3117aa9f9fad982294fd8ee45c36edb8, a89a5a2c43dec80df19ee79dc9412122048afe71 and 1fa915d712288902da7841dc8ff355a56e37a013.

Limit: PARTIAL is reviewed repository scope only: handoff UI exists, extension capture parity is unverified outside this repository. Exact external source/packaged-extension inspection remains a separate follow-up; do not restore old patches blindly. No runtime tests run.

Final source: `frontend/src/views/chat/components/BrowserTaskPreview.vue:19`, `frontend/src/views/chat/components/BrowserTaskPreview.vue:208`, `scripts/browserskill-release.json:1`

[Original full diff](diffs/8fbee673e69dc56b84de83df10965127e0e07ca5.diff).

## 36. e3ac49cace44b19f1c729994adffdc9423219dcf — fix(agent): report failed tool executions as tool_result, not error

**ALREADY_PRESENT** · agent-runtime

Failed tool executions emit tool_result with success=false, error and call identity, Done=false in chat and install transcript. Internal pipeline errors keep error/Done=true.

Final caller/boundary: emitToolOutcome -> AgentStreamHandler.handleToolResult and installTranscript.onToolResult -> stream append. Read both tests and final metadata sanitization; failed tool call no longer masquerades as terminal engine crash.

Limit: Tool result may include sanitized error text supplied by tool; this change alone does not sanitize all tool errors.

Final source: `internal/agent/act.go:251`, `internal/agent/act.go:291`, `internal/agent/act.go:558`, `internal/agent/tools/registry.go:210`, `internal/agent/tools/registry.go:298`, `internal/agent/observe.go:424`, `internal/agent/engine.go:967`, `internal/agent/tools/web_fetch.go:198`, `internal/agent/tools/param_cast.go:67`, `internal/agent/tools/sanitize_messages.go:18`, `internal/agent/think.go:546`, `internal/handler/session/agent_stream_handler.go:258`

[Original full diff](diffs/e3ac49cace44b19f1c729994adffdc9423219dcf.diff).

## 37. 2be7bd40631dda1dd485306038f07a62e9ee287e — fix(agent): search bound knowledge bases before answering, and pass suggested-question origins (#3400)

**ALREADY_PRESENT** · suggestion-origin-grounding

Bound-KB grounding instructions now require searching before factual topic answers, and prohibit claiming an unexecuted search. FAQ/document suggestions carry knowledge_id as well as KB ID through SDK, page/composer send options, request DTO/service configuration and the runtime-context hint. The origin is attached to one send rather than shared pending state.

Final caller/boundary: All 33-file original diff reviewed, including generated Swagger changes, UI wiring tests, service target/anchor tests, runtime handle/escaping tests and frontend first-send reset. Final session_agent_qa.go 458-468/711-754, session_qa_helpers.go 34-106, agent_service.go 1544-1610, observe.go 660-680 and actual frontend source propagation inspected. No new permissions are derived from question_origin, and origin is not a signed attestation that the question text was actually generated from the named source.

Limit: Source-only review; no actual retrieval/model/business A/B executed. Search-first is a model instruction here, not proof that every answer executes retrieval or improves accuracy. No claim of 100% grounded answers, relevance, recall or citation accuracy follows from this implementation.

Final source: `internal/agent/grounding_prompt.go:43`, `internal/agent/observe.go:660`, `internal/application/service/session_agent_qa.go:468`, `internal/application/service/session_agent_qa.go:711`, `internal/application/service/session_qa_helpers.go:89`, `internal/application/service/agent_service.go:1544`, `frontend/src/utils/questionOrigin.ts:18`, `frontend/src/api/chat/streame.ts:154`, `frontend/src/views/chat/index.vue:1555`

[Original full diff](diffs/2be7bd40631dda1dd485306038f07a62e9ee287e.diff).

## 43. 014f95f1394a7bfd1c7bbbdcdc19057a80dcaca5 — fix(ui): 统一资源图标并调整会话分叉标识 (#3430)

**ALREADY_PRESENT** · resource-ui

ResourceIcon masks existing knowledge/agent/organization SVGs with currentColor, and empty states and the shared-space filter use it. Fork indication moves to the trailing menu slot, remains visible in batch mode and yields to the menu on hover/focus or touch. Final local code preserves those contracts and extends icon types.

Final caller/boundary: Entire seven-file diff reviewed. Agent/KB/organization EmptyState slots preserve creation/join role checks; toolbar emission and filtering unchanged. SessionSidebarRow prevents trailing click propagation; batch mode exposes no action popup, touch shows menu. Removed parent-menu CSS is superseded by component-owned styles.

Limit: Visual/accessibility acceptance not run. Fork aria-label remains literal Chinese; no false claim of localized aria text.

Final source: `frontend/src/components/SessionSidebarRow.vue:24`, `frontend/src/components/SessionSidebarRow.vue:265`, `frontend/src/components/icons/ResourceIcon.vue:1`, `frontend/src/components/ResourceListToolbar.vue:11`

[Original full diff](diffs/014f95f1394a7bfd1c7bbbdcdc19057a80dcaca5.diff).

## 45. 5c5d46d9fb556a7efa19d1a23331f4ce83ac2031 — fix(ui): add resource list title icons and highlight shared filter

**ALREADY_PRESENT** · resource-ui

ResourceListToolbar highlights a selected shared-space filter; ResourceIcon adds artifact mask, and agent/artifact/KB/organization titles use resource icons. Final icon also adds toolbox type and inherits theme currentColor.

Final caller/boundary: Read complete six-file diff; final selectedSpace excludes fixed scope tabs and count-filtered org options preserve selected org. Title imports and mask assets remain wired. Only presentation, backend permission is not inferred from icon state.

Limit: Visual rendering and contrast acceptance NOT_RUN.

Final source: `frontend/src/components/ResourceListToolbar.vue:11`, `frontend/src/components/ResourceListToolbar.vue:64`, `frontend/src/components/icons/ResourceIcon.vue:13`, `frontend/src/components/menu.vue:299`, `frontend/src/components/menu.vue:1884`, `frontend/src/stores/browserConnection.ts:32`, `frontend/src/stores/ui.ts:130`, `frontend/src/views/settings/BrowserConnectionSettings.vue:50`

[Original full diff](diffs/5c5d46d9fb556a7efa19d1a23331f4ce83ac2031.diff).

## 47. 093c16cbb36725baf2388bcb4fd719c9f929a6c8 — fix(agent): end the turn when the completion cap truncates an answer (#3449)

**ALREADY_PRESENT** · agent-completion-budget

Length/max_tokens/max_output_tokens plain answers terminate with the generated partial text and a persisted truncated flag rather than restarting the same answer. Reasoning-only truncated responses enter bounded empty retries. Three consecutive truncated tool-call rounds and repeated empty/plain rounds stop with explicit fallback; refused tool calls remain in the final transcript.

Final caller/boundary: All 17-file original diff reviewed, including 419-line provider mock/event/persistence regression suite and frontend replay tests. Final engine.go 536-590,874-930,1014/1048; observe.go 359/511-559; useChatStreamHandler.ts 320/418/471/950 inspected. Final application additionally has bounded retrieval progress guards, without replacing the completion-cap logic. The completion signal now also waits for persistence via later 33c0333e, covered separately.

Limit: Source-only acceptance. No model call or unit test executed. Provider finish reasons outside the enumerated aliases are not implied equivalent; truncated=true means partial output, not an accurate or complete business answer.

Final source: `internal/agent/engine.go:536`, `internal/agent/engine.go:874`, `internal/agent/observe.go:359`, `internal/agent/observe.go:511`, `internal/handler/session/agent_stream_handler.go:580`, `frontend/src/composables/useChatStreamHandler.ts:320`, `frontend/src/views/chat/components/AgentStreamDisplay.vue:437`

[Original full diff](diffs/093c16cbb36725baf2388bcb4fd719c9f929a6c8.diff).

## 49. a3c7be10ca6f4133dc4a47396a4e1567466058f5 — fix(agent): scope the @Skill and @MCP pickers to the agent that will run (#3475)

**ALREADY_PRESENT** · shared-picker

Explicit agent/source tenant resolves authorized shared agent and lists owner resources limited by its skill selection and explicit MCP preset. Borrower role never exposes owner URL/headers/env/credentials because response is explicitly narrowed. Final cache adds revision invalidation/queued reread when switching scopes.

Final caller/boundary: Read complete 13-file diff/tests. Input-field agent scope -> listSkills/listMCPServices -> sharedAgentPickerScope -> verified share lookup -> owner config from agent, not query -> allowed resources. Final editorResources/createCachedResource/versionedRequest invalidate in-flight apply and fetch after old request; actual run resolvePerRequestMCPScope intersects shared mentions. Own requests without source retain caller scope.

Limit: Shared MCP all mode intentionally offers no explicit preset; not a completed change to the shared-agent all-mode policy. No browser/HTTP tests executed.

Final source: `internal/handler/shared_agent_access.go:19`, `internal/handler/shared_agent_access.go:65`, `internal/handler/skill_handler.go:80`, `internal/handler/dto/mcp.go:161`, `internal/handler/mcp_service.go:184`, `internal/application/service/session_agent_qa.go:580`, `frontend/src/stores/editorResources.ts:255`, `frontend/src/stores/versionedRequest.ts:25`

[Original full diff](diffs/a3c7be10ca6f4133dc4a47396a4e1567466058f5.diff).

## 52. da049f04e0ac4b685109ad6a1428e0dd90cd51b8 — fix(browserskill): release connection capacity when members disconnect

**ALREADY_PRESENT** · browser-security

Browser capacity counts live or reserved handshakes; other members' idle devices evicted with durable tasks restored paused. Reservations released on failed lease claim; dialing outside locks with attach generation checks rejects stale/revoked connections.

Final caller/boundary: acquireDevice manager/device lock ordering -> reserve connecting -> store claim -> attach unlocked with timeout -> generation guard -> connect lifetime defer. Read both durable reload and failed claim tests. Scope map keys remain tenant/user.

Limit: Capacity accounting is per manager node; durable store and lease are required for replicas. No daemon/WS test executed.

Final source: `internal/agent/tools/browserskill.go:40`, `internal/agent/tools/browserskill.go:65`, `internal/agent/tools/browserskill_schema.go:493`, `internal/agent/tools/browserskill_schema.go:562`, `internal/types/caller.go:29`, `internal/application/service/agent_service.go:308`, `internal/browserskill/manager.go:269`, `internal/browserskill/manager.go:400`, `internal/handler/session/browserskill.go:22`, `cmd/desktop/main.go:458`, `frontend/src/utils/browserPairingOrigin.ts:19`

[Original full diff](diffs/da049f04e0ac4b685109ad6a1428e0dd90cd51b8.diff).

## 53. 33c0333ec9474a6d090bab346e1d631a842bafaf — fix(chat): restore shared workspace images after stream completion (#3523)

**PARTIAL** · shared-output-image-completion

The fix correctly waits for persisted message references before publishing completion, preserves streamed text on persistence failure and retries temporary image denials with request-scoped failure/inflight state. A residual successful-file cache is keyed solely by source for Markdown/card generation and survives same-document logout/tenant switches; a formerly authorized blob can therefore be reused under a different current scope without an initial fresh authorization.

Final caller/boundary: Full 15-file diff, tests and final call boundaries reviewed. Final auth.ts clearSessionResourceCaches/logout/setSelectedTenant do not clear these window-scoped success caches; UserMenu logs out by SPA router navigation. git diff dfcc585b..fefa6157 for security.ts/protectedFileAccess.ts/auth.ts is empty, so this is existing production behavior, not introduced by this release. Source-scoped blob reuse is supplementary evidence of a browser cache isolation gap; it does not establish any server API authorization bypass.

Limit: Read-only static finding, no browser reproduction. Existing client-held content cannot be retroactively unlearned; remediation must stop cross-scope rendering/reuse of successful blobs and revoke their object URLs on identity changes, without breaking completion recovery. Ordinary GETs still use live backend authorization. Separate queue Q2 contains a concrete sequence and validation requirements; production release owner has been notified of pre-existing scope.

Final source: `frontend/src/utils/security.ts:215`, `frontend/src/utils/security.ts:453`, `frontend/src/utils/security.ts:500`, `frontend/src/utils/security.ts:582`, `frontend/src/utils/security.ts:637`, `frontend/src/utils/security.ts:705`, `frontend/src/stores/auth.ts:20`, `frontend/src/stores/auth.ts:461`, `frontend/src/components/UserMenu.vue:464`, `internal/handler/session/qa.go:1927`, `internal/handler/session/agent_stream_handler.go:917`, `frontend/src/composables/useProtectedImageRecovery.ts:1`

[Original full diff](diffs/33c0333ec9474a6d090bab346e1d631a842bafaf.diff).

## 54. e55e34238799e5ee2b5ca7fa1f4b27512afb6d4e — fix(skill): count create-time sandbox env vars in the required check

**ALREADY_PRESENT** · skills-env

Required env validation accepts nonempty create-time sandbox config env without returning those values in per-exec overlay. Final host local skill path uses effective host env separately; ordinary sandbox loads tenant/config-scoped env once.

Final caller/boundary: agentService.userEnvResolver -> sandboxCreateTimeEnvVars -> tenant config GetByID -> NewUserEnvResolver -> ResolveEnv. Personal values use Principal and captured tenant/config and overlay errors propagate; create-time values only satisfy required check. Read empty/nonempty env regressions.

Limit: Current config declarations are not an attestation of a running container's actual process environment; configuration lifecycle consistency requires separate acceptance.

Final source: `internal/agent/skills/skill.go:161`, `internal/application/service/tenant_skill_bundle.go:309`, `internal/application/service/tenant_skill_source.go:906`, `internal/application/service/agent_service.go:853`, `internal/application/service/user_env_resolver.go:73`

[Original full diff](diffs/e55e34238799e5ee2b5ca7fa1f4b27512afb6d4e.diff).

## 57. 5279972eec845bc4d9e2460bdc53d5b3948d5a1d — fix(agent): give local_browser one text cap and per-method signatures

**ALREADY_PRESENT** · browser-security

One model-facing max_text_chars, method-specific flat signatures/field validation. Observe/snapshot translate to ceil(chars/4) max_tokens; console/network retain char field. method and keep_open removed from RPC params copy.

Final caller/boundary: BrowserSkillTool Execute validates then browserCallParams then Manager.Call. Schema disallows wrong operation fields, nested params, missing args and locator ambiguity before dispatch. Read all five-file diff and final validator/mapping.

Limit: Character-to-token bound is heuristic rather than exact text byte/rune cap; large numeric upper-bound hardening is separate, no browser exercised.

Final source: `internal/agent/tools/browserskill.go:40`, `internal/agent/tools/browserskill.go:65`, `internal/agent/tools/browserskill_schema.go:493`, `internal/agent/tools/browserskill_schema.go:562`, `internal/types/caller.go:29`, `internal/application/service/agent_service.go:308`, `internal/browserskill/manager.go:269`, `internal/browserskill/manager.go:400`, `internal/handler/session/browserskill.go:22`, `cmd/desktop/main.go:458`, `frontend/src/utils/browserPairingOrigin.ts:19`

[Original full diff](diffs/5279972eec845bc4d9e2460bdc53d5b3948d5a1d.diff).

## 58. ad20ea9c9bbcecba3ef8cb7d44fb64bcfa88c7f7 — feat: add configurable sorting to document and resource lists (#3318)

**BETTER_LOCAL** · resource-document-sorting

All six sort choices exist for resources and paged documents. API defaults remain created_at desc; invalid fields/directions are rejected, repository SQL is fixed-whitelist generated with id ASC tie-break. Final local KB sorting uses content_updated_at instead of generic updated_at, keeping model/configuration changes from pretending that business content changed; group, ownership and document authorization boundaries remain separate from sorting.

Final caller/boundary: All 25-file original diff reviewed including five locale groups, API docs, comparator/HTTP/SQLite sorting tests. Final resourceSorting.ts 67-118, knowledge.go handler 1063-1119 and repository 217-266, document filter/reload path 871-910, useKnowledgeBase generation guard and local KnowledgeBaseList sortKnowledgeBaseItems 837-845 inspected. Resource names use locale numeric collation client-side; document names use server LOWER/COALESCE and retain SQL ordering rather than falsely claiming identical natural ordering.

Limit: Source review only, tests/browser/production queries not run. OFFSET ties are deterministic for unchanged rows but do not guarantee immutable pagination under concurrent updates. Final local content-clock implementation has its own migration/acceptance obligations; this audit does not claim those were executed.

Final source: `frontend/src/utils/resourceSorting.ts:67`, `frontend/src/components/ResourceSortControl.vue:1`, `frontend/src/views/knowledge/KnowledgeBaseList.vue:837`, `frontend/src/views/knowledge/KnowledgeBase.vue:871`, `frontend/src/api/knowledge-base/knowledgeFileListQuery.ts:3`, `internal/handler/knowledge.go:1063`, `internal/application/repository/knowledge.go:217`, `internal/application/repository/knowledge.go:260`

[Original full diff](diffs/ad20ea9c9bbcecba3ef8cb7d44fb64bcfa88c7f7.diff).

## 59. b86821f551704233640f067c46a1d5ce498bd643 — feat(im): add per-channel reply locale (#3455)

**ALREADY_PRESENT** · im-locale

Channel locale is persisted, validated against five tags, exposed in safe summaries and UI, and overrides transport Accept-Language with deployment fallback when blank. Locale participates in adapter config comparison and rebuild. SQLite/Postgres migrations relocated to 003017/003018 in final tree.

Final caller/boundary: Read full 23-file diff including migration/tests/translation additions. Admin route and tenant-scoped channel lookup -> pointer update -> model save hooks; HandleMessage -> withIMIdentity -> LanguageContextKey -> agent input. Principal isolation and Viewer scope unchanged. Existing empty locale rows keep deployment default.

Limit: Changing channel locale does not guarantee arbitrary models obey language prompt; migrations/IM transport/model acceptance NOT_RUN.

Final source: `internal/handler/im.go:218`, `internal/im/service.go:424`, `internal/im/service.go:1620`, `internal/im/types.go:133`, `internal/router/routes_agent.go:303`, `frontend/src/components/IMChannelPanel.vue:1060`

[Original full diff](diffs/b86821f551704233640f067c46a1d5ce498bd643.diff).

## 60. 23832fabad7b0a0fac98360a6d12825032f2fc76 — feat(lite): let new chats bind a host project directory (#3554)

**ALREADY_PRESENT** · host-workspace

New-chat project selector calls same-process native picker and adds trimmed nonempty project_dir only at session creation callsite; generic API helper preserves supplied payload. Header shows basename or temporary label behind host capability. Final server rejects nonapproved absolute project roots; revoked roots fail during host lookup.

Final caller/boundary: Read all 16-file original diff. Native App.PickProjectDir -> saved approval list -> system picker route -> withOptionalProjectDir -> CreateSession.bindHostWorkspaceDir -> stored HostWorkspaceDir. MatchApprovedDir exact Clean match rejects relative, unknown and unapproved nested directories. Desktop ProjectDirForSession rechecks approval; resolver EvalSymlinks then selects project root. UI capability is presentation; backend check is boundary.

Limit: Broader host OS sandbox/Seatbelt implementation belongs to separate commits still pending. Lexical approval plus symlink resolution is not a proof against filesystem replacement races; native dialogs and host command execution NOT_RUN.

Final source: `frontend/src/views/creatChat/creatChat.vue:247`, `frontend/src/utils/hostWorkspace.ts:5`, `frontend/src/utils/desktopProjectDir.ts:9`, `internal/handler/host_project_picker.go:36`, `internal/router/routes_auth_tenant.go:346`, `cmd/desktop/app.go:127`, `internal/handler/session/project_dir.go:30`, `internal/handler/session/handler.go:197`, `internal/container/host_project_lookup.go:30`, `internal/localsandbox/core/workspace.go:88`

[Original full diff](diffs/23832fabad7b0a0fac98360a6d12825032f2fc76.diff).

## 62. 2e801677a03449d112ec542529fc0356acd25016 — fix(frontend): use radius and motion tokens in toolbox styles

**ALREADY_PRESENT** · resource-ui

Toolbox/browser cards use app radius tokens and sidebar transitions use app motion tokens; stack delay/spring move into custom properties with reduced-motion transition preserved. Final source retains those CSS tokens.

Final caller/boundary: Read full three-file style-only diff and final selectors in menu, Toolbox, BrowserConnectionSettings. No API, authorization, persistence or new dependency changes; literal entry animation/delays remain by design.

Limit: Style guard and visual rendering NOT_RUN; this is not a claim all animation durations are tokenized.

Final source: `frontend/src/components/ResourceListToolbar.vue:11`, `frontend/src/components/ResourceListToolbar.vue:64`, `frontend/src/components/icons/ResourceIcon.vue:13`, `frontend/src/components/menu.vue:299`, `frontend/src/components/menu.vue:1884`, `frontend/src/stores/browserConnection.ts:32`, `frontend/src/stores/ui.ts:130`, `frontend/src/views/settings/BrowserConnectionSettings.vue:50`

[Original full diff](diffs/2e801677a03449d112ec542529fc0356acd25016.diff).

## 63. e6e41ed3011ca49a2a440a1759bbc9ae11e234d6 — feat(browser-connection): add sidebar connection status and localization support

**ALREADY_PRESENT** · resource-ui

Sidebar browser status is optional persisted UI preference; only loaded/enabled paired device displays connected/offline dot and localized tooltip. Settings switch updates localStorage; status derives from personal browser account endpoint.

Final caller/boundary: Read full eight-file diff. menu capability/role toolbox visibility -> browserStackStatus, initial refresh; browserConnection apply/poll and Input-field subscribe/unsubscribe provide updates. Status is advisory presentation and never authorizes browser actions.

Limit: Sidebar alone only triggers initial refresh when unloaded; continuous polling depends on existing subscribers. Last-known status retained on fetch errors, so indicator can be stale; no real-time guarantee or rendering acceptance claimed.

Final source: `frontend/src/components/ResourceListToolbar.vue:11`, `frontend/src/components/ResourceListToolbar.vue:64`, `frontend/src/components/icons/ResourceIcon.vue:13`, `frontend/src/components/menu.vue:299`, `frontend/src/components/menu.vue:1884`, `frontend/src/stores/browserConnection.ts:32`, `frontend/src/stores/ui.ts:130`, `frontend/src/views/settings/BrowserConnectionSettings.vue:50`

[Original full diff](diffs/e6e41ed3011ca49a2a440a1759bbc9ae11e234d6.diff).

## 65. e6284f4eacc89a4b2f1ef2469e9f86241e2841cd — fix(browser): let shared-space agents drive the caller's local browser

**ALREADY_PRESENT** · browser-security

Browser tool registration and per-call owner match use immutable authenticated Caller rather than shared agent execution tenant.

Final caller/boundary: WithExecutionTenant captures Caller before changing tenant; agentService.CreateAgentEngine uses BrowserSkillScope, Execute compares same scope. Read shared-workspace regression rejecting Bob/other workspace and final caller implementation; browser manager remains scope keyed.

Limit: Correctness relies on authentication/caller capture before scope changes; missing or spoofed context is not an authorization grant, no live paired browser run.

Final source: `internal/agent/tools/browserskill.go:40`, `internal/agent/tools/browserskill.go:65`, `internal/agent/tools/browserskill_schema.go:493`, `internal/agent/tools/browserskill_schema.go:562`, `internal/types/caller.go:29`, `internal/application/service/agent_service.go:308`, `internal/browserskill/manager.go:269`, `internal/browserskill/manager.go:400`, `internal/handler/session/browserskill.go:22`, `cmd/desktop/main.go:458`, `frontend/src/utils/browserPairingOrigin.ts:19`

[Original full diff](diffs/e6284f4eacc89a4b2f1ef2469e9f86241e2841cd.diff).

## 66. 65d8a34ead4c99991d450ecc8c0acdbcf5b0e583 — fix(desktop): pair the Lite browser against the local API listener (#3677)

**ALREADY_PRESENT** · browser-security

Desktop pairing POST rewrites Host to actual loopback backend listener; OIDC/embed other routes retain webview host. Frontend native API binding wins over injected global and Wails origin falls back only to loopback API. Backend prefers loopback request host and refuses foreign page hosts.

Final caller/boundary: Read full seven-file diff/tests. Browser settings pair -> pairingPageOrigin/native base -> desktopAPIProxy special POST -> BrowserSkillAccount -> pairingOrigin -> manager Pair. Public same-host proxy preserves page port; backend validates loopback port and IPv6 formatting.

Limit: Native desktop UI/proxy trust boundary remains; same-origin scripts can request pairing but cannot point loopback pairing at a remote host through supplied page. Desktop/WebSocket acceptance NOT_RUN.

Final source: `internal/agent/tools/browserskill.go:40`, `internal/agent/tools/browserskill.go:65`, `internal/agent/tools/browserskill_schema.go:493`, `internal/agent/tools/browserskill_schema.go:562`, `internal/types/caller.go:29`, `internal/application/service/agent_service.go:308`, `internal/browserskill/manager.go:269`, `internal/browserskill/manager.go:400`, `internal/handler/session/browserskill.go:22`, `cmd/desktop/main.go:458`, `frontend/src/utils/browserPairingOrigin.ts:19`

[Original full diff](diffs/65d8a34ead4c99991d450ecc8c0acdbcf5b0e583.diff).

## 69. ef6f28c1cafec72bd05fcb4fbd3feb8144f93e3d — fix(agent): recover tool panics instead of crashing the server

**ALREADY_PRESENT** · agent-runtime

Registry wraps tool.Execute panic recovery, returns failed result with generic internal error and logs stack server-side. Parallel read goroutines also recover surrounding bookkeeping panic and retain one call record in original order; siblings continue.

Final caller/boundary: Read full four-file patch; ExecuteTool -> registry.execute -> executeRecovered -> normalization -> AgentEngine.emitToolOutcome. Parallel errgroup bounded at 8 and drains before mutation barriers. Read registry and parallel panic regressions; final failure is tool_result through #36.

Limit: Guard covers Execute and parallel goroutine body, not every possible panic in tool.Name/Parameters during sequential preflight or arbitrary tool-owned goroutines. Not a process-wide panic guarantee.

Final source: `internal/agent/act.go:251`, `internal/agent/act.go:291`, `internal/agent/act.go:558`, `internal/agent/tools/registry.go:210`, `internal/agent/tools/registry.go:298`, `internal/agent/observe.go:424`, `internal/agent/engine.go:967`, `internal/agent/tools/web_fetch.go:198`, `internal/agent/tools/param_cast.go:67`, `internal/agent/tools/sanitize_messages.go:18`, `internal/agent/think.go:546`, `internal/handler/session/agent_stream_handler.go:258`

[Original full diff](diffs/ef6f28c1cafec72bd05fcb4fbd3feb8144f93e3d.diff).

## 70. 6eb3cce164f6b1efe9c3a02973502c93f7d45126 — fix(agent): 合并相邻 assistant 消息时保留 tool_calls，避免孤儿 tool 消息导致整轮 400 (#3574)

**ALREADY_PRESENT** · agent-runtime

Consecutive same-role merges retain later ToolCalls with a copied slice rather than losing them or mutating caller backing array. Final orphan handling additionally quotes escaped external results as untrusted user data.

Final caller/boundary: buildAgentStepMessages/agent history -> think.SanitizeMessages before model request and compaction retry. Read complete patch/regression and final SanitizeMessages. Tool result validity scans prior assistant calls; no escalation of orphan result to system role.

Limit: Not a full provider transcript validator for arbitrary duplicate IDs or distant mismatched tools; no provider request run.

Final source: `internal/agent/act.go:251`, `internal/agent/act.go:291`, `internal/agent/act.go:558`, `internal/agent/tools/registry.go:210`, `internal/agent/tools/registry.go:298`, `internal/agent/observe.go:424`, `internal/agent/engine.go:967`, `internal/agent/tools/web_fetch.go:198`, `internal/agent/tools/param_cast.go:67`, `internal/agent/tools/sanitize_messages.go:18`, `internal/agent/think.go:546`, `internal/handler/session/agent_stream_handler.go:258`

[Original full diff](diffs/6eb3cce164f6b1efe9c3a02973502c93f7d45126.diff).

## 71. 591f1c0e4fb70a9ece1d807b19c6fa0c24e6b102 — docs: drop references to source files that no longer exist (#3631)

**ALREADY_PRESENT** · documentation

Published parser guide points to docreader/scripts/generate_proto.sh; agent observe docs remove retrieved-image requirement referencing deleted source. Actual two-file patch does not implement the commit-message dataset claim.

Final caller/boundary: Read complete actual diff, final Dockerfile.docreader proto invocation and final agent Observe source/document text. No runtime code changed in this commit; coverage follows changed files rather than commit message.

Limit: Does not revalidate all surrounding documentation statements or dataset docs.

Final source: `website-docs/03-features/03-document-parsing.md:417`, `website-docs/03-features/07-agent.md:350`, `docker/Dockerfile.docreader:77`

[Original full diff](diffs/591f1c0e4fb70a9ece1d807b19c6fa0c24e6b102.diff).

## 72. a7fc9e13dab91cf5bfc3d33c0f09415879957868 — fix(client): accumulate multiline SSE data (#2122)

**ALREADY_PRESENT** · client-stream

Agent stream, KnowledgeQAStream and ContinueStream join all data lines with newline and remove one trailing newline at frame dispatch; a truly empty data frame is skipped. Event/data buffers reset on every blank line including non-message Continue frames.

Final caller/boundary: Read all four-file diff and six regression cases, final parser routes and shared helpers. Callback/internal error behavior retained. Continue still requires event:message, scanner cap remains 4 MiB.

Limit: Whitespace-only JSON frame can still be a parse error; EOF without blank delimiter and scanner/frame cap behavior are separate contracts. No test server run.

Final source: `client/sse.go:5`, `client/agent.go:126`, `client/session.go:323`, `client/session.go:412`

[Original full diff](diffs/a7fc9e13dab91cf5bfc3d33c0f09415879957868.diff).

## 74. bdad5eea2b46546db4c1481fc83d62bd69351fcc — fix(chat): clear stale KB scope on session restore

**ALREADY_PRESENT** · session-input

Session state missing knowledge_base_ids clears selected KBs rather than inheriting stale browser/session scope. Arrays copied; browser defaults snapshot restored on leaving. Other fields preserve best-effort hydration.

Final caller/boundary: chat index session watcher -> hydrateSessionInputState -> snapshot/reset -> applyLastRequestState. Read diff and regression for session switch then browser default restore; backend omitempty empty slice semantics are reason for exception.

Limit: Null whole saved state remains best-effort early return; not a backend KB authorization mechanism.

Final source: `frontend/src/stores/settings.ts:521`, `frontend/src/views/chat/index.vue:322`, `internal/application/service/session_title.go:59`, `internal/application/service/session.go:860`

[Original full diff](diffs/bdad5eea2b46546db4c1481fc83d62bd69351fcc.diff).

## 75. bad7afa6ae3198b8e574c94614e41267dbe6e005 — fix(sandbox): pass desktop slot timing to the renew goroutine

**ALREADY_PRESENT** · sandbox-observability

Desktop slot renewal reads durations in acquiring goroutine and passes values to renew loop, removing unordered reads of mutable package timing variables. Lease token matching and fail-closed hold cancellation unchanged.

Final caller/boundary: Desktop WS authenticates and acquires Redis slot; acquireDesktopSlot -> renewDesktopSlot(renewEvery,lease) -> token-based Renew and cancelHold on missing/expired lease. Release stops renew, cancels hold and compare-delete unlocks.

Limit: This removes timing-variable race only; no new race test run, Redis deployment availability remains separate.

Final source: `internal/tracing/langfuse/tracer.go:209`, `internal/sandbox/langfuse.go:284`, `internal/sandbox/session_manager.go:332`, `internal/application/service/tenant_skill_install.go:419`, `internal/application/service/tenant_skill_remove.go:63`, `internal/application/service/tenant_skill_reaper.go:832`, `internal/sandbox/e2b_remote_client.go:253`, `internal/handler/session/sandbox_desktop_ws.go:431`

[Original full diff](diffs/bad7afa6ae3198b8e574c94614e41267dbe6e005.diff).

## 76. 176aa0d02b30b64634d55d000b6b44e00ec0310a — fix(sandbox): build real arm64 sandbox images and ship arm64 Cube variants

**ALREADY_PRESENT** · deployment

Sandbox TARGETPLATFORM/TARGETARCH defaults no longer override injected platform; runtime compares dpkg architecture, Cube and desktop-Cube compare envd ELF architecture with rootfs. CI and build_images select arm64 and amd64 Cube variants.

Final caller/boundary: Read complete four-file diff and final Dockerfile stages/CI/scripts. FROM platform follows injected target with legacy amd64 fallback; envd copied from corresponding Cube base and both Cube targets validate it. Runtime default image labels remain separate from image content.

Limit: No image build, registry manifest inspection or native KVM run; source correctness does not verify published artifacts. Legacy builder arm64 requires explicit build arg.

Final source: `docker-compose.dev.yml:12`, `.env.example:674`, `.github/workflows/go-lint.yml:43`, `.github/workflows/go-lint.yml:64`, `.github/workflows/go-lint.yml:128`, `helm/templates/_helpers.tpl:110`, `helm/Chart.yaml:8`, `docker/Dockerfile.sandbox:30`

[Original full diff](diffs/176aa0d02b30b64634d55d000b6b44e00ec0310a.diff).

## 77. bccb4b151bae403508da77fbb174efc79dc47c1a — fix(embed): 内嵌网页只传图片不输入文字时不再返回 400

**ALREADY_PRESENT** · embed-security

Upload-only inline image/file request gets localized model question while persisted user content remains empty; image URLs/captions are stripped. URL-only images and unresolved attachment IDs do not satisfy query fallback. Both QA history and Agent replay reconstruct question so sanitizer retains turn; steer follow-up explicitly resets userInput.

Final caller/boundary: Embed handler delegates to shared AgentQA/KnowledgeQA -> parseQARequest -> owned session/API-key KB scope -> buildQARequest/persistTurnMessages; final fallback and URL stripping read. Read full 13-file diff including Swagger and tests; title/memory paths use model query, actual user message uses userInput.

Limit: Nonempty inline data is not proof of valid image/attachment; decode/save can still fail later. No upload, VLM, model or production test run.

Final source: `internal/embedpolicy/origin.go:14`, `internal/middleware/embed_auth.go:210`, `internal/router/routes_agent.go:344`, `internal/router/routes_agent.go:374`, `internal/router/router.go:182`, `frontend/nginx.conf:72`, `internal/handler/embed_channel.go:395`, `internal/handler/embed_channel.go:619`, `internal/runtime/startup.go:147`, `cmd/desktop/main.go:236`, `internal/handler/session/qa.go:134`, `internal/handler/session/qa.go:188`, `internal/handler/session/qa.go:1094`, `internal/handler/session/steer.go:921`, `internal/application/service/agent_history.go:472`

[Original full diff](diffs/bccb4b151bae403508da77fbb174efc79dc47c1a.diff).

## 78. 68e21b6e74733b801fad6db1f3a2c4365a1d34bf — docs(env): warn against SEARXNG_PORT colliding with APP_PORT (#3385)

**ALREADY_PRESENT** · deployment

Environment example explicitly warns SEARXNG_PORT must differ from APP_PORT and suggests 8888, with loopback bind default. Documentation-only, no runtime port conflict prevention.

Final caller/boundary: Read full single-file diff, frozen env and Compose port mappings; app/searxng listeners remain independent and configured by deployment.

Limit: Documentation cannot validate ports chosen in existing env or running host.

Final source: `docker-compose.dev.yml:12`, `.env.example:674`, `.github/workflows/go-lint.yml:43`, `.github/workflows/go-lint.yml:64`, `.github/workflows/go-lint.yml:128`, `helm/templates/_helpers.tpl:110`, `helm/Chart.yaml:8`, `docker/Dockerfile.sandbox:30`

[Original full diff](diffs/68e21b6e74733b801fad6db1f3a2c4365a1d34bf.diff).

## 80. 9b0b0910ba5aa991d4d35797d2b6c20db0f08770 — ci(lint): filter new issues from git instead of the PR patch API

**ALREADY_PRESENT** · deployment

Lint action disables patch API only-new-issues and passes git merge-base filter with full history checkout. Final workflow also allows manual reviewed base SHA, validates 40-hex commit and available merge base, and chooses affected modules.

Final caller/boundary: Read complete actual one-file diff and final workflow base variable/checks/matrix/action args. contents read only. Final job continue-on-error=true means diagnostics remain non-blocking despite correct filter; no false CI PASS inferred.

Limit: CI action execution NOT_RUN; lint is deliberately non-blocking in frozen tree and cannot serve as release gate.

Final source: `docker-compose.dev.yml:12`, `.env.example:674`, `.github/workflows/go-lint.yml:43`, `.github/workflows/go-lint.yml:64`, `.github/workflows/go-lint.yml:128`, `helm/templates/_helpers.tpl:110`, `helm/Chart.yaml:8`, `docker/Dockerfile.sandbox:30`

[Original full diff](diffs/9b0b0910ba5aa991d4d35797d2b6c20db0f08770.diff).

## 81. 4668447aa60b5190f90a8a53546151df4ec4ed11 — fix(helm): pin application images to chart version (#3669)

**ALREADY_PRESENT** · deployment

App/UI/docreader image helpers each default empty tag to Chart.AppVersion; frontend/docreader values now empty and explicit overrides preserved. Added workflow lints chart and compares defaults plus override outputs.

Final caller/boundary: Read entire four-file diff; final templates call corresponding helpers, values tag empty and chart appVersion v0.8.2. Workflow uses read-only contents and dummy secrets for rendering. Third-party image versions unaffected.

Limit: No helm render/lint/deploy run; equal tags do not prove image availability or production compatibility.

Final source: `docker-compose.dev.yml:12`, `.env.example:674`, `.github/workflows/go-lint.yml:43`, `.github/workflows/go-lint.yml:64`, `.github/workflows/go-lint.yml:128`, `helm/templates/_helpers.tpl:110`, `helm/Chart.yaml:8`, `docker/Dockerfile.sandbox:30`

[Original full diff](diffs/4668447aa60b5190f90a8a53546151df4ec4ed11.diff).

## 83. 3e6010e7cd3937f289cc1dbadc829e71eb1163f4 — docs: add English and bilingual product tours to READMEs (#3117)

**ALREADY_PRESENT** · readme

Initial English and bilingual 2:25 product-tour additions were superseded by 8619bdf3c5149acc8ca51263e4d485f97da39211: final README.md and README_CN.md both retain a 1:52 no-narration English-text attachment and correct captions.

Final caller/boundary: Full two-file diff and final README introduction reviewed. Plain Markdown attachment links/captions only, with no application route, credential, executable or dependency changes. Local KnowHub attribution/banner remains above retained upstream documentation.

Limit: External video contents/availability and rendering not tested; no claim based solely on attachment identifier.

Final source: `README.md:1`, `README.md:44`, `README_CN.md:44`

[Original full diff](diffs/3e6010e7cd3937f289cc1dbadc829e71eb1163f4.diff).

## 85. 3e8b0bfc80b845b2d4b2ed683994748741450a97 — docs: describe the Lite host sandbox workspace choices accurately in the READMEs

**ALREADY_PRESENT** · readme

The four-language correction removed the assertion that all macOS desktop sessions must be bound to a project directory. Later documentation condensation e896270c replaces that detailed row with general runtime/tool descriptions, and the final READMEs no longer contain either the overbroad assertion or the exact Seatbelt/project-or-temporary wording. This supersedes, rather than literally preserves, the original documentation change.

Final caller/boundary: Read complete four-file one-row original diff, final README client/release/feature sections and project_dir.go 30-55. Corrected the inherited native note that incorrectly claimed final tables still contained the precise detailed wording; rg and final content show later removal. No application/configuration changes in this commit.

Limit: Source-only documentation disposition. Desktop execution and operating-system isolation not tested; the removed detailed explanation need not be reintroduced just to reproduce an intermediate commit.

Final source: `README.md:155`, `README.md:175`, `README_CN.md:155`, `README_CN.md:175`, `README_JA.md:156`, `README_KO.md:156`, `internal/handler/session/project_dir.go:30`

[Original full diff](diffs/3e8b0bfc80b845b2d4b2ed683994748741450a97.diff).

## 86. 8619bdf3c5149acc8ca51263e4d485f97da39211 — docs(readme): swap in the new intro video

**ALREADY_PRESENT** · readme

All four READMEs use the new common 5722b10d-d04d-49ed-a6cc-635a8c77d91f intro attachment and 1:52/1080p/no-narration/English-on-screen-text captions, preserving the KnowHub preamble.

Final caller/boundary: Full eight replacements across four localized README files reviewed; replaces earlier 3e6010e7cd3937f289cc1dbadc829e71eb1163f4 tours. These are Markdown media links and static captions with no build/runtime/configuration effects.

Limit: External media retrieval, narration and actual duration were not tested; decision covers source link and caption intent only.

Final source: `README.md:44`, `README_CN.md:44`, `README_JA.md:44`, `README_KO.md:44`

[Original full diff](diffs/8619bdf3c5149acc8ca51263e4d485f97da39211.diff).

## 88. 3cf0be2e9745b97dd903feec1c66a936780237d8 — fix(embed): warn at startup when no signing key is configured

**ALREADY_PRESENT** · embed-security

Startup warns no usable signing key; signing env banner is sensitive/masked; CreateEmbedSession returns 503 naming SYSTEM_SIGNING_KEY. Desktop provisions key before banner. Docs warn against changing AES encryption key to repair signing.

Final caller/boundary: server/desktop startup LogStartupEnv -> SystemHMACKey; dedicated signing key preferred, unsafe example/short keys rejected. Embed session creation fails closed, not weak-key fallback. Read full four-file patch and final call order.

Limit: Warning is diagnostic, not enforcement for unrelated features; multi-replica key consistency and credential rotation acceptance NOT_RUN.

Final source: `internal/embedpolicy/origin.go:14`, `internal/middleware/embed_auth.go:210`, `internal/router/routes_agent.go:344`, `internal/router/routes_agent.go:374`, `internal/router/router.go:182`, `frontend/nginx.conf:72`, `internal/handler/embed_channel.go:395`, `internal/handler/embed_channel.go:619`, `internal/runtime/startup.go:147`, `cmd/desktop/main.go:236`, `internal/handler/session/qa.go:134`, `internal/handler/session/qa.go:188`, `internal/handler/session/qa.go:1094`, `internal/handler/session/steer.go:921`, `internal/application/service/agent_history.go:472`

[Original full diff](diffs/3cf0be2e9745b97dd903feec1c66a936780237d8.diff).

## 89. 8d40150149ce00a952a98a10a80226ad6584abd5 — fix(session): keep auto-generated titles plain text

**ALREADY_PRESENT** · session-input

Title messages append data-only guard even to custom prompt and neutralize user_message delimiter tags. Sanitizer strips thinking/Markdown wrappers, first nonempty line, max 100 runes; table-like output falls back to 30-rune user-query prefix. Empty model output stays empty for retry.

Final caller/boundary: GenerateTitle -> buildSessionTitleMessages -> chat completion -> sanitizeGeneratedTitle -> repository Update(session.UserID). Read full prompt/helper/test diff and frozen source; user-derived fallback is plain stored text, not executed instruction.

Limit: Prompt guard is not a formal injection barrier; fallback prefix may retain markup/HTML from query and must remain escaped by UI. No model call run.

Final source: `frontend/src/stores/settings.ts:521`, `frontend/src/views/chat/index.vue:322`, `internal/application/service/session_title.go:59`, `internal/application/service/session.go:860`

[Original full diff](diffs/8d40150149ce00a952a98a10a80226ad6584abd5.diff).

## 90. d3ed78313faf5d852f2a94615c78655736df9fdb — fix(compose): target configured database in dev healthcheck

**ALREADY_PRESENT** · deployment

Dev PostgreSQL readiness explicitly uses configured DB_NAME along with DB_USER instead of implicit user-named DB.

Final caller/boundary: Read full diff and final docker-compose.dev.yml: POSTGRES_DB and app database configuration use DB_NAME; pg_isready target now matches it.

Limit: Readiness is not schema/migration or application acceptance; Compose interpolation/environment not run.

Final source: `docker-compose.dev.yml:12`, `.env.example:674`, `.github/workflows/go-lint.yml:43`, `.github/workflows/go-lint.yml:64`, `.github/workflows/go-lint.yml:128`, `helm/templates/_helpers.tpl:110`, `helm/Chart.yaml:8`, `docker/Dockerfile.sandbox:30`

[Original full diff](diffs/d3ed78313faf5d852f2a94615c78655736df9fdb.diff).

## Pending (zero credit)

- 3. `524deeaad53397eee7adb59a90e7cff94ed97ebe`: feat(sandbox): run sandboxed execs as root by default (#3067)
- 4. `6f0ed94a47c587a98ff363ca3f5f3042ae8f4bd6`: feat(i18n): add Japanese (ja-JP) locale support (#3080)
- 5. `071a87d5f767cf9223f417745cd72cd0d7ce51f0`: fix(i18n): proofread ja-JP locale strings
- 6. `df7d871af08d1c85723108a8c8b3989e67b5a9ad`: fix(i18n): restore natural Japanese in proofread strings
- 7. `277d6ee851c1891d00c0c6596669d16e443bcde1`: feat(sandbox): add an interactive terminal and files tab beside chat (#3110)
- 10. `fbaff900a09b2543c291fb0545ecfaf361bfaafc`: feat(chat): append messages to a running agent turn (#3123)
- 11. `3ab6d3940d1564f4db69d011941041e366370de7`: feat(sandbox): unify the interactive PTY prompt and reconnect running sandboxes (#3128)
- 12. `5cf093706ebecdfe8bc4eca80886e80c01805289`: fix(chat): preserve steering continuity and composer focus
- 13. `0f3ffbe4924dd001dab9a1460110d1b0518ee3d8`: fix(chat): refine sandbox artifact panel interactions
- 15. `a826a1f12c47f219780fc056ceec695e8866187a`: fix(skills): verify runtime prerequisites and support installer steering
- 18. `01205b3d56c1f007457c76be223f7aad568d9593`: feat(sandbox): add safe live file management to session sandboxes (#3181)
- 19. `72581cb462611341c3fa3f1a75762d76bc56600c`: Revert "feat(sandbox): add safe live file management to session sandboxes (#3…"
- 21. `7e53c3167164d68cfb6c2e897ddd3e755b4b5a45`: feat(browser): connect local Chrome with task controls and display modes (#3180)
- 22. `081851c6b8802225ae968ba67d8de444e258c67b`: fix(browser): support human handoffs and resume interrupted tasks
- 23. `3910cfb1172bc5c170d9f888fe223a43246490d4`: fix(browser): complete task cancellation, screenshots, and result display (#3206)
- 27. `462999ec3f5c1467ef0ccf5cf8c422393f40a0e6`: feat(browser): add picture-in-picture task preview
- 29. `6ccc5cedf11d43b05e0ff9a1e385e4aedf8d6818`: feat(sandbox): add a graphical desktop to session sandboxes (#3245)
- 33. `84c9871d16f9c0f58bbb757a977521e0f10ee406`: fix(browser): align BrowserSkill 0.3.0 and repair task lifecycle
- 35. `1c43934e530d0d791a3104242dab4dc5f90025d9`: perf(sandbox): reduce redundant remote calls
- 38. `68e6c03dc44e7faa2f807f70384ea5fc5534b0d7`: fix(skills): upgrade outdated sandbox skills without rolling back the catalog or taking them offline (#3406)
- 39. `03d9d66a1ff90022a5855f0e00df216a915bf9b6`: feat(agent): size agent history by the window and calibrate token estimates (#3413)
- 40. `2a6a9c251734d12bf65bf17d8f3412689ebed4e1`: fix(ui): 优化知识库文档交互与对话布局 (#3420)
- 41. `a46a3c5996785fd7d3713a650e21d02ed7517710`: fix(ui): 优化对话布局、导航与产物和引用展示 (#3427)
- 42. `e986579731c576f1c1894f2b330d0d6513fa7e7b`: refactor(ui): 清理资源列表废弃组件和无效样式
- 44. `640e356e3117aa9f9fad982294fd8ee45c36edb8`: fix(browser): rebase BrowserSkill patches and use native session lifecycle
- 46. `9e0c28fbc93f4b3abf982a0050a1cd5372cba72a`: feat(artifacts): let users delete generated files (#3447)
- 48. `d4b9fd0c72e3ac0d0cb831300ac378d45d988284`: feat(session): in-place rewind with workspace checkpoint reset (#3469)
- 50. `7d688cb8d360f51ca68e918f4769ff1a20e9202d`: feat(localsandbox): add host OS sandbox core and macOS Seatbelt backend (#3472)
- 51. `56d075e213da57e6194d392907717e0eb7fe1f5b`: fix(sandbox): resolve a session's pinned sandbox in the workspace that owns it (#3471)
- 55. `22cbcdfa5789b33dbb8d47532c21b24da2fdf5aa`: feat(sandbox): run unpinned Lite sessions on the host OS sandbox (#3549)
- 56. `a89a5a2c43dec80df19ee79dc9412122048afe71`: fix(browser): use unmodified BrowserSkill upstream and remove downstream patches (#3563)
- 61. `fd016df98c23f220511bd195abc7f0f6485e8f57`: feat(toolbox): introduce toolbox feature with skills, MCP, and browser connection management
- 64. `1fa915d712288902da7841dc8ff355a56e37a013`: chore: update BrowserSkill extension version to 0.3.1 and enhance localization support
- 67. `e2433b1293fa350d972902cd3676a1aa9a9c9aac`: feat(lite): install and run skills on the host (#3661)
- 68. `68fe9599cdb853eb1205499d44ed176613f875df`: feat(gallery): add an image gallery tab with schema-driven filters (#3694)
- 73. `a829d7cc9cc3ac96c3cd1bbd6210203966c97d56`: feat(plugin): agent tools served by plugins, with result views (P2 batch 8) (#3733)
- 79. `e18cf138a3e96edbb2cc3e706ceb89ae40e24e21`: fix: remove GPL converter and bundle third-party license sources
- 82. `9f57bbe4da2ed0591115bad878b43387424ae5b0`: docs: date the v0.8.2 release and describe it in the READMEs
- 84. `5d00985f720440f88c88ccdf8f65232175d885d5`: docs: restructure the English and Chinese READMEs
- 87. `e896270c418c01d230c9c6d11f05d0148677892a`: docs(readme): surface agent tools in the overview and condense feature tables (#3688)
