# Remaining batch 1 semantic review

Fixed source `bb8431d9c906371b325e2e71038877036375663b`. Only explicit notes below are completed; old50 are excluded. No runtime, model, server or production operations.

## 6. df7d871af08d1c85723108a8c8b3989e67b5a9ad — ALREADY_PRESENT

fix(i18n): restore natural Japanese in proofread strings

Read all 465 lines of the six-file original patch in two bounded ranges. Restores natural waiting/progress expressions in admin and embedded Japanese text, removes redundant wording, clarifies negative examples and shared-space actions, and restores selected prompt-template descriptions. All changed lines are labels/descriptions; keys, interpolation variables and executable prompt content are unchanged.

Frozen Japanese bundle retains tagSearchPlaceholder=タグ名で絞り込み, preparingAnswer=回答を準備しています…, shared-scope withdrawal wording and groupWikiIssue=Wikiレビュー; embedded bundle retains natural progress strings and template metadata retains the progressive RAG/rewrite descriptions. Active i18n index imports ja-JP, TDesign App locale maps ja_JP, supported deployment/default/embed choices still enumerate it. Prior 6f0ed94a adds the locale and 071a87d5 proofreads it; this narrow follow-up does not independently certify those larger commits or their entire dictionary.

Source-only label/metadata review. No language UI rendering, locale-key test, model request or authorization test ran. Japanese text about permission actions does not itself enforce authorization. Human native-speaker editorial acceptance remains distinct.

Source: frontend/src/i18n/locales/ja-JP.ts:646, frontend/src/i18n/locales/ja-JP.ts:3983, frontend/src/i18n/locales/ja-JP.ts:5912, frontend/src/i18n/locales/ja-JP.ts:6589, frontend/src/i18n/embed.ts:700, frontend/src/i18n/index.ts:6, frontend/src/i18n/resolveDefaultLocale.ts:1, frontend/src/App.vue:29, config/prompt_templates/agent_system_prompt.yaml:41, config/prompt_templates/rewrite.yaml:190

## 22. 081851c6b8802225ae968ba67d8de444e258c67b — ALREADY_PRESENT

fix(browser): support human handoffs and resume interrupted tasks

Read all 727 lines of the seventeen-file original diff, including real-extension fixture instructions and all human/shared task tests. Human-only request_help/tab_borrow receives a five-minute wait plus fifteen-second transport allowance. Help prompt is rendered as text, timed-out/canceled/disabled help pauses the task, gateway consumes window interrupts once, and resume keeps the original task instead of automatically replaying an interrupted action.

Frozen agent tool timeout still parses local_browser method and propagates HumanStepTimeout; human.go and both signed cluster RPC directions share the budget. Manager.Call serializes automation, rechecks exact selected target, connection/expiry, paused/stopping/epoch after gate acquisition, ignores model-supplied session/browser IDs and tracks cancellable calls. Later final code strengthens human semantics by dropping completion_criteria and passing tab_borrow its actual confirmation_timeout_ms field. observe handles only a matching device task ID; pauseTask increments epoch and cancels in-flight calls. Request_help succeeds without pause only for continued/completed; recovery hints distinguish connected-paused from offline and explicitly reject replay. Handler's session path requires GetOwnedSession, and scope derives authenticated tenant/user. Final UI uses interpolated help text/aria-live handoff rather than raw HTML and preserves browser-controlled approval for tab borrowing.

Source review only. No extension, human confirmation, cluster RPC, browser permission or timeout/race test was executed. BrowserSkill external behavior remains outside repository-source proof. Observe-before-action/replay avoidance in prompt is guidance; server pause/epoch fences are the enforceable boundary. This does not certify the much larger initial local-browser integration or every native permission method.

Source: internal/agent/const.go:84, internal/browserskill/human.go:9, internal/browserskill/cluster.go:123, internal/browserskill/manager.go:634, internal/browserskill/manager.go:667, internal/browserskill/manager.go:852, internal/browserskill/manager.go:931, internal/browserskill/manager.go:973, internal/browserskill/manager.go:1052, internal/browserskill/manager.go:1070, internal/agent/tools/browserskill_result.go:57, internal/handler/session/browserskill.go:127, internal/handler/session/browserskill.go:140, frontend/src/views/chat/components/BrowserTaskPreview.vue:19

## 27. 462999ec3f5c1467ef0ccf5cf8c422393f40a0e6 — ALREADY_PRESENT

feat(browser): add picture-in-picture task preview

Read all 652 original diff lines across ten files, including the entire 170-line opt-in real-window fixture and 142-line Vue composable tests. A single preview tree Teleports into Document Picture-in-Picture, copying styles/theme and using the same task controls; closing PiP returns it to the page without ending the browser task. Secure top-level feature detection and rejected-open fallback preserve the in-page preview.

Frozen useDocumentPictureInPicture retains single-flight open, generation/disposed/selection checks for late windows, pagehide identity check, theme observer teardown and close-on-unmount/selection loss. BrowserTaskPreview creates PiP from its current selected state, disables dragging while teleported, catches opening errors, and keeps background polling active only when PiP exists; timers are scheduled and canceled in the correct window. Preview frames are accepted only as png/jpeg data images with alive/revision fencing. Controls still call the same authenticated session endpoint. Parent chat keys BrowserTaskPreview by session_id, making a conversation switch unmount the old window. Settings navigation changed later from drawer open to toolbox route while retaining PiP close first.

No browser, PiP window, UI rendering or fixture test ran. Hidden-tab support in the supplied fixture partly forces document.hidden, so its source is not proof every browser keeps background polling timely. Style copying may fail and fall back if browser APIs reject; it copies application CSS/theme, not credentials or a grant. PiP does not run independently after its opener closes and adds no new backend access authority.

