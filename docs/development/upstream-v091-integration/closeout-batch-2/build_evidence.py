"""Build only this worker's additive evidence. Does not edit shared ledgers/source."""
import collections
import hashlib
import json
import pathlib
import subprocess

ROOT = pathlib.Path(__file__).resolve().parent
REPO = ROOT.parents[3]
FROZEN = 'bb8431d9c906371b325e2e71038877036375663b'
UPSTREAM = '71c32af9273482e0dad013d0e3bea2f4d719516c'

def git(*args):
    return subprocess.check_output(['git', *args], cwd=REPO).decode('utf-8', errors='replace')

def write(name, value):
    (ROOT / name).write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')

# These are human source conclusions, not conclusions derived from patch identity.
# Format: index, group, decision, behavior, dependency/boundary, relevant final paths.
NOTES = [
 (1, 'session-ui', 'ALREADY_PRESENT',
  'SessionSidebarRow computes apiOwnerTag from user_id: api_external_user uses the last nonempty colon segment and api_tenant_key displays API; Vue interpolation escapes the label and title.',
  'menu passes the session item into SessionSidebarRow. This displays existing owner metadata; it grants no access and the full synthetic owner remains visible in the tooltip. Authorization of the session list is outside this small presentation change.',
  ['frontend/src/components/SessionSidebarRow.vue', 'frontend/src/components/menu.vue']),
 (5, 'security-paths', 'ALREADY_PRESENT',
  'SafeJoinUnderBase normalizes local prefixes and rejects parent escapes; FAQ import trims and validates a supplied task ID before object/Redis use and sanitizes generated names; Wiki list sorting uses fixed clause.Column values and boolean direction.',
  'factory.NewFileServiceFromStorageConfig and StorageBackendService.Test call the helper; invalid factory prefixes fall back to the base directory whereas the connectivity test returns the error. SafePathUnderBase is lexical containment, not symlink containment. Task IDs allow only 128 bytes of ASCII alphanumerics, underscore and hyphen. Existing path hardening does not prove arbitrary filesystem/symlink safety.',
  ['internal/utils/security.go', 'internal/utils/taskid.go', 'internal/application/service/file/factory.go', 'internal/application/service/storagebackend.go', 'internal/application/service/knowledge_faq_import.go', 'internal/application/repository/wiki_page.go']),
 (6, 'share-ui', 'ALREADY_PRESENT',
  'Both organization editor/settings permission lists now show editor can share KBs, including the role matrix.',
  'Final kbShareService.ShareKnowledgeBase requires the source KB tenant, excludes personal KBs, and requires organization membership with editor-or-higher. This is correction of explanatory UI, not a new permission grant.',
  ['frontend/src/views/organization/OrganizationEditorModal.vue', 'frontend/src/views/organization/OrganizationSettingsModal.vue', 'internal/application/service/kbshare.go']),
 (7, 'account-http', 'ALREADY_PRESENT',
  'The Axios interceptor attaches nonenumerable, read-only $httpStatus to object responses and normalized error objects; request wrappers expose WithStatus. Spread/JSON does not propagate the status field.',
  'createSystemUser reads $httpStatus before object spread and converts 201 to created:true. Primitives do not receive a property; the WithStatus type alone is not a runtime guarantee for arbitrary payload types.',
  ['frontend/src/utils/request.ts', 'frontend/src/api/system/index.ts']),
 (9, 'im-clear', 'ALREADY_PRESENT',
  'IMChannelPanel normalizes null/undefined knowledge_base_id to an explicit empty string in create and update payloads.',
  'The update handler binds *string and only calls SetChannelKnowledgeBaseID when the field is nonnil: an explicit empty string reaches the clearing path, while an omitted field leaves the previous binding. Existing channel/KB authorization remains in the service.',
  ['frontend/src/components/IMChannelPanel.vue', 'frontend/src/utils/optionalString.ts', 'internal/handler/im.go']),
 (12, 'account-http', 'ALREADY_PRESENT',
  'createSystemUser derives created from HTTP 201; resolveCreateUserView prioritizes any one-time generated password, then distinguishes idempotent 200, supplied-password create, and missing-password response.',
  'Depends on commit 6f5a9c8c status projection. Final applyCreateUserResponse preserves an already-revealed credential and submit/escape guards remain. This review covers this 145-line projection commit, not the full earlier #3039 UI/handler change.',
  ['frontend/src/api/system/index.ts', 'frontend/src/views/system/createUserDialogState.ts', 'frontend/src/utils/request.ts']),
 (17, 'editor-resources', 'ALREADY_PRESENT',
  'ensureStorageEngine catches only 401/403 from the admin-only configuration request, returning null while retaining the viewer-safe status request; all other errors remain failures.',
  'Final store runs this through its current cached-resource implementation and assigns storageConfig from configRes?.data. A failure is not permission elevation and no secret config is supplied to contributors. Tests for permission and unrelated failures were read, not executed.',
  ['frontend/src/stores/editorResources.ts', 'frontend/src/stores/storageEngineAccess.ts', 'frontend/src/utils/request.ts']),
 (20, 'chat-scroll', 'BETTER_LOCAL',
  'ResizeObserver follows scrollHeight synchronously before paint, unless the user intentionally scrolled up; desktop and embed callers use the two-argument API.',
  'Final implementation observes both viewport and content wrapper, disconnects on unmount, and works with the later independent composer/spacer layout. It extends the original first-child-only observer. Browser animation/render acceptance was not run.',
  ['frontend/src/composables/useStickyBottomOnResize.ts', 'frontend/src/composables/useEmbedChatSession.ts', 'frontend/src/views/chat/index.vue']),
 (22, 'preview', 'ALREADY_PRESENT',
  'buildHtmlPreview inserts a standalone bootstrap before application scripts, preserving document prefix/source bytes; two per-frame Maps emulate localStorage/sessionStorage only when native access throws.',
  'document-preview executes this rendered copy only for artifact source keys; knowledge/attachment HTML remains source text. The iframe has sandbox=allow-scripts without allow-same-origin. The in-memory storage is ephemeral and does not promise persistence or deny network egress.',
  ['frontend/src/utils/htmlPreview.ts', 'frontend/src/components/document-preview.vue']),
 (23, 'preview', 'ALREADY_PRESENT',
  'preparePptxPreview loads a JSZip copy, checks presentation slide count, and removes only missing and unreferenced slide-master overrides after scanning internal .rels with decoded OPC targets; referenced missing masters fail.',
  'Caller checks source key/active state after asynchronous preparation, tracks expected slides, fails zero/partial rendered events, and clears state on cleanup. Stored/downloaded bytes are untouched. JSZip is a runtime dependency; xmldom is a test dependency. Package byte/decompression limits are not added by this fix.',
  ['frontend/src/utils/pptxPreview.ts', 'frontend/src/components/document-preview.vue', 'frontend/package.json']),
 (25, 'upload-ui', 'ALREADY_PRESENT',
  'Global capture handlers prevent browser default file navigation but decline global upload while Settings is open or outside chat/KB-detail routes; settings/skill handlers retain propagation ownership.',
  'The drop handler calls collectDroppedFiles only after this gate; existing KB initialization and chat dispatch remain. Route and settings state are read at event time, clearing drag mask when ownership changes. Tests include teleported/settings and chat/KB paths.',
  ['frontend/src/views/platform/index.vue']),
 (29, 'ui-revert-chain', 'REJECT',
  'The initial colored file badges and enlarged removable chat resource chips were explicitly reverted by 6f98ff80, including removal of file-type-colors.less and reversion of the remove button to a span.',
  'Read both full opposing diffs and final affected sources: the extra getFileIcon/data-file-icon bindings and color mixin are absent; final Input-field still uses the span. Do not reapply the superseded presentation change just because its commit is ancestral.',
  ['frontend/src/components/Input-field.vue', 'frontend/src/views/knowledge/components/DocumentCardView.vue', 'frontend/src/views/knowledge/components/DocumentListView.vue']),
 (30, 'ui-revert-chain', 'ALREADY_PRESENT',
  'The revert removes the colored badge stylesheet, icon bindings, chip size changes, and button-specific focus styles introduced by 42aceb17.',
  'Final card/list components no longer import file-type-colors or use its data attribute; Input-field has the restored span remove control. Accessibility improvements in the reverted button are not delivered and should not be represented as present.',
  ['frontend/src/components/Input-field.vue', 'frontend/src/views/knowledge/components/DocumentCardView.vue', 'frontend/src/views/knowledge/components/DocumentListView.vue']),
 (42, 'upload-ui', 'BETTER_LOCAL',
  'postUpload still budgets at least five minutes and scales by aggregate Blob/File FormData bytes at 10 MiB/min; explicit config.timeout overrides the default.',
  'Final Axios transport handling uses classifyAxiosTransportError with explicit cancellation, ECONNABORTED and ETIMEDOUT classifications rather than the broad original message-regex helper. This avoids labeling cancellation as a network failure; the scaled timeout does not alter server upload limits or guarantee unknown-outcome upload replay safety.',
  ['frontend/src/utils/request.ts', 'frontend/src/utils/requestTimeouts.ts', 'frontend/src/utils/requestError.ts']),
 (43, 'timeline-ui', 'ALREADY_PRESENT',
  'Pipeline offset labels use --kp-offset-position, CSS clamp bounded by available width, ellipsis, and a title carrying the full duration.',
  'Final template and kp-bar-offset stylesheet retain the change after later panel rework. This prevents visual overflow without changing processing durations, task state or authorization. Visual browser verification not run.',
  ['frontend/src/components/knowledge-processing-timeline.vue']),
 (46, 'migrations', 'BETTER_LOCAL',
  'The collision fix separated upstream skill version 104 and checkpoint version 105. Frozen KnowHub uses canonical versioned 003012/003013 and SQLite 003011, mapped explicitly in migration-map.json; checkpoint SQL keeps JSONB/Postgres and TEXT/SQLite behavior.',
  'Current migration-directory loader test remains and normalizes Windows file URL slashes. Inspected canonical mapping and SQL rather than treating disappeared 000105 filenames as missing functionality. Static duplicate-version check is recorded separately; no database migration was run, and deployed dirty/legacy schemas are not certified.',
  ['migrations/migration-map.json', 'migrations/versioned/003013_message_context_checkpoint.up.sql', 'migrations/versioned/003013_message_context_checkpoint.down.sql', 'migrations/sqlite/003011_message_context_checkpoint.up.sql', 'internal/database/migration_versions_test.go']),
 (49, 'chat-stream', 'ALREADY_PRESENT',
  'A new answer event seeds from message.content only when no other nonsuperseded answer event already carries nonblank text, preventing duplicate prior rounds during retry/continuation/finalization.',
  'The final answer switch still creates and indexes events, appends incoming content, and recomposes fullContent. Resume-with-no-events still seeds; superseded answers do not block the seed. The read tests exercise these cases, but no live stream/model API was used.',
  ['frontend/src/composables/useChatStreamHandler.ts']),
 (51, 'database-docs', 'ALREADY_PRESENT',
  'Environment comments and MySQL migration README correctly state that the MySQL script is unwired; the schema doc changes the legacy script core-table count from seven to ten.',
  'Read final initDatabase switch: only postgres and sqlite have branches; default returns unsupported database driver. Doris MySQL protocol use does not provide an application MySQL database. No MySQL schema or production database action was performed.',
  ['.env.example', 'migrations/mysql/README.md', 'website-docs/06-development/02-database-schema.md', 'internal/container/container.go']),
 (53, 'wiki-queue', 'ALREADY_PRESENT',
  'PeekBatch and ClaimBatch retain fail_count-then-id priority. Postgres chooses a per-key anchor via ROW_NUMBER then SKIP LOCKED; SQLite groups eligible keys by MIN(fail_count), MIN(id). Existing fresh-claim exclusion remains whole-key.',
  'Final claimBatch adds explicit knowledge selection and still claims exact eligible IDs. requeueFailedOps increments and releases without resetting fail_count. Least-failed priority prevents retry heads blocking new work; it does not guarantee finite retry delay under endless fresh arrivals, and the SQLite aggregate tie-break is not an identical lexicographic anchor construction.',
  ['internal/application/repository/task_queue.go', 'internal/application/service/wiki_ingest.go']),
 (54, 'share-ui', 'ALREADY_PRESENT',
  'KB detail checks effective org/my_permission before creator/local-admin fallbacks; shared list cards require the grant and isMine:false with a lost permission fails closed. Editor can edit but cannot manage.',
  'Final permissionCanEditKB accepts owner/admin/editor, permissionCanManageKB only owner/admin. Both detail/list import these helpers. UI hiding is not backend enforcement; this does not complete the separate broad #3097/#3408 security audit.',
  ['frontend/src/utils/kbPermission.ts', 'frontend/src/views/knowledge/KnowledgeBase.vue', 'frontend/src/views/knowledge/KnowledgeBaseList.vue']),
 (55, 'upload-ui', 'PARTIAL',
  'Frozen temporaryDocumentExtensions and DEFAULT_VALID_TYPES include xmind, but AttachmentUpload static supportedTypes omits .xmind. The file chooser accept list and preupload includes(ext) check use that list.',
  'Discovery merges available parser types on mount; when discovery fails or has not completed, chat attachment XMind remains rejected. This is a real incomplete branch of the upstream fix, despite its ancestral presence. Existing frontend/backend type tests alone do not cover the current component baseline.',
  ['frontend/src/components/AttachmentUpload.vue', 'frontend/src/utils/fileTypeVerification.ts', 'internal/application/service/temporary_document.go']),
 (56, 'mcp-proxy', 'ALREADY_PRESENT',
  'Nginx has ^~ /mcp/ forwarding unchanged URI through shared HTTP/1.1 streaming config; Vite dev and preview both proxy /mcp/ with one-hour timeouts. CI includes the supplied proxy checks.',
  'Shared config disables buffering/cache, preserves public Host/forwarded headers and does not override Authorization/MCP headers. Bearer auth remains the backend MCP endpoint responsibility. Read tests include POST/GET/DELETE, authorization failures, protocol headers and early SSE delivery; no test gateway/server was started. This does not audit the complete MCP server feature commit.',
  ['frontend/nginx.conf', 'frontend/nginx-api-proxy.conf', 'frontend/vite.config.ts', '.github/workflows/frontend.yml']),
 (57, 'wiki-queue', 'BETTER_LOCAL',
  'Unavailable Wiki handling now calls DrainUnclaimedAndRelease: delete pending ingest and decrement/promote document finalizing slots occur in one DB transaction; failed settlement rolls the deletion back. Freshly claimed sibling keys are excluded whole and retract ops remain.',
  'ProcessWikiIngest calls release for disabled Wiki/missing synthesis model/terminal model resolution. Housekeeping re-arms held KB triggers with per-KB threshold and preserves pending language. finalizeSubtask decrements under count>0 and promotes only finalizing with count=0. This fixes the original delete-then-independent-settlement gap; it is not a blanket certification of all later pipeline commits.',
  ['internal/application/repository/task_queue.go', 'internal/application/repository/knowledge.go', 'internal/application/service/wiki_ingest.go', 'internal/application/service/wiki_ingest_batch.go', 'internal/application/service/knowledge_housekeeping.go']),
 (58, 'pipeline-errors', 'BETTER_LOCAL',
  'Final handoff errors return for retry and mark a retryable span. Abort checks distinguish actual missing/deleting, cancellation, interrupted context and unreadable state; unreadable now stops for retry instead of continuing with a stale row. Vector store resolves before old chunk deletion and returns a retryable unavailable error.',
  'Asynq RecoverMiddleware remains inside dead-letter callback middleware; Lite logic moved to sync_task_executor and calls CallRecovered before retry/final-failure hook. failKnowledgeAtEmbedding returns persistence failures instead of swallowing them. Reviewed the successor behavior for this commit; separate #3696 and the entire task-admission/source-ACL design remain unaudited here.',
  ['internal/application/service/knowledge.go', 'internal/application/service/knowledge_post_process.go', 'internal/application/service/knowledge_process.go', 'internal/middleware/asynqdl/recover.go', 'internal/router/task.go', 'internal/router/sync_task_executor.go']),
 (61, 'chat-time', 'ALREADY_PRESENT',
  'User message <time> displays time-only for today and fullTimestamp for older messages; datetime and full title remain.',
  'Read final template branch. This is display formatting using existing timestamp computation, not a change to stored chronology or retention.',
  ['frontend/src/views/chat/components/usermsg.vue']),
 (62, 'citation-ui', 'ALREADY_PRESENT',
  'Knowledge citation floats receive a --kb class and bounded card dimensions, font/spacing/shadow, wrap-anywhere and reduced-motion handling; web floats retain their template.',
  'Final ChatCitationFloat and shared CSS retain the class and modifier. Titles/content use escaped interpolation. Fetch authorization and citation identity are outside this CSS-only commit.',
  ['frontend/src/components/ChatCitationFloat.vue', 'frontend/src/components/css/chat-citations.less']),
 (63, 'chat-scroll', 'BETTER_LOCAL',
  'The initial overscroll-behavior:none workaround is superseded by 4afda18e: final chat uses contain and an independent absolute composer outside the bouncing scroller.',
  'Read both full diffs and final structure. The reserved content spacer, composer height and scrollbar gutter preserve the last message and alignment. Reapplying none alone would erase intended native message bounce; behavior requires the complete layout chain.',
  ['frontend/src/views/chat/index.vue', 'frontend/src/composables/useChatQuestionMinimap.ts']),
 (65, 'chat-scroll', 'ALREADY_PRESENT',
  'Composer is outside chat_scroll_box and positioned absolutely; ResizeObserver measures composer and scroller, sets reserved height/gutter, and content ::after reserves the composer space.',
  'Question minimap uses scrollPaddingBottom for the overlaid composer. Sticky-bottom observes wrapper changes. Native overscroll is contain; no persistence or access semantics change. Browser bounce/resize verification not run.',
  ['frontend/src/views/chat/index.vue', 'frontend/src/composables/useChatQuestionMinimap.ts', 'frontend/src/composables/useStickyBottomOnResize.ts']),
 (68, 'release-metadata', 'ALREADY_PRESENT',
  'Frozen VERSION, frontend package metadata, website-docs package metadata and Helm appVersion retain 0.8.2/v0.8.2; original diff updates these and matching README/docs examples.',
  'This is historical release metadata, not proof all v0.8.2 features or Helm deploys are accepted. No version rollback/release/deployment is requested or performed.',
  ['VERSION', 'frontend/package.json', 'frontend/package-lock.json', 'website-docs/package.json', 'website-docs/package-lock.json', 'helm/Chart.yaml']),
 (70, 'form-ui', 'ALREADY_PRESENT',
  'wk-popover--form restores 14px/16px padding, minimum/bounded maximum width, bounded height and vertical overflow for five invite/account/password popup surfaces.',
  'Final shared theme and all five call sites retain the modifier; generic menus remain on their own padding/overflow skin. At very narrow viewports the 300px minimum can still be wider than available space. Visual acceptance not run.',
  ['frontend/src/assets/theme/tdesign-overrides.less', 'frontend/src/views/settings/TenantMembers.vue', 'frontend/src/views/settings/UserProfile.vue', 'frontend/src/views/system/CreateUserDialog.vue', 'frontend/src/views/system/ResetPasswordDialog.vue']),
 (75, 'feishu-pagination', 'BETTER_LOCAL',
  'Wiki space/node listings track every returned continuation token and return an error on repeated tokens. Final implementation additionally errors on has_more with a missing token and escapes space/parent/page values.',
  'Client.doRequest is the request boundary; ListWikiSpaces/ListWikiNodes return nil,error rather than a partial successful listing. This preserves safe sync behavior on cycles, with no page-count or global memory bound established by this commit. Tests were read, not run against Feishu.',
  ['internal/datasource/connector/feishu/core/client.go', 'internal/datasource/connector/feishu/wiki/connector.go']),
 (76, 'settings-lifecycle', 'ALREADY_PRESENT',
  'The settings route renders SettingsRouteOutlet returning null; the platform shell retains exactly one Settings component.',
  'The URL route/bookmark/auth metadata remains, while global uiStore controls the single modal. Source tests assert a single shell mount and no router import of Settings.vue; no UI runtime was launched.',
  ['frontend/src/router/index.ts', 'frontend/src/views/platform/index.vue']),
 (78, 'citation-ui', 'ALREADY_PRESENT',
  'botmsg defines props before calling useChatCitationPopover, so the sessionId getter can be evaluated synchronously without temporal-dead-zone failure.',
  'Final shared composable watches getCacheScope with flush:sync and binds/unbinds on lifecycle changes, confirming setup ordering matters. The new test compiles actual SFC callers with the real composable chain, stubbing unrelated imports; this is not a broad citation security certification.',
  ['frontend/src/views/chat/components/botmsg.vue', 'frontend/src/composables/useCitationPopover.ts', 'frontend/src/composables/useChatCitationPopover.ts']),
 (83, 'chat-scroll', 'ALREADY_PRESENT',
  'The stale is-minimap-target binding is absent from final user message rows; data-message-id remains.',
  'Final jumpToQuestion still uses the data attribute (CSS.escape on ID). This removes an undeclared reactive name without dropping minimap jump anchors.',
  ['frontend/src/views/chat/index.vue']),
 (84, 'wiki-fixtures', 'ALREADY_PRESENT',
  'The rewrite continuation fixture uses neutral member/company labels and a 90-row certificate ledger; continuation splits 1..61/62..90 and expects 92 Markdown rows including header and separator.',
  'Read all changed fixture/expectation hunks and final fixture/tests. Logical continuation assertions remain, including final row, source evidence, natural stop and sentinel exclusion. Fixture sanitization is present; provider/model/business acceptance was not run.',
  ['internal/application/service/wiki_page_rewrite_continuation_test.go']),
 (85, 'env-ui', 'ALREADY_PRESENT',
  'EnvVarSettings passes the localized hostTarget string into skillSecretCards; configLabel applies it only to sandbox_config_id host and otherwise falls back to name/id.',
  'The optional parameter preserves legacy unlabeled behavior. This changes a display label, not secret values, environment injection, read permissions or sandbox host access.',
  ['frontend/src/views/settings/EnvVarSettings.vue', 'frontend/src/views/settings/envVarState.ts']),
 (86, 'shutdown', 'PARTIAL',
  'Signal and desktop shutdown avoid manually closing the listener before Shutdown, wait for cleanup completion, split drain/cleanup contexts and continue hooks past deadline. Final process priority is BrowserSkill then FeishuSyncSafety before later hooks.',
  'ResourceCleaner.Cleanup invokes no-argument functions serially and only logs ctx.Err after all hooks; cleanupStepTimeout is per hook and generic callbacks are unbounded. Therefore configured ShutdownTimeout is not a hard total bound even though documentation calls it a total budget. The original race is fixed, while bounded total lifecycle semantics need separate work; no shutdown test server/process was run.',
  ['cmd/server/main.go', 'cmd/desktop/main.go', 'cmd/desktop/app.go', 'internal/container/cleanup.go', 'internal/container/container.go', 'internal/runtime/shutdown.go']),
 (87, 'embed-attribution', 'ALREADY_PRESENT',
  'Backend suggestion matching accepts either exact trimmed suggestion text or a nonempty Host context envelope anchored immediately before the exact suggestion suffix; arbitrary prefix/suffix or empty envelope fails.',
  'ValidateAttribution still loads the suggestion set by current tenant/session and requires ready status and matching question ID. Frontend records click but sets pending attribution only if it actually sends. Host context is untrusted prompt material, never an authorization grant; multiline context parsing is only attribution compatibility.',
  ['internal/application/service/message_suggestion.go', 'frontend/src/views/embed/EmbedChatCore.vue', 'frontend/src/composables/useEmbedChatSession.ts', 'frontend/src/utils/embedContext.ts']),
 (88, 'ci-static', 'ALREADY_PRESENT',
  'Style guard normalizes relative Windows backslashes to forward slashes before exemption checks and reporting.',
  'Final EXEMPT_FILES uses assets/theme/theme.css and countMatches uses the normalized path. This makes the existing scanner portable; it neither broadens exemptions nor proves visual style quality. Static test was not executed.',
  ['frontend/src/assets/theme/styleGuard.test.mjs']),
 (89, 'auth-registration', 'ALREADY_PRESENT',
  'Password registration has three modes: self_serve permits public/invited registration, invite_register only invited registration, and invite_only blocks both. Both handlers resolve the system setting per request. Frontend hides registration until valid config and applies invitation-aware canRegister.',
  'RegisterByInvite validates active invitation, password policy, creates tenantless user then sets invited tenant, accepts token again and repairs to tenantless/delete on failure. LookupByToken checks active/expiry; existing-account acceptance remains independent. DB settings override config/legacy DISABLE_REGISTRATION mapping. OIDC first-login and system-admin creation remain independent. Membership and account changes are compensating operations, not one atomic transaction; token revocation races are mitigated by repeat lookup, not a universal transaction lock.',
  ['internal/handler/auth.go', 'internal/handler/auth_register_by_invite.go', 'internal/application/service/tenant_invitation.go', 'internal/application/service/system_setting.go', 'internal/config/config.go', 'frontend/src/views/auth/Login.vue', 'frontend/src/views/auth/registrationPolicy.ts', 'frontend/src/api/auth/index.ts']),
 (90, 'ci-static', 'ALREADY_PRESENT',
  'DocReader verify job explicitly uses ubuntu-24.04, replacing ubuntu-latest.',
  'Read final workflow: Python version/uv locked sync, native fixtures, Playwright dependencies, Python suite and Go client tests remain in the job. Pinned image selection is present; no CI result or package-install success is inferred and no server was started.',
  ['.github/workflows/docreader.yml']),
]