Source: frontend/src/composables/useDocumentPictureInPicture.ts:8, frontend/src/composables/useDocumentPictureInPicture.ts:19, frontend/src/composables/useDocumentPictureInPicture.ts:31, frontend/src/composables/useDocumentPictureInPicture.ts:63, frontend/src/composables/useDocumentPictureInPicture.ts:69, frontend/src/views/chat/components/BrowserTaskPreview.vue:89, frontend/src/views/chat/components/BrowserTaskPreview.vue:111, frontend/src/views/chat/components/BrowserTaskPreview.vue:118, frontend/src/views/chat/components/BrowserTaskPreview.vue:140, frontend/src/views/chat/index.vue:177, frontend/src/composables/useFloatingPreviewDrag.ts:61

## 51. 56d075e213da57e6194d392907717e0eb7fe1f5b — ALREADY_PRESENT

fix(sandbox): resolve a session's pinned sandbox in the workspace that owns it (#3471)

Read all 1727 lines of the original twenty-six-path patch, including every test and four migration files. Carries SandboxPin(ConfigID,TenantID) as a single persistent address through chat, terminal/desktop attach/provision, artifact lookup, teardown, fork state and snapshot reaping. Zero owner falls back for old rows; config identity and owner claim are written together, concurrent first writers adopt the winning pair, and failed/disabled/default resolution cannot attest a legacy owner.

Frozen SessionSandboxPinner retains typed Read/Pin/Clear, conditional first-writer update and nonzero named-backend proof before recordOwner; later Lite host paths deliberately return zero pin and do not turn a web empty config into host execution. Named config resolution rejects missing tenant/config instead of substituting a default. terminalProvisionPin uses resolveAgent: own agent first unless explicit source selector, then GetSharedAgentForTenant using current role; a denied explicit shared selector does not fall back to an identically named own agent. Terminal/desktop ticket endpoints call GetOwnedSession and bind user/tenant/session/token; persisted pins guide backend lookup rather than substitute these owner checks. Artifact and teardown use pin.TenantOr, fork copies owner and leases use SandboxConfigOwner. Final migrations were renumbered PostgreSQL108 to3016 and SQLite27 to3014; PostgreSQL backfill joins actual live config row rather than recent message and SQLite adds only the column.

Source-only review. No PostgreSQL/SQLite migration, remote sandbox, billing, terminal/WebSocket, race or revoked-share runtime test ran. Legacy owner recording is best effort and its low-level row operations rely on trusted internal callers having performed session ownership checks. Pins are location hints, not proof that a sandbox still exists or that every subsequent external operation remains authorized; full sandbox lifecycle/revocation is outside this narrow owner-address fix.

Source: internal/application/service/session_sandbox_pin.go:97, internal/application/service/session_sandbox_pin.go:143, internal/application/service/session_sandbox_pin.go:200, internal/application/service/session_sandbox_pin.go:222, internal/application/service/tenant_sandbox_resolve.go:162, internal/application/service/pinned_session_sandbox.go:59, internal/application/service/artifact_collector.go:187, internal/application/service/session.go:270, internal/application/service/session.go:746, internal/application/service/session_fork.go:267, internal/application/service/fork_snapshot_reaper.go:213, internal/application/service/tenant_skill_effective.go:57, internal/handler/session/qa.go:612, internal/handler/session/sandbox_terminal_ws.go:275, internal/handler/session/sandbox_terminal_ws.go:348, internal/handler/session/sandbox_desktop_ws.go:98, internal/types/session.go:192, migrations/versioned/003016_session_sandbox_config_tenant.up.sql:1, migrations/sqlite/003014_session_sandbox_config_tenant.up.sql:1

## 64. 1fa915d712288902da7841dc8ff355a56e37a013 — ALREADY_PRESENT

chore: update BrowserSkill extension version to 0.3.1 and enhance localization support

Read the complete 593-line, fourteen-path original patch in three bounded ranges. Moves the extension and daemon together to official pinned 0.3.1 source, updates Docker/default paths, adds Chrome/Edge store links and five-language install/version guidance, and renders an outdated-extension warning only for a connected device reporting a lower version.

Frozen BrowserConnectionSettings retains MIN_EXTENSION_VERSION, store allowlisted constant URLs with noopener noreferrer, numeric three-part version comparison and connected-state warning. Its refresh uses authenticated request utilities, AbortController/alive/revision guards and applies the connection store; labels confer no device authority. build_browserskill.sh independently reads extension/daemon pins, requires them equal, checks target matches host, builds extension from frozen pnpm lock and daemon from locked Cargo source, copies upstream license and atomically replaces daemon binary. Frozen release JSON pins both to da6bf4eed2dd7256567e152df8c903c87f6598c3. This source audit accepts the version wiring, not remote store/extension implementation claims.

No extension download/build, browser pairing, store verification or network request occurred. Version comparison is advisory UI rather than a server authorization gate and is not strict semver validation. The actual external source at the pinned commit was not audited here. Earlier downstream patch removal and initial browser task features remain distinct pending records.

Source: frontend/src/views/settings/BrowserConnectionSettings.vue:184, frontend/src/views/settings/BrowserConnectionSettings.vue:190, frontend/src/views/settings/BrowserConnectionSettings.vue:225, scripts/build_browserskill.sh:14, scripts/build_browserskill.sh:30, scripts/build_browserskill.sh:40, scripts/build_browserskill.sh:61, scripts/browserskill-release.json:1, docker/Dockerfile.app:95, internal/agent/tools/browserskill_prompt.go:22