# Exact final-tree ranges read for the substantive conclusions. Automated
# capture below binds these ranges; it is not a claim the rest of each file was read.
RANGES = {
 'internal/utils/security.go': [(118,175)],
 'internal/utils/taskid.go': [(65,91)],
 'internal/application/service/file/factory.go': [(26,46)],
 'internal/application/service/storagebackend.go': [(195,222)],
 'internal/application/service/knowledge_faq_import.go': [(45,64),(157,176),(188,210),(250,256),(292,309)],
 'internal/application/repository/wiki_page.go': [(43,85),(469,481)],
 'internal/application/service/kbshare.go': [(74,125)],
 'internal/handler/im.go': [(225,274)],
 'frontend/src/components/SessionSidebarRow.vue': [(1,28),(122,146)],
 'frontend/src/utils/request.ts': [(23,58),(126,160),(206,244),(255,277)],
 'frontend/src/api/system/index.ts': [(408,438)],
 'frontend/src/views/system/createUserDialogState.ts': [(1,100)],
 'frontend/src/components/IMChannelPanel.vue': [(1053,1085)],
 'frontend/src/utils/optionalString.ts': [(1,3)],
 'frontend/src/stores/editorResources.ts': [(79,105)],
 'frontend/src/stores/storageEngineAccess.ts': [(1,18)],
 'frontend/src/composables/useStickyBottomOnResize.ts': [(1,43)],
 'frontend/src/components/document-preview.vue': [(368,382),(470,510),(515,543),(921,936),(960,965)],
 'frontend/src/utils/htmlPreview.ts': [(1,68)],
 'frontend/src/utils/pptxPreview.ts': [(1,65)],
 'frontend/src/views/platform/index.vue': [(1,15),(128,175)],
 'frontend/src/components/Input-field.vue': [(2742,2753),(3217,3245)],
 'frontend/src/utils/requestTimeouts.ts': [(1,52)],
 'frontend/src/utils/requestError.ts': [(1,12)],
 'frontend/src/components/knowledge-processing-timeline.vue': [(1825,1837),(2873,2896)],
 'migrations/migration-map.json': [(451,478),(697,714)],
 'migrations/versioned/003013_message_context_checkpoint.up.sql': [(1,7)],
 'migrations/versioned/003013_message_context_checkpoint.down.sql': [(1,1)],
 'migrations/sqlite/003011_message_context_checkpoint.up.sql': [(1,3)],
 'internal/database/migration_versions_test.go': [(1,25)],
 'frontend/src/composables/useChatStreamHandler.ts': [(905,952)],
 'internal/container/container.go': [(851,921)],
 'internal/application/repository/task_queue.go': [(211,242),(280,403),(448,497)],
 'internal/application/service/wiki_ingest.go': [(800,829),(1030,1090),(1478,1538)],
 'internal/application/service/wiki_ingest_batch.go': [(431,486)],
 'internal/application/service/knowledge_housekeeping.go': [(767,820),(875,934)],
 'internal/application/repository/knowledge.go': [(804,846)],
 'frontend/src/utils/kbPermission.ts': [(1,23)],
 'frontend/src/views/knowledge/KnowledgeBase.vue': [(323,361)],
 'frontend/src/views/knowledge/KnowledgeBaseList.vue': [(1334,1352)],
 'frontend/src/components/AttachmentUpload.vue': [(50,75),(98,121),(270,278)],
 'frontend/src/utils/fileTypeVerification.ts': [(1,45)],
 'internal/application/service/temporary_document.go': [(88,104),(231,263)],
 'frontend/nginx.conf': [(208,219)],
 'frontend/nginx-api-proxy.conf': [(1,31)],
 'frontend/vite.config.ts': [(130,144),(165,178)],
 'internal/application/service/knowledge.go': [(471,524)],
 'internal/application/service/knowledge_post_process.go': [(325,347)],
 'internal/application/service/knowledge_process.go': [(293,340),(450,480)],
 'internal/middleware/asynqdl/recover.go': [(1,36)],
 'internal/router/task.go': [(277,286)],
 'internal/router/sync_task_executor.go': [(195,242)],
 'frontend/src/views/chat/components/usermsg.vue': [(43,51)],
 'frontend/src/components/ChatCitationFloat.vue': [(1,37)],
 'frontend/src/components/css/chat-citations.less': [(153,187)],
 'frontend/src/views/chat/index.vue': [(28,32),(108,129),(150,181),(585,617),(618,626),(1894,1960)],
 'frontend/src/composables/useChatQuestionMinimap.ts': [(107,127)],
 'frontend/src/assets/theme/tdesign-overrides.less': [(24,45)],
 'internal/datasource/connector/feishu/core/client.go': [(696,800)],
 'frontend/src/router/index.ts': [(24,30),(132,142)],
 'frontend/src/views/chat/components/botmsg.vue': [(198,253)],
 'frontend/src/composables/useCitationPopover.ts': [(232,260)],
 'frontend/src/views/settings/envVarState.ts': [(151,158),(196,212)],
 'frontend/src/views/settings/EnvVarSettings.vue': [(438,447)],
 'internal/container/cleanup.go': [(1,135)],
 'cmd/server/main.go': [(96,149)],
 'cmd/desktop/main.go': [(268,345)],
 'cmd/desktop/app.go': [(17,48)],
 'internal/runtime/shutdown.go': [(1,50)],
 'internal/application/service/message_suggestion.go': [(220,284)],
 'frontend/src/views/embed/EmbedChatCore.vue': [(365,371)],
 'frontend/src/composables/useEmbedChatSession.ts': [(248,258),(398,410)],
 'frontend/src/utils/embedContext.ts': [(1,12)],
 'frontend/src/assets/theme/styleGuard.test.mjs': [(16,21),(94,108)],
 'internal/handler/auth.go': [(88,113),(179,193),(909,934)],
 'internal/handler/auth_register_by_invite.go': [(125,247)],
 'internal/application/service/tenant_invitation.go': [(549,631)],
 'internal/application/service/system_setting.go': [(136,153)],
 'internal/config/config.go': [(315,330),(744,756),(1017,1042)],
 'frontend/src/views/auth/registrationPolicy.ts': [(1,4)],
 'frontend/src/api/auth/index.ts': [(262,286)],
 '.github/workflows/docreader.yml': [(1,153)],
}

def main():
    assert git('rev-parse', 'HEAD').strip() == FROZEN
    assigned = json.loads((ROOT / 'assigned.json').read_text(encoding='utf-8'))
    assert len(assigned['records']) == 90
    shared = ROOT.parent / 'semantic-reviews.json'
    old = json.loads(shared.read_text(encoding='utf-8'))
    known = old['commits']
    assert len({r['commit'] for r in assigned['records']}) == 90
    assert not set(known).intersection(r['commit'] for r in assigned['records'])
    tree = {}
    for line in git('ls-tree', '-r', FROZEN).splitlines():
        meta, path = line.split('\t', 1)
        tree[path] = meta.split()[2]
    upstream_tree = {}
    for line in git('ls-tree', '-r', UPSTREAM).splitlines():
        meta, path = line.split('\t', 1)
        upstream_tree[path] = meta.split()[2]
    sources = {}
    for path, ranges in RANGES.items():
        assert path in tree, path
        content = git('show', f'{FROZEN}:{path}').splitlines()
        sources[path] = {'blob': tree[path], 'ranges': [
            {'start': a, 'end': min(b, len(content)),
             'text': '\n'.join(f'{i+1}: {content[i]}' for i in range(a-1, min(b, len(content))))}
            for a,b in ranges]}
    write('source-evidence.json', {'source_sha': FROZEN, 'inspection_kind': 'human-read bounded final code ranges; not whole-file certification', 'paths': sources})
    commits = {}
    coverage = []
    notes = {n[0]: n for n in NOTES}
    for index, row in enumerate(assigned['records'], 1):
        sha = row['commit']
        diff = next((ROOT / 'diffs').glob(f'{index:02}-*'))
        item = {'index': index, 'commit': sha, 'subject': row['subject'],
                'diff': diff.relative_to(ROOT).as_posix(), 'diff_sha256': hashlib.sha256(diff.read_bytes()).hexdigest(),
                'diff_lines': len(diff.read_text(encoding='utf-8').splitlines()),
                'status': 'REVIEWED' if index in notes else 'PENDING',
                'actual_full_diff_read': index in notes,
                'historical_presence_evidence_not_semantic_proof': row['presence_evidence']}
        if index not in notes:
            item['remaining'] = 'Full commit diff and final caller/security/dependency chain not exhaustively read; raw diff capture is not semantic completion. Do not add to reviewed count.'
            if index in [2,18,47,48]:
                item['remaining'] += ' Priority security/sandbox/resource-access review must include every changed handler/tool/repository/test path; partial inspection is insufficient.'
            if index in [59,60,74]:
                item['remaining'] += ' Final code was consulted for #3444/#3557 predecessors only; this distinct commit must still receive its own full-diff review.'
            coverage.append(item)
            continue
        _, group, decision, behavior, dependency, paths = notes[index]
        item.update(group=group, final_paths=paths, evidence_ranges=[p for p in paths if p in sources])
        coverage.append(item)
        commits[sha] = {
            'decision': decision, 'semantic_review': 'REVIEWED', 'reviewed_local_sha': FROZEN,
            'upstream_final_sha': UPSTREAM, 'reviewed_upstream_paths': row['paths'],
            'local_blobs': {p: tree[p] for p in paths if p in tree},
            'upstream_final_blobs': {p: upstream_tree[p] for p in row['paths'] if p in upstream_tree},
            'evidence_document': f'closeout-batch-2/modules/{group}.md',
            'difference': behavior, 'local_behavior': behavior,
            'dependency_review': dependency,
            'risk': 'Read-only source conclusion. ' + dependency,
            'validation': 'SOURCE_REVIEW_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN',
            'validation_evidence': ['closeout-batch-2/source-evidence.json', f'closeout-batch-2/{item["diff"]}'],
            'coverage': {'batch': 2, 'index': index, 'group': group, 'full_actual_diff_read': True,
                         'bounded_final_path_ranges': item['evidence_ranges'], 'new_review': True},
        }
    assert len(commits) == len(NOTES) == 41
    write('semantic-review-fragment.json', {'schema_version': 1, 'commits': commits})
    write('coverage.json', {'source_sha': FROZEN, 'upstream_final_sha': UPSTREAM,
                           'assigned': 90, 'new_reviewed': len(commits), 'pending': 90-len(commits),
                           'previous_972_modified': False, 'records': coverage})
    write('completed-commits.json', [c['commit'] for c in coverage if c['status'] == 'REVIEWED'])
    write('unfinished-commits.json', [c for c in coverage if c['status'] == 'PENDING'])
    shared_names = ['semantic-reviews.json', 'commit-inventory.json', '01-upstream-feature-matrix.md']
    protection = {name: hashlib.sha256((ROOT.parent/name).read_bytes()).hexdigest() for name in shared_names}
    overlaps = {}
    for f in pathlib.Path('C:/Users/admin/AppData/Local/Temp/knowhub-20261206-closeout').glob('audit-*.json'):
        other = json.loads(f.read_text(encoding='utf-8-sig'))
        overlaps[f.name] = sorted({r['commit'] for r in assigned['records']} & {r['commit'] for r in other['records']})
    assert not overlaps.get('audit-1.json') and not overlaps.get('audit-3.json')
    duplicate_versions = {}
    for dialect in ['versioned','sqlite']:
        grouped = collections.defaultdict(list)
        for f in (REPO/'migrations'/dialect).glob('*.sql'):
            parts = f.name.split('_',1)
            if parts[0].isdigit(): grouped[(int(parts[0]),f.name.split('.')[-2])].append(f.name)
        duplicate_versions[dialect] = [v for v in grouped.values() if len(v)>1]
    assert not any(duplicate_versions.values())
    write('validation.json', {'frozen_head_verified': FROZEN, 'historical_inventory_baseline': assigned['historical_inventory_baseline'],
                            'historical_baseline_is_not_current_revalidation': True, 'existing_review_count': len(known),
                            'existing_reviews_revalidated': 0, 'shared_file_sha256_at_evidence_generation': protection,
                            'interbatch_intersections': overlaps, 'migration_static_duplicate_versions': duplicate_versions,
                            'tests': 'NOT_RUN', 'servers': 'NOT_STARTED', 'model_api': 'NOT_USED', 'deployments': 'NOT_RUN',
                            'applicable_rules': 'No AGENTS.md or AGE2TS.md in this checkout ancestor chain; only nested cli/AGENTS.md exists and cli source was not modified/read for conclusions.',
                            'limitations': '41 complete per-commit source reviews; 49 unfinished. This is an incomplete assignment, not 90/90 closeout.'})
    modules = collections.defaultdict(list)
    for n in NOTES: modules[n[1]].append(n)
    (ROOT/'modules').mkdir(exist_ok=True)
    for group, rows in modules.items():
        out = [f'# {group}', '', f'Frozen source: `{FROZEN}`. Source review only; no tests/server/model/deployment.', '',
               'Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.', '']
        for index, _, decision, behavior, dependency, paths in rows:
            r=assigned['records'][index-1]
            out += [f'## {index}. {r["commit"]} — {decision}', '', r['subject'], '', behavior, '', dependency, '',
                    'Final source: ' + ', '.join(f'`{p}`' for p in paths) + '.', '',
                    f'Actual full diff: [{index:02}]({"../"+next((ROOT/"diffs").glob(f"{index:02}-*")).relative_to(ROOT).as_posix()}).', '']
        (ROOT/'modules'/f'{group}.md').write_text('\n'.join(out),encoding='utf-8')
    print(json.dumps({'reviewed':len(commits),'pending':90-len(commits),'decisions':dict(collections.Counter(r['decision'] for r in commits.values()))}))

if __name__ == '__main__':
    main()
