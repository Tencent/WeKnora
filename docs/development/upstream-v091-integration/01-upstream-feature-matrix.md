# Upstream full commit coverage

## Batch147 source checkpoint

Frozen local source `736519fabaa59e60d5d334fdde93dc1e9214511a`; upstream final `71c32af9273482e0dad013d0e3bea2f4d719516c`. Registry: **801 REVIEWED / 0 STALE**; complete1242 inventory: **441 PENDING**; original853 UNRESOLVED cohort: **66 PENDING**.

This batch first publishes12 original commits:5 first independent whole-original reviews and7 prior-private revalidations/revisions. It also rebinds33 existing registry records to reviewed current source; rebinding and purpose reclassification add0 original reviews. See [the concentrated batch report](147-module-batch-source-review.md) and [source receipts](evidence/batch147-source-coverage.json).

**SOURCE_REVIEW_ONLY.** This writer runs no tests or services. Business A/B remains NOT_RUN. Root-managed release evidence supplies runtime/deployment status; this batch does not create runtime PASS claims. The production dfcc baseline remains unchanged as reported by root.


| Commit | Interval | Original presence | Semantic review | Decision | Domain | PR | Subject |
|---|---|---|---|---|---|---|---|
| 2d6b84cb23ce | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(session): show owner badge for API sessions in sidebar |
| 5b057af4674a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(agent): web_fetch 兼容 LLM 双重序列化的 items 参数 |
| 7c4b5f1bfef7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | feat(miniprogram): add zh/en i18n, tab icons, and base library compatibility |
| 2834e6dcf61c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3001 | fix: widen audit log drawer (#3001) |
| d5cb842580d4 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3033 | feat(agent): unify sandbox tools and drop host preloaded skills (#3033) |
| e847114d19b5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(feishu): preserve images embedded in post messages |
| df7e84eb302b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(message): log why chat history indexing was skipped |
| 1e36e071ec15 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 2989 | feat(mcp): add per-tool enable toggle (#2989) |
| 816bb3c98235 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(session): show in-progress status in the sidebar |
| dcc89d4b2df9 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3034 | feat(system): add admin UI for creating users (#3034) |
| 3d3bb7f6d1ac | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3039 | fix(system): keep one-time create-user passwords and copy full account details (#3039) |
| 316db899d824 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(security): reject traversal in local prefixes, task IDs, and wiki sort |
| b037e2626071 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3064 | fix(chat): keep OCR/caption text of scanned-page image hits in merge (#3064) |
| 4fb0b0871957 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | BETTER_LOCAL | models | 3063 | fix(initialization): pass stored ExtraConfig to model connection test |
| 801005f736b5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(knowledge): keep long non-ASCII folder names valid UTF-8 |
| 160c806b946a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | feat(datasource): keep the source document's last-modified time through ingestion |
| 84f234564154 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): finish knowledge base tour without creating a knowledge base |
| 524deeaad533 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3067 | feat(sandbox): run sandboxed execs as root by default (#3067) |
| 7d5c13ba8e63 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(organization): 修正成员权限说明中编辑角色的共享知识库权限 |
| 6f5a9c8c3124 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(frontend): expose HTTP status on API responses via $httpStatus |
| fee252e936e6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3047 | refactor(system): extract reset-password popup into ResetPasswordDialog (#3047) |
| 91a24fc37657 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 2997 | fix: sanitize qdrant string payloads (#2997) |
| 01377b686c7f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix: persist cleared IM knowledge bases |
| 25a930b9a092 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(preview): stop routing legacy .doc/.ppt to the OOXML previewers |
| f7cc5969e3bf | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | other |  | feat(mcp): add manual knowledge update tool |
| 2544fedcd356 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix: report embedding dimension mismatches |
| 25fcbb9401ec | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | BETTER_LOCAL | wiki |  | fix(wiki): treat rate-limit-shaped 403 responses as transient |
| 5fa50711e27a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(ui): prevent invite registration form header overlap |
| 86136b25e3eb | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3069 | fix(session): serve org-shared KB images through the message file proxy (#3069) |
| 02c1759044fb | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(knowledge): confirm document deletion before reporting success |
| 5f98eaadaa35 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | frontend |  | fix(preview): lazy-load markdown images without dropping data URIs |
| 5be8d13fc625 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3081 | feat(integrations): add CLI setup page (#3081) |
| 9e8673816e94 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | wiki |  | fix(wiki): keep folder names that look like page-type labels when placing pages |
| 384fbcf7ede8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): project create-user HTTP status onto a 'created' flag |
| c591f16d539a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | refactor(system): drop idempotent flag from create-user response body |
| 1c448bf72c6b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3082 | fix(chat): send one completion-token field per provider (#3082) |
| 6f0ed94a47c5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3080 | feat(i18n): add Japanese (ja-JP) locale support (#3080) |
| 071a87d5f767 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(i18n): proofread ja-JP locale strings |
| 6a5586043162 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3074 | feat(ui): multi-stage Docker frontend build (no host npm) (#3074) |
| 061df8efdc25 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3083 | feat(datasource): persist source created time; Feishu uses content edit time for source_updated_at (#3083) |
| bd6c4a9b96c3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3028 | fix(frontend): recover the chat stream from an expired access token (#3028) |
| bd7aa4011914 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | wiki |  | fix(wiki): make the category_path directory filter match on SQLite |
| 15727591a7c7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3036 | feat(web-search): add Bocha AI Search provider (#3036) |
| df7d871af08d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(i18n): restore natural Japanese in proofread strings |
| 647848f3954d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3086 | fix(agent): improve web search and persistent page reading (#3086) |
| ef9cbf456d04 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | evaluation | 3095 | docs: update website guides and improve writing style (#3095) |
| 694f0413ddc3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | refactor(agent): discover and invoke MCP tools on demand |
| a57e97c4e1f8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): keep agent editor dependency loading alive for contributors |
| e18cf138a3e9 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix: remove GPL converter and bundle third-party license sources |
| 3d81b977f12f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | evaluation | 3097 | refactor(resource-access): unify scoped authorization and transfer recovery (#3097) |
| 277d6ee851c1 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3110 | feat(sandbox): add an interactive terminal and files tab beside chat (#3110) |
| 4d95cd4581a8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3113 | fix(mcp): require schema discovery before calls and render tool results (#3113) |
| 8d7298fb5d75 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3092 | fix(graph): feed OCR chunks to graph extraction instead of image-link placeholders (#3092) |
| 3e6010e7cd39 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3117 | docs: add English and bilingual product tours to READMEs (#3117) |
| 85b76d1a3012 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3118 | feat(mcp)!: persist tool catalogs and add guided configuration (#3118) |
| 918c20342cb2 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(skills): accept UTF-8 BOM in skill manifests |
| 73462de222d6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | feat(mcp)!: streamline setup and use short routing handles |
| 4b04cd83eef4 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | fix(mcp): normalize JSON-encoded argument envelopes |
| fbaff900a09b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3123 | feat(chat): append messages to a running agent turn (#3123) |
| 3ab6d3940d15 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3128 | feat(sandbox): unify the interactive PTY prompt and reconnect running sandboxes (#3128) |
| 5cf093706ebe | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(chat): preserve steering continuity and composer focus |
| e0ee15807c13 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(embed): add missing conversationTime and referencesDrawer i18n keys for all locales |
| 0f3ffbe4924d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(chat): refine sandbox artifact panel interactions |
| b01abb6374e8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(chat): reconcile steered messages and artifact ownership |
| 79f6d4e269ce | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(chat): prevent pending steer messages from jittering during streaming |
| a826a1f12c47 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(skills): verify runtime prerequisites and support installer steering |
| 2d7df096ca30 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(skills): pin install guidance and generalize runtime prompts |
| b60351f86128 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3144 | fix(agent): prevent MCP answers from citing unrelated KB sources (#3144) |
| 1c16db3d26b6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(preview): improve keyboard scrolling and fullscreen controls |
| 7b36b4315efa | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(preview): align header controls and artifact cards |
| 80c7b2f2bd36 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(preview): support storage in sandboxed HTML artifacts |
| 5db13a131e10 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3157 | feat(faq): filter entries by enabled status (#3157) |
| 01205b3d56c1 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3181 | feat(sandbox): add safe live file management to session sandboxes (#3181) |
| 72581cb46261 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3 | Revert "feat(sandbox): add safe live file management to session sandboxes (#3…" |
| 8c2c97612784 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(agent): honor MCP service advanced_config.timeout for CallTool window |
| 7e53c3167164 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3180 | feat(browser): connect local Chrome with task controls and display modes (#3180) |
| 7a98a8e3de5a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3193 | feat(browser): polish connection settings, open tasks in a new window, and streamline prompts (#3193) |
| 081851c6b880 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(browser): support human handoffs and resume interrupted tasks |
| 3910cfb1172b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3206 | fix(browser): complete task cancellation, screenshots, and result display (#3206) |
| eeaaa7f64cd2 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(preview): repair PptxGenJS slide masters so previews render |
| 3db7fd53897b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(tracing): keep sandbox RPC spans under their owning operations |
| a799f23b2651 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | feat(sandbox): stream live shell and install command output |
| 815d32d3a997 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(sandbox): use E2B BuildID as template version |
| 462999ec3f5c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | feat(browser): add picture-in-picture task preview |
| fd7fa6a7d407 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | schema | 3224 | fix(memory): preserve extraction progress and atomic memory updates (#3224) |
| 17f893865d4d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(memory): rank memories by the query, not by importance |
| e42f09d5359e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(datasource): validate replacement credentials before saving |
| 801ae18f91b3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(embed): enforce host origin allowlists on framed pages |
| 935b456c3c75 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(skills): isolate skill drops from global file uploads |
| fbad5b3730f3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | fix: improve model editor connection tests and save flow |
| 350b2ab364ed | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3235 | fix(milvus): support multilingual BM25 retrieval (#3235) |
| fc2c12e8ec08 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | models | 3242 | fix(models): protect auto-tag model references |
| 1f82fbc9b5e6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(datasource): preserve distinct GitLab files during deduplication |
| 5d3114fc9e57 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 2313 | feat(datasource): add DingTalk Docs integration with safe sync and localization (#2313) |
| 98e216841cf7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(im): recover stale Yunzhijia WebSocket connections |
| 6ccc5cedf11d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3245 | feat(sandbox): add a graphical desktop to session sandboxes (#3245) |
| b94612a7ecf2 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3230 | fix(agent): PUT no longer erases the avatar, and driver errors stay server-side (#3230) |
| a84f86689265 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(i18n): add missing MCP OAuth locale keys |
| f8daa8d785cd | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(retrieval): floor ES script_score cosine at 0 to stop 400s on negative similarity |
| 86f090347304 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix: report qdrant update failures |
| 780f2beb5af3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(agent): stop emitting terminal answer events for retryable empty stops |
| 9d67a0eb4d83 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3109 | fix: clean up wiki data when deleting knowledge base (#3109) |
| e1bbc50b6ebc | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(feishu): preserve active streams during long-running QA |
| 1ef38fdb8b19 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | feat(mcp): pass fileName and folder filters to knowledge APIs |
| ffe1d7302bad | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(im): stop streaming when agent execution completes |
| 86d245d89252 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | feat(helm): expose the upload size limit as global.maxFileSizeMB |
| 90e3977714a0 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | test(datasource): keep yuque and ima config tests off live DNS |
| b23ae055feef | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3261 | fix(im): finalize replies after agent QA returns (#3261) |
| d8126455eaa5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(knowledge): allow XMind files in knowledge imports |
| e07e782b20dd | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(im): preserve errors emitted after agent completion |
| bca3a9f448e9 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3273 | fix(storage): use virtual-hosted addressing for OBS bucket requests (#3273) |
| 42aceb17fba0 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(ui): distinguish file types and enlarge chat resource chips |
| 6f98ff80c318 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | Revert "fix(ui): distinguish file types and enlarge chat resource chips" |
| 06e802247661 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3297 | feat(website): add product homepage and unified docs deployment (#3297) |
| 01f0700b356b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3287 | feat(datasource): add Confluence sync (#3287) |
| 419ff2507c25 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | feat(knowledge): add in-place file replacement primitive |
| 079e96ae64b7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(knowledge): make in-place file replacement race-safe |
| a7d35452972f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3300 | feat(knowledge): add batch file downloads (#3300) |
| 2bc1261b8763 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | chore: remove vendored archives and unused Python helpers |
| d7ccd5ba517c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3305 | fix: align client sessions and integration request handling (#3305) |
| d5efe5cedde7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3314 | feat(website): add WeChat and Tencent Cloud usage options (#3314) |
| bfa7f0ed6967 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | refactor(frontend): remove unused components and share tag selection logic |
| 5bcc43d728a2 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | refactor(frontend): share skill installer model configuration |
| f2606629b320 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | refactor(frontend): share skill install progress subscriptions |
| 84c9871d16f9 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(browser): align BrowserSkill 0.3.0 and repair task lifecycle |
| 38fee1e1f721 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(milvus): preserve keyword retrieval scores |
| d8be87d94082 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3343 | fix(retrieval): bound keyword-only BM25 scores before rerank (#3343) |
| 55ec13ac4144 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(knowledge): stop deleting rows from blocking duplicate uploads |
| e80f5dfbc799 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | feat(web-search): add Serply provider |
| 0ad08d41be7c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(repository): make message keyword search work on SQLite and MySQL |
| fc7f37da9b6d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(skills): stop racing background install in retry tests |
| c9d5987a5d7b | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | models | 3336 | fix(initialization): stamp the KB's tenant onto created models |
| 42e61639819d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3304 | feat(session): fork conversations from a historical user message (#3304) |
| b3d3851ca175 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(chat): refine fork feedback and user message actions |
| 8fbee673e69d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(browser): soften handoff UI and prevent preview overlay flicker |
| d645334d08e3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | refactor(frontend): share citation popover lifecycle |
| 38be45c9d1c3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | refactor: remove unused private Go helpers |
| 10973ed32146 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | test: isolate fork reset Git environment |
| 5780cb0a71b1 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3356 | fix(sandbox): separate file access from artifact publishing (#3356) |
| 820a14dafa0e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | refactor(datasource): share connector filename sanitization |
| 559ad532ae58 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | refactor(frontend): consolidate knowledge tag filters and remove stale styles |
| fa56b5b9322f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(docker): upgrade ParadeDB for CPUs without AVX2 |
| 1c43934e530d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | perf(sandbox): reduce redundant remote calls |
| ac4dd59712b6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | test(mcp): stabilize concurrent policy updates on SQLite |
| 105c177b8007 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(knowledge): make document summary generation optional |
| 2514e42420a6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs: remove unsupported Homebrew installation guidance |
| 68d99d7d2111 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | schema | 3369 | perf(chunk): speed up chunk ingestion and batch updates (#3369) |
| 182f67bd86c0 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3372 | refactor(modelcontext): consolidate source_refs parsing, fixed data_analysis table, and identifier leak report (#3372) |
| 5574ebc0118e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3370 | feat(knowledge): derive knowledge base descriptions from document profiles (#3370) |
| 76a19f14c4ae | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3371 | feat(mcp): add built-in MCP server with per-workspace endpoints (#3371) |
| 8b1a64004d4a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(mcp): show the endpoint token as the drawer's second step |
| b4aa5bbe8db0 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3376 | refactor(frontend): style consistency pass — shared shells, tokens, unified confirmations (#3376) |
| c8ebb9ed96fa | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3367 | fix(knowledge): recover stranded deleting rows and align the KB count (#3367) |
| e3ac49cace44 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(agent): report failed tool executions as tool_result, not error |
| 6db8fdd60172 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3384 | feat(artifacts): artifacts library page backed by a message_artifacts table (#3384) |
| 92e7c0ab37bb | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3381 | refactor(agent): consolidate knowledge retrieval tools into search_knowledge, read_document, list_documents (#3381) |
| a8aa19f721f4 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): scale upload timeout with payload size |
| ad5d6a8fc2e7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | fix(agent): make read_document queries keyword-based and bound its pages |
| 62bb9da270f7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(agent): score search_knowledge reranks with the document title |
| 2a6e5dcbb2c3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(agent): allow keyword retry after search_knowledge rerank rejection |
| a9c85fd17ed1 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): keep pipeline offsets within chart bounds |
| 9d508c1c7a6a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3399 | feat(frontend): show overall progress for knowledge file uploads (#3399) |
| 2be7bd40631d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3400 | fix(agent): search bound knowledge bases before answering, and pass suggested-question origins (#3400) |
| aaec920a9cf9 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3405 | feat(audit): 知识库活动记录对 API Key 操作额外显示 Key 名称 (#3405) |
| 68e6c03dc44e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3406 | fix(skills): upgrade outdated sandbox skills without rolling back the catalog or taking them offline (#3406) |
| 62f7da5eea3c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3407 | feat(agent): persist compaction checkpoints across turns (#3407) |
| 473c8726bbdd | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3404 | fix(chunking): 修复内联 HTML 表格与保护模式导致的超长 chunk (#3404) |
| 2a40cc37c016 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | schema |  | fix(migrations): renumber the context checkpoint migration to 000105 |
| db8e7611be76 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3408 | fix(security): close cross-workspace access paths in shared spaces (#3408) |
| 03d9d66a1ff9 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3413 | feat(agent): size agent history by the window and calibrate token estimates (#3413) |
| b82fd6c0f993 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3416 | fix(security): close the low-severity shared-space findings (#3416) |
| 2a6a9c251734 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3420 | fix(ui): 优化知识库文档交互与对话布局 (#3420) |
| a46a3c599678 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3427 | fix(ui): 优化对话布局、导航与产物和引用展示 (#3427) |
| aea51ecb6250 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(wiki): batch taxonomy embeddings instead of one request per set |
| ca88fe74aebe | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(embedding): preserve batching and concurrency limits for WeKnoraCloud |
| eec236b27f96 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(ui): 优化资源卡片、标签分组与共享空间创建布局 |
| e986579731c5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | refactor(ui): 清理资源列表废弃组件和无效样式 |
| 014f95f1394a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3430 | fix(ui): 统一资源图标并调整会话分叉标识 (#3430) |
| a5bdf82a02f8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3368 | fix(storage): let object storage transfers outlive 30 seconds (#3368) |
| 1b360305028f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | perf(chat): replay a stored stream a segment at a time |
| d3ed78313faf | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(compose): target configured database in dev healthcheck |
| fca1cd06f818 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(ima): traverse subfolders using list response media IDs |
| 7ea5bf434950 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3291 | fix(image): stop appending KB custom instructions to the OCR prompt OCR提示词不再错误的附加图片解析用户自定义提示词 (#3291) |
| 640e356e3117 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(browser): rebase BrowserSkill patches and use native session lifecycle |
| 5c5d46d9fb55 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(ui): add resource list title icons and highlight shared filter |
| 562b131e6c6c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3419 | fix(qdrant): treat a missing dimension collection as an empty delete target (#3419) |
| bcfb6dfc1253 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3440 | fix(storage): keep the SSRF redirect policy on the KS3 client (#3440) |
| 68e21b6e7473 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3385 | docs(env): warn against SEARXNG_PORT colliding with APP_PORT (#3385) |
| 110134f1878c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3433 | test(im): close the lifecycle test database and keep its name unique (#3433) |
| 1e4389bb2186 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3418 | fix(wiki): clarify alias matching rules in deduplication prompt (#3418) |
| 3017145102a7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3386 | fix(frontend): stop seeding new answer events with prior-round text (#3386) |
| a163bab32f75 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(knowledge): rework the parse timeline panel's layout and failure card |
| 9e0c28fbc93f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3447 | feat(artifacts): let users delete generated files (#3447) |
| eaca7364cd77 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3445 | fix(knowledge): stop two parse paths from stranding a row in processing (#3445) |
| 093c16cbb367 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3449 | fix(agent): end the turn when the completion cap truncates an answer (#3449) |
| a62a51e6b022 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | schema |  | docs(db): stop claiming MySQL is a supported DB_DRIVER |
| 7fa6f028fcea | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3467 | feat(chat): rework the saved-answer Markdown editor (#3467) |
| 9b0b0910ba5a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | ci(lint): filter new issues from git instead of the PR patch API |
| d4b9fd0c72e3 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3469 | feat(session): in-place rewind with workspace checkpoint reset (#3469) |
| 50bbf9ad5f7a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3484 | fix(embedding): two wire-level bugs in the remote embedders (#3484) |
| c40a9dd1940f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3470 | refactor(models): rebuild vendor integration on protocol + catalog + vendor layers (#3470) |
| 9aa63c866ff4 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3489 | fix(models): correct four vendor request shapes that contradict the docs (#3489) |
| d6c7665cb581 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3488 | refactor(rerank): move the wire formats into protocol packages, and correct the vendor facts (#3488) |
| 9030f556f2da | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3500 | refactor(embedding): move the wire formats into protocol packages, and correct the vendor facts (#3500) |
| 13d0b9f94a7e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3444 | fix(queue): order ClaimBatch by fail_count so retries cannot starve new work (#3444) |
| a3c7be10ca6f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3475 | fix(agent): scope the @Skill and @MCP pickers to the agent that will run (#3475) |
| 2f2bcc7aa7e8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 2582 | fix(suggestion): avoid echoing the current query (#2582) |
| e3d52e835301 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 2860 | fix(wiki): skip ambiguous single-Han auto-links (#2860) |
| 07a5af673ec5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 2859 | fix(graph): increase entity extraction output budget (#2859) |
| 07e6e2984a49 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3103 | fix(knowledge): hide mutation controls on read-only shared knowledge bases (#3103) |
| 5036062355da | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | wiki |  | fix(wiki): degrade gracefully when revision snapshot is missing |
| 911a1490ead2 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | BETTER_LOCAL | wiki | 3292 | fix(wiki): enrich cited chunk content with image captions in Reduce phase 实体/摘要页面引用子块时同样使用富文本内容 (#3292) |
| 2c5f90b78e2c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | chore: remove empty root package-lock.json |
| 7d688cb8d360 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3472 | feat(localsandbox): add host OS sandbox core and macOS Seatbelt backend (#3472) |
| 4a9aa06274e6 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3503 | refactor(asr): move the wire format into protocol packages, and cover every vendor whose docs offer ASR (#3503) |
| f307d3dc942c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3495 | fix: remove temp file when TempFileContext write fails inside __enter__ (#3495) |
| cab16dcacb39 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 2979 | fix(storage): strip storage-backend scope in local provider path normalization (#2979) |
| 2d37f8fd7d18 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(container): wire shared agent lookup for MCP handler |
| 41dde3b05f2e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3506 | refactor(models): delete the internal/models/provider façade (#3506) |
| 56d075e213da | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3471 | fix(sandbox): resolve a session's pinned sandbox in the workspace that owns it (#3471) |
| cc82e75cb5ca | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | fix(parser): keep PDFs on builtin instead of defaulting to anydoc |
| 4640a1ea0cf7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3513 | test(rerank): pin every vendor's request, and correct three facts the table surfaced (#3513) |
| da049f04e0ac | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(browserskill): release connection capacity when members disconnect |
| 58260d192c40 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(upload): accept XMind files before parser engine discovery |
| 33c0333ec947 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3523 | fix(chat): restore shared workspace images after stream completion (#3523) |
| e55e34238799 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(skill): count create-time sandbox env vars in the required check |
| 7feac9c57081 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(mcp): resolve MCP endpoint sessions by their storage ID |
| afeee71e4807 | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | wiki |  | fix(wiki): release inflight slot on task cancellation |
| 733fdd69a651 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(mcp): proxy server endpoints through frontend gateways |
| d1691cbc2623 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(upload): clean multipart temporary files |
| 6da4b3acc73d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | docs: link pgvector issues in retrieval engine guide |
| 3a8ce97c29e4 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(docker): pull MinIO image from quay.io |
| 2dd36212d635 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(knowledge): bind extracted images to their document and unscope shared-KB parent lookups |
| 4b0dc3b68792 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3493 | fix: satisfy revive unused-parameter and gofumpt in #3493 review findings |
| 0b4cd706c240 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(knowledge): stop synthesizing never-run stages as failed |
| 5f1b7a2b3bdf | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | style: trim the comments added in this branch to the repo's cap |
| 22cbcdfa5789 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3549 | feat(sandbox): run unpinned Lite sessions on the host OS sandbox (#3549) |
| ae185dd1a940 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | fix(docreader): stop a non-ASCII base64 payload from failing the whole parse |
| 6c4f86becb6f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | docs: point the RAG pipeline and agent docs at internal/modelcontext |
| 78d7d862e076 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(chat): surface truncated quick answers |
| 8783a993efd5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(helm): point the MinIO image at quay.io |
| 273db881c671 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(mcp): assemble multiline SSE events before parsing |
| af3ac25bc137 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(wiki): release documents a stranded wiki queue holds in finalizing |
| d951cb78d132 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(knowledge): stop pipeline errors from stranding rows in processing |
| 0a99a2850baa | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(knowledge): address review of the stuck-processing fixes |
| 6afb6ca9d541 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3557 | feat(knowledge): flag documents that stop making progress (#3557) |
| b57c362667e2 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3576 | fix(chat): show full date for older message timestamps (#3576) |
| d69df50b7a87 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(chat): align knowledge citation hover with outline cards |
| fbf9f54b6a11 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(chat): prevent overscroll bounce from moving composer |
| 63ef76dd8096 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | evaluation | 3580 | docs: 迁移有效文档至 website-docs 并清理旧文档 (#3580) |
| 4afda18ec1ae | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(chat): keep composer fixed while messages overscroll |
| a89a5a2c43de | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3563 | fix(browser): use unmodified BrowserSkill upstream and remove downstream patches (#3563) |
| b8f081f03ae4 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(browser): refine connection and preview UI with extension version |
| 5279972eec84 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(agent): give local_browser one text cap and per-method signatures |
| 407b18408172 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(chat): report truncated model fallback answers |
| 8b059331b6d5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3550 | fix(graph): 给 Neo4j SearchNode 加上种子上限与行数兜底，避免一次查询拉回整个邻域 (#3550) |
| ee3623ab76e1 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3547 | fix(wiki): reuse cross-type page for same-title items instead of creating twins (#3547) |
| 402729341a44 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3537 | fix(docparser): make PaddleOCR-VL request timeout configurable (#3537) |
| ad20ea9c9bbc | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3318 | feat: add configurable sorting to document and resource lists (#3318) |
| b86821f55170 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3455 | feat(im): add per-channel reply locale (#3455) |
| 2c6ae0c262fa | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3477 | fix(session): reject invalid QA queries before session lookup (#3477) |
| 171097f06e61 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3393 | feat(security): add a whitelist-only outbound mode that refuses before DNS (#3393) |
| acd1a2a5a491 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3531 | docs(ollama): document embedding model config and RAM guidance (#3531) |
| 06ae6bcf04e5 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 2990 | fix(docreader): kill timed-out converter process groups (#2990) |
| 23832fabad7b | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3554 | feat(lite): let new chats bind a host project directory (#3554) |
| c57766cc7606 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3602 | fix(tenant): stop wiki tasks of soft-deleted tenants from issuing model requests (#3602) |
| 653307b5c72d | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3582 | fix(wiki): 整页重写被补全预算截断时续写，续写用尽则拒绝写回（长名单 146→119） (#3582) |
| e179f4444592 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3589 | refactor(models): separate provider definitions, model catalogs, and runtime configuration (#3589) |
| 02734d74991a | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | feat(chat): add session reasoning controls and polish model configuration |
| fd016df98c23 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | feat(toolbox): introduce toolbox feature with skills, MCP, and browser connection management |
| 2e801677a034 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(frontend): use radius and motion tokens in toolbox styles |
| e6e41ed3011c | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | feat(browser-connection): add sidebar connection status and localization support |
| 1fa915d71228 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | chore: update BrowserSkill extension version to 0.3.1 and enhance localization support |
| 11edd16819b2 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(datasource): fail closed on GitLab compare errors |
| 4a026fc89668 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(docs): update remaining references to migrated documentation |
| 608027179fb0 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(gitlab): 补齐项目资源列表分页 |
| be46eabaf2ec | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | evaluation | 3632 | docs: sync website-docs, homepage and changelog for v0.8.2 (#3632) |
| e87607e8525a | v0.8.0..v0.8.2 | ANCESTRY | REVIEWED | ALREADY_PRESENT | wiki | 3590 | fix(mcp): expose wiki output in structured content (#3590) |
| 2e712a97a109 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3650 | fix(mcp): return accessible image URLs from existing tools (#3650) |
| a1b0d0cb6c5f | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | fix(models): serve qwen3-rerank on the native DashScope rerank protocol |
| eb888d0d3dfe | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(confluence): stop Server listings that link past the last page |
| 5468e7c191ac | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | chore: bump version to 0.8.2 |
| 9f57bbe4da2e | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs: date the v0.8.2 release and describe it in the READMEs |
| 503f1abfb4e7 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(confluence): confirm unlisted pages before deleting after a cut-short listing |
| 3e8b0bfc80b8 | v0.8.0..v0.8.2 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs: describe the Lite host sandbox workspace choices accurately in the READMEs |
| cee697920e0a | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(website-docs): serve everything but the homepage from /docs/ |
| b6b32c24e152 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | test(website-docs): update integration test for the v0.8.2 header and release gallery |
| 8d40150149ce | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(session): keep auto-generated titles plain text |
| 967ed097062c | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3662 | feat(models): add system admin model catalog console (#3662) |
| eebc1d86436e | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3673 | fix(ui): restore inner padding on form popups (#3673) |
| e6284f4eacc8 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(browser): let shared-space agents drive the caller's local browser |
| 5d00985f7204 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs: restructure the English and Chinese READMEs |
| 44a1df60460f | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3679 | docs(readme): website-matched design for all four READMEs (#3679) |
| 65d8129cb64f | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3678 | fix(retriever/es): keep vectors and enabled state on CopyIndices (#3678) |
| 3cf0be2e9745 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(embed): warn at startup when no signing key is configured |
| e22a8367efc9 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | feat(docparser): support MinerU 4.0 V1 API for self-hosted MinerU |
| 9253b2c1dc8f | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | fix(frontend): link docs to the public docs site instead of GitHub |
| 9fc08c2079d8 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3675 | feat(retrieval): unify rerank across search APIs and expose diagnostics (#3675) |
| 65d8a34ead4c | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3677 | fix(desktop): pair the Lite browser against the local API listener (#3677) |
| c029b50ef928 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(rss): 拒绝超限响应以避免正文静默截断 |
| 7e82ee33dcef | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs(misc): add intro video source |
| e2433b1293fa | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3661 | feat(lite): install and run skills on the host (#3661) |
| e896270c418c | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3688 | docs(readme): surface agent tools in the overview and condense feature tables (#3688) |
| 04adc132726d | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3687 | fix(retrieval): fix recall correctness, score scales, cost and agent tools (#3687) |
| 68fe9599cdb8 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3694 | feat(gallery): add an image gallery tab with schema-driven filters (#3694) |
| ebbcf96fabb6 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | feat(gallery): rework the gallery toolbar, header tabs and image viewer |
| 1bf717a54d44 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3700 | feat(chat): open cited documents at the cited passage (#3700) |
| ab115c0944b6 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3696 | fix(knowledge): stop parses from getting stuck in processing or finalizing (#3696) |
| 8619bdf3c514 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs(readme): swap in the new intro video |
| ef6f28c1cafe | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(agent): recover tool panics instead of crashing the server |
| 8356742dd5a7 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | fix(llm): treat cut-off streams as broken and tighten LLM retries |
| ef938f9114cc | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(logger): keep LLM debug records inside their directory |
| 8a75bece6d49 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(mcp): close MCP connections on shutdown without blocking exit |
| 27b0c84bfdb2 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | fix(docparser): make the MinerU parse timeouts configurable |
| 929dad5747fb | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3689 | fix(weaviate): accept a class another worker created first (#3689) |
| 605d70fc528a | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3682 | fix(notion): 在资源发现失败时中止增量同步 (#3682) |
| 5614c04d88f2 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3645 | fix(feishu): stop Wiki pagination on repeated page tokens (#3645) |
| 6eb3cce164f6 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3574 | fix(agent): 合并相邻 assistant 消息时保留 tool_calls，避免孤儿 tool 消息导致整轮 400 (#3574) |
| e5a301ed3ad1 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3166 | fix(files): accept canonical storage:// paths in bare provider services (#3166) |
| 5c717ca045ab | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 2761 | fix(im): handle unresolved Feishu resource images (#2761) |
| 591f1c0e4fb7 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3631 | docs: drop references to source files that no longer exist (#3631) |
| d9444683dae2 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3620 | docs(dev): 补充 Swagger 容器访问与空白页排查步骤 (#3620) |
| 0cb1e57fae58 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3611 | fix(container): propagate host project lookup errors (#3611) |
| 4668447aa60b | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3669 | fix(helm): pin application images to chart version (#3669) |
| 22404e92b79d | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | style(files): wrap long test case to satisfy lll |
| 508048aee973 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): mount the settings modal only once on /platform/settings |
| 745a22d066ca | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3562 | refactor(frontend): drop TTL resource caches and remove duplicate startup requests (#3562) |
| c7601b2d2aaf | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki | 3535 | feat(wiki): 增加跨知识库 Wiki 搜索 POST /wiki-search (#3535) |
| a9d71038b665 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3552 | fix(models): stop advertising graded thinking levels the wire format drops (#3552) |
| 00e6366fd27a | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3653 | fix(datasource): validate cron schedules and persist manual-only mode (#3653) |
| 0bf105499b09 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3360 | fix(knowledge): reject invalid JSON uploads before async parse (#3360) |
| a7fc9e13dab9 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 2122 | fix(client): accumulate multiline SSE data (#2122) |
| e7c27ccc9e7f | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3319 | feat(confluence): add directory sync and private image assets (#3319) |
| a7ac21ce769f | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3637,3638 | fix(docreader): sanitize non-conforming styles.xml fills before openpyxl loads (#3637) (#3638) |
| 1dd3fe867e0d | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3599,3608 | fix(docreader): drop data validation ranges openpyxl cannot parse instead of failing the sheet (#3599) (#3608) |
| 4364e61afa4b | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3476 | feat(datasource/yuque): preserve TOC folder hierarchy for synced documents (#3476) |
| 47773b5bd1fc | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): initialize chat citation popover after botmsg props |
| c91a8d11f8ea | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3711 | feat(plugin): plugin system foundation — builtin plugins, config schemas and workspace switches (#3711) |
| ed63e35cc7d4 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3716 | feat(plugin): install declarative plugins — MCP servers, skills and model vendors (#3716) |
| 4328ab26a942 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3720 | feat(plugin): code plugins — extension protocol, Go SDK, plugin host, web search and data source adapters (#3720) |
| ff49f9491d6b | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing | 3721 | feat(plugin): Host API with a key-value store, and document parsers from plugins (#3721) |
| 728007ada9df | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | schema | 3724 | feat(plugin): remote runtime, Python SDK and python host plugins (P2 batch 3) (#3724) |
| da4ef68d9d53 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3725 | feat(plugin): standalone plugin hosts with Redis discovery (P2 batch 4) (#3725) |
| 996696057f7e | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3727 | feat(plugin): sandboxed plugin pages and the @weknora/plugin-ui bridge (P2 batch 5) (#3727) |
| cf502ba46a62 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3728 | feat(plugin): event delivery and webhooks for plugins (P2 batch 6) (#3728) |
| 01222aac8e88 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3729 | feat(plugin): dynamic form options, OAuth connections and resource limits (P2 batch 7) (#3729) |
| 4f5d475c3eeb | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other | 3730 | feat(examples): Jira Cloud plugin with OAuth, dynamic options and a skill (#3730) |
| a829d7cc9cc3 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime | 3733 | feat(plugin): agent tools served by plugins, with result views (P2 batch 8) (#3733) |
| 6c83d7ab4792 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | revert: take the plugin system back out of main |
| 9fcc2c674309 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(dev): propagate dev.sh exit status and pull MinIO from pgsty/minio |
| 4df7ccbb4f65 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(chat): drop stale minimap-target class binding |
| 9114e4e4f905 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval | 3794 | fix(citations): 修复原文定位、高亮范围与 DocReader 启动失败 (#3794) |
| a570dffcfa51 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | test(wiki): 表格夹具改用合成数据 |
| 5bf2ae1cc27a | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(faq): actually clean FAQ entry payloads before validation and storage |
| 0b463e459aa7 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | test(skills): wait for the host install to release its lock before asserting |
| 9cab22685314 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | docs: extract active tenant ID in the API quickstart |
| 157fb4d3c176 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): label host-sandbox skill secret cards like the sandbox cards |
| bdad5eea2b46 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(chat): clear stale KB scope on session restore |
| d528d1fc3ca6 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix: skip table-summary tasks for missing documents |
| d270a844ac76 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix: reject empty table-summary model responses |
| 675b06addcd7 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | test: consolidate table summary regressions |
| bad7afa6ae31 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(sandbox): pass desktop slot timing to the renew goroutine |
| 4ba85e2edf71 | v0.8.2..v0.8.3 | ANCESTRY | REVIEWED | BETTER_LOCAL | wiki |  | fix(wiki): fan out follow-up triggers so backlogs drain at ingest_max_inflight |
| c819abd9589c | v0.8.2..v0.8.3 | ANCESTRY | REVIEWED | BETTER_LOCAL | wiki |  | fix(wiki): bound outstanding follow-up tasks |
| ec0ca4633455 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3804 | fix(server): run ResourceCleaner on signal shutdown instead of racing Fatalf exit (#3804) |
| 08f7e702cfb3 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(datasource/dingtalk): 跳过不再静默，展开叶子不再报错 |
| 7d1d71e50d71 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3822 | fix(datasource/dingtalk): 块级渲染不再静默丢内容（列表按线上真实形状渲染 + 未建模块类型可见） (#3822) |
| 72e105f46a77 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(gitlab): 按提交快照比较增量同步变更 |
| a282d1091ebf | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3645,3770 | fix(feishu): 云盘分页补上 #3645 给 wiki 加的重复 page token 防护 (#3770) |
| b9be7d0d0d52 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(notion): 修复页面清空后旧正文残留 |
| 15d484552140 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(rss): 修复全文回退后增量同步不重试 |
| cf079b8dcd33 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | fix(models): keep Retry-After on HTTPError and honour it in agent LLM retries |
| 436d02fdf386 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(compaction): 流因取消而关闭时不得当成空摘要成功返回 |
| e39043f34b22 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | wiki |  | fix(repository): 关键词 LIKE/ILIKE 检索补显式 ESCAPE，修复 Lite 上静默漏结果 |
| 1912ba26c544 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | retrieval |  | test(weaviate): 让并发建表的用例真的每个 worker 都去创建，消掉随机失败 |
| f46c9905677b | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(embed): 开启 Host context 后点击追问建议不再返回 400 |
| 75d2c1b58343 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend |  | fix(frontend): normalize style guard paths |
| 0c6b30cfa705 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(docs): spawn nested npm through Node on Windows |
| 9842e51d40a5 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models | 3830 | fix(frontend): 修复复制模型时模型名称被改写的问题 (#3830) |
| 5225edc0f746 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | frontend | 3900 | feat(auth): 新增仅限邀请注册档位 (#3900) |
| 176aa0d02b30 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(sandbox): build real arm64 sandbox images and ship arm64 Cube variants |
| dba9127558c3 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | models |  | docs(api): 补充模型复制接口说明 |
| 2ec1774623a7 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | other |  | fix(auth): 令牌写入失败不再当成登录成功，查询失败不再谎称已撤销 |
| b71b31c897ef | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource |  | fix(ima): 笔记正文被清空后旧正文仍留在知识库 |
| 1dbe9d0c1a1b | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | datasource | 3887 | fix(gitlab): 仓库文件下载补体积上限，超限报错而不是无界读入 (#3887) |
| 75fc0ad15907 | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | parsing |  | feat(docparser): upgrade AnyDoc to 0.2.4 and parse assets once |
| bccb4b151bae | v0.8.2..v0.8.3 | ANCESTRY | PENDING | ALREADY_PRESENT | assistant-runtime |  | fix(embed): 内嵌网页只传图片不输入文字时不再返回 400 |
| 402f69832e39 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | datasource | 3845 | fix(notion): 查询撞厂商上限被截断时不再静默，截断轮次不下发删除 (#3845) |
| 0ec945fe5df0 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | models | 3965 | fix(dataset): use supported default QA model (#3965) |
| 72b8a106c77a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3768 | fix(sqlite): 检索后端批量更新索引副本失败不再吞掉错误 (#3768) |
| a8a2c17b892c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3843 | fix(sqlite): 索引行写入失败不再被丢弃，BatchSave 回滚而不是留下「主行在、索引行不在」 (#3843) |
| f9eeb8dc8535 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | retrieval | 3842 | fix(retriever/es): _bulk 的 per-item 失败不再被吞，全部被拒时 BatchSave 返回错误 (#3842) |
| 5f5093b9f74e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3847 | fix(retriever): Qdrant/Milvus 关键词检索整批失败返回 error，不再当成「没有匹配」 (#3847) |
| 5648d24a93d3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3883 | fix(retriever/milvus): CopyIndices 按映射分块读源行，去掉会静默漏向量的 offset 窗口 (#3883) |
| 9490035f1517 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | models | 3885 | fix(agent): 图谱查询的三处截断必须可见，模型不再把子图当全集 (#3885) |
| 9fa9e7c29d8e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | other | 3960 | fix: use consistent qdrant env settings (#3960) |
| afc6cbd50264 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 3654 | fix(milvus): validate connections and preserve gRPC resolver defaults (#3654) |
| e29301115a27 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3950 | fix(graph): preserve relationship direction and document provenance (#3950) |
| 7c284e7fc9be | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 3993 | fix(faq): 保留克隆状态同步时的正文和索引状态 (#3993) |
| a8c291c6ff52 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 3745 | fix: keep failed data-analysis table loads retryable (#3745) |
| 27b9ee74a02f | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 3722 | fix(storage): use virtual-hosted addressing for Tencent COS through the S3 driver (#3722) |
| a15dfdd94149 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3769 | fix(summary): 坏 JSON 不再冒充文档摘要（截断/畸形 JSON 走失败路径，纯文本兜底保留） (#3769) |
| e915adb147d7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 3969 | fix(chunker): preserve source offsets for table child chunks (#3969) |
| 98feef38de5c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 3979 | fix(chunker): count an escaped pipe as cell text when matching table widths (#3979) |
| 0d3a053eb62c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | datasource | 3702 | fix(yuque): don't acknowledge failed detail fetches in the incremental cursor (#3702) |
| b5c74b2dd6f1 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource | 3840 | fix(feishu): 多维表格字段分页补重复 page_token 防护与条数上限 (#3840) |
| a2aeb97a0120 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 3841 | fix(gitlab): 分页循环补重复页防护与跳数上限 (#3841) |
| a6c6c35ad292 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | datasource | 3889 | fix(ima): 三条游标分页循环补重复游标防护与跳数上限 (#3889) |
| c9723b1198bf | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | parsing | 3977 | fix(docreader): read EPUB chapters in spine order (#3977) |
| 9de0946e5334 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 3938 | fix(docparser): anydoc 内嵌 EMF/WMF 图片的扩展名与 Rust 侧对齐 (#3938) |
| 188d9026d8d3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | models | 3807 | fix(models): honor OpenRouter native thinking for legacy defaults (#3807) |
| f6119ae5fd40 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 3812 | fix(agent): 保留数据分析 SQL 字符串字面量 (#3812) |
| 52893006ad26 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 3937 | fix(agent): validate tool string lengths by Unicode code points (#3937) |
| fa4f85d3dd1e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 3994 | fix(agent): 拒绝将断流摘要保存为记忆检查点 (#3994) |
| e394c7adecbe | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3846 | fix(agent): 工具自起 goroutine 的 panic 自行兜底，MCP 预热不再带走进程 (#3846) |
| 412ce63f0b00 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | frontend | 3802 | fix(chat): clear stale file and tool selections on session restore (#3802) |
| f55947349871 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | BETTER_LOCAL | other | 3763 | fix(mcp): keep the client secret from dynamic client registration (#3763) |
| 28734725a356 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | BETTER_LOCAL | other | 3765 | fix(mcp): reconnect after the server forgets the session (#3765) |
| 172d0a85ab17 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 3766 | fix(mcp): pass embedded resources in tool results to the agent (#3766) |
| e8cc9c763e63 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 3848 | fix(mcp): include shared knowledge bases in endpoint scope (#3848) |
| 69a7fd9931a0 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3930 | fix(mcp): close legacy chat responses on HTTP errors (#3930) |
| c0c194f6253b | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3901 | fix(im/wecom): preserve image in mixed messages with text captions (#3901) |
| 95691daab2e2 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3915 | fix(knowledge): retry document processing after transient indexing failures (#3915) |
| fac9ebabf2d4 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3855 | fix(knowledge): close spans left open on terminal rows and superseded attempts (#3855) |
| 4d7e663128e7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | wiki | 3715 | fix(wiki): preserve pending work when source lookups fail (#3715) |
| 626185a120ef | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | BETTER_LOCAL | wiki | 3884 | fix(wiki): 重建链接逐页写失败不再静默，半成品不再回 200 (#3884) |
| 11bfacad97c7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 3920 | chore(deps): bump the cli-deps group in /cli with 2 updates (#3920) |
| 3206e15e8316 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3751 | fix(docs): make `make docs` reproduce the committed Swagger again (#3751) |
| 9d4cc233c68a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 3731 | feat(ui): add search to Skills and MCP toolbox lists (#3731) |
| 4ea94afcb91b | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3983 | fix(cli): propagate paginated response read errors (#3983) |
| 4a0c7fa91f2f | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3984 | fix(cli): render paginated API results in text mode (#3984) |
| 7d75ce3a6f87 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 3989 | fix(client): make multipart uploads replayable (#3989) |
| cefd5920f885 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3990 | fix(cli): apply list limits after filtering and sorting (#3990) |
| ff33184433c4 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3991 | fix(cli): preserve integer precision in jq output (#3991) |
| b413023d2885 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3992 | fix(cli): classify wrapped SDK HTTP errors correctly (#3992) |
| 562127c6542d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3975 | fix(client): accept optional spaces in SSE event fields (#3975) |
| b8d83eab1cf4 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 3943 | fix(skills): skip vendored dep trees in install verification script enumeration (#3943) |
| dad81cb8c10c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 3980 | fix(sandbox): reclassify exec races with the idle sweep as NotFound so rebinding heals (#3980) |
| 20038cbda6e3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3964 | fix(asynqdl): truncate dead-letter errors on a rune boundary (#3964) |
| 6057a8101737 | v0.8.2..v0.8.3 | PATCH_ID | PENDING | ALREADY_PRESENT | other | 3927 | fix(middleware): stop buffering whole request bodies in the access log (#3927) |
| 5077f3580003 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | datasource | 3771 | fix(notion): 超过 block 上限截断时补 Warn，避免内容与子页面静默缺失 (#3771) |
| dabbdaf156b8 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | datasource | 3890 | fix(notion): 分页循环补重复游标防护与跳数上限 (#3890) |
| e7aaf8ae0260 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 3978 | fix(docreader): keep the space held by a whitespace-only inline element (#3978) |
| 336f84c3be4a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 3660 | fix(data-analysis): skip style-only worksheets before DuckDB loading (#3660) |
| 4dd19b535603 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | wiki | 3963 | fix(frontend): render single tilde literally instead of GFM strikethrough (#3963) |
| 4eb23a85607c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | retrieval | 3882 | fix(qdrant): CopyIndices 用服务端返回的 next_page_offset 翻页，不再按页尾 id 回填 (#3882) |
| e6ecb9adcc8d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | models | 3944 | fix(dataset): allow selecting the QA answer model (#3944) |
| 49e262147ca5 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 3753 | fix(cli): preserve directory structure in doc upload --recursive (#3753) |
| de2dfd3034a7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 3906 | fix(multimodal): bound remote image downloads by the file size limit (#3906) |
| cbfd66fd922d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3656 | fix(knowledge): delete written chunks when the storage quota check fails (#3656) |
| 11aa00f85f22 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 3936 | fix(agent): preserve untouched numeric tool arguments during casting (#3936) |
| 9a2cd2006373 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | frontend | 3818 | fix(frontend): keep target="_blank" on sanitized markdown links (#3818) |
| a75e8e9ac0ac | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 3985 | fix(datasource): 语雀/Notion/IMA/飞书连接器 API 响应体补体积上限 (#3985) |
| b5fd79edf283 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | other | 3929 | fix(model): treat 400 as reachable in chat connection test again (#3929) |
| 1826f46b1217 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | parsing | 3891 | fix(docparser): 云解析超时改为跟随既有配置，不再硬编码 (#3891) |
| 99b4c3a9b0d3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3956 | feat(rerank): support Hugging Face TEI protocol (#3956) |
| d84cdabac490 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | datasource | 3824 | fix(rss): refresh titles and source links when article text is unchanged (#3824) |
| bea0d7b6891c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | parsing | 3973 | fix(docreader): preserve PPTX fallback image associations (#3973) |
| 3fb6b9d631d3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 3704 | fix(kb): let the update API set vlm_config (#3704) |
| b5c8d90cc207 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | models | 3606 | fix(chat_pipeline): treat non-JSON model refusals as skipped graph extraction (#3606) |
| ae90546262a8 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(frontend): avoid false unsaved changes warnings |
| bcbd65a459e9 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | datasource | 3782 | fix(datasource/dingtalk): Validate 不再因为某个工作区读不到就整库判失败 (#3782) |
| 19542f2a1d95 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | datasource | 3616 | feat(datasource): add Seafile data source connector (#3616) |
| d2bc0df6a2af | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 3916 | feat(i18n): add Traditional Chinese (zh-TW) locale support (#3916) |
| 1c528d83de39 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | frontend | 3616,3916 | fix(i18n): add the zh-TW Seafile strings missing after #3616 and #3916 |
| 0de62b2f8015 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(chat): restore citation source navigation and soften highlights |
| a729d1fc8c1c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | models |  | docs(models): state which rerank limits split requests and which fail the call |
| ea7cf8d5d77c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | models | 3605 | fix(models): emit explicit empty content for assistant tool-call turns (#3605) |
| 5a25e261421d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3957 | feat(rerank): support Pinecone Inference protocol (#3957) |
| b7f31810664e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | models | 4048 | docs: count 29 built-in model vendors and list Hugging Face TEI and Pinecone (#4048) |
| 0c5d28abb791 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | retrieval | 3683 | feat: index and recall images with multimodal embedding models (#3683) |
| 676a59307e5c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend |  | fix(settings): improve modal sizing and integration page layout |
| 2a02807a618a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 3952 | fix(chunker): respect Markdown fences during heading detection |
| 005627b180c6 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(agent): compare tool enum values without string coercion |
| b14bcbcd541f | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | datasource | 3693 | fix(notion): 保留正文抓取失败时的同步游标 (#3693) |
| 04da26024c24 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3881 | fix(weaviate): CopyIndices 补游标防护，并修掉 GraphQL 报错时的 panic (#3881) |
| 5d40f81ee402 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | other | 3809 | fix(im): retry Yunzhijia attachment downloads (#3809) |
| 419f17fc651d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | wiki | 3931 | fix(wiki): resolve titles for unloaded backlinks (#3931) |
| cbfc0fed4a1c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3758 | fix(chat): 在模型上下文中标注 FILTER_TOP_K 的子集截断，避免把前 N 条当作全集作答 (#3758) |
| abc365f91919 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | wiki | 3793 | fix(wiki): 唯一写出口 UpdatePage 拦住丢表格行的机器重写（agent 整页写入不再静默改短页面） (#3793) |
| 8319d59dd014 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | datasource | 3786 | feat(datasource/dingtalk): 摄取钉钉"上传文件"（docx/pptx/xlsx/pdf） (#3786) |
| 09411106f0ec | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3939 | fix(session): allow tenant admins to manage channel sessions (#3939) |
| 3d01bebce3d7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | parsing | 3924 | fix(docreader): resolve EPUB images relative to their chapters (#3924) |
| 4243018ff1f5 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3905 | fix(mcp): report advertised directory failures in connection tests (#3905) |
| a1450d382e39 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 3752 | fix(knowledge): claim cloned and released document images in the resource catalog (#3752) |
| 65f88f412143 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | retrieval | 4013 | feat: judge image hits by their image in rerank and show them to vision models (#4013) |
| 52617f64106e | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4054 | fix(sandbox): omit env overrides when creating Aliyun E2B sandboxes from snapshots (#4054) |
| 602d0c388bf1 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | parsing | 4073 | feat: support app and docreader build download mirrors (#4073) |
| d074ec7b0b63 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4010 | fix(websearch): return results for non-webpage Metaso scopes (#4010) |
| 40eb34bc849c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4011 | fix(agent): align web_search count limit with the configured maximum (#4011) |
| c3f077ed18f6 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4080 | fix(models): align configuration and multimodal embedding workflows (#4080) |
| 0c71fff2a387 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4108 | fix(sandbox): treat E2B in_progress template builds as building (#4108) |
| 6e2e5d8bb07c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4110 | fix(frontend): follow configured upload limit in hints (#4110) |
| 097bd475f601 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 4104 | fix(docker): install CA certificates before the browserskill mirror swap (#4104) |
| 8125ed250f5e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | retrieval | 4087 | fix(chat): keep custom metadata on knowledge-chat references (#4087) |
| d6269994b336 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 4122 | refactor: 出站拨号超时默认 5s 并改为 env 可配 (WEKNORA_OUTBOUND_DIAL_TIMEOUT) (#4122) |
| 03e2c47aecbf | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | other | 4095 | feat(mcp): support 2026-07-28 alongside legacy clients (#4095) |
| e372b8e42ef7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4126 | perf(embedding): batch Qwen3-VL message inputs (#4126) |
| 8cb53fdbc58e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4128 | fix(observability): distinguish retrieval diagnostic spans (#4128) |
| bb878af50873 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4130 | fix(gallery): improve image detail panel readability (#4130) |
| d27ecade656a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | PARTIAL | models | 4132 | fix(ocr): reject invalid output and record extraction failures (#4132) |
| 5f18308b0a39 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | BETTER_LOCAL | other | 4135 | fix(ocr): reject split repetition and preserve no-text responses (#4135) |
| a58fc13206c7 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | frontend |  | fix(chat): smooth streamed citation reveal cadence |
| aa535c22fed1 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(chat): keep queued follow-up answers attached to their own question |
| 50a29631608b | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | frontend | 4139 | fix(preview): refine source citation highlights (#4139) |
| d8fa5b49a7f4 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | frontend |  | feat(embed): support pasting screenshots into chat |
| 98e9dc078625 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | retrieval |  | perf(reranking): accelerate MMR selection with sparse postings |
| 54e8d7ffde31 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other |  | fix(mcp): 隔离慢连接清理对其他服务的阻塞 |
| dccb1d6d2c97 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | wiki |  | fix(mcp): stop advertising read-only endpoint tools as destructive |
| de616ed4b7d2 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | retrieval |  | test(service): assert RRF ranks ignore list arrival order |
| 1a21af1b8270 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(mcp): preserve structured tool results for agents |
| d9237166cc4c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other |  | fix(im/wecom): accept custom wss long-connection endpoints behind SSRF host checks |
| def582b98a29 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other |  | test(im/wecom): satisfy errcheck and lll in endpoint tests |
| 769a5aeca843 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | frontend |  | fix(frontend): preserve the caret when outdenting Markdown lists |
| 57f8a65fec7b | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4079 | fix(datasource/dingtalk): tighten Validate sampling edges (#4079) |
| 932b750b2f5e | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4078 | fix(agent): preserve steering order across persistence failures (#4078) |
| 0466c294ef1a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(agent): 将空闲超时覆盖到模型流建立阶段 |
| 3f9af2afa912 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | schema |  | fix(sqlite): add MCP metadata migration |
| 45a022aac234 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | retrieval |  | fix: wait for qdrant writes to finish |
| 89e3273daf3c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other |  | fix(mcp): preserve disabled state on service creation |
| 0d39af1214ff | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other |  | fix(retrieval): skip KB retrieval for summarize intent |
| a6327f8e39fe | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | frontend |  | fix(i18n): correct Korean username rule message to match the pattern |
| b1d92048cf61 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime |  | fix(agent): account for file paths in read pagination budgets |
| 54cb6e9f9be8 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | parsing |  | test(docreader): add unit tests for utils.split text-splitting helpers |
| 150d8cc605ed | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4023 | feat(sandbox): Docker 后端支持交互式终端 (#4023) |
| 231a5c0b15b8 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4147 | feat(wiki): improve graph layout, theme captions and group focus (#4147) |
| d2dbf7209963 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | wiki | 4154 | style: polish sidebar, list pages, toolbox and citation UI (#4154) |
| 17dc7da514e1 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | frontend | 4156 | feat(gallery): replace pagination with infinite masonry scrolling (#4156) |
| 643f64180eb1 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | frontend | 4153 | feat(system): add platform user management and streamline settings (#4153) |
| 5343ac47b730 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | models | 4155 | fix(models): stop sending temperature to Claude models that reject it (#4155) |
| 00474f734d6c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | models | 4164 | fix: align settings layouts and tolerate existing migration objects (#4164) |
| 9efe94cc6f6d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | models | 4158 | feat(models): add Claude Opus 5.5, Sonnet 5.5 and Haiku 5.5 to the catalog (#4158) |
| d272a83cfc5d | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 4157 | fix(deploy): pass WEKNORA_OUTBOUND_DIAL_TIMEOUT through to the app container (#4157) |
| be581c41e0f1 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4138 | fix(mcp): close only the authorizing user's connection after OAuth (#4138) |
| 21ef506fc995 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4136 | fix(agent): scope database queries to authorized shared knowledge bases (#4136) |
| 3c36cb19a2bb | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4120 | fix(deploy): bump paradedb image to v0.25.11-pg17 (#4120) |
| c6bfe81894be | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | parsing | 4109 | feat(helm): allow Service name overrides with matching consumer references (#4109) |
| e5f9f9deab36 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | retrieval |  | feat(rerank): add Cohere provider for the v2 rerank API |
| fe444c851ef4 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource | 4039 | fix(feishu): add shared request pacing and improve HTTP 429 / error 99991400 retries in Feishu Wiki synchronization (#4039) |
| 24b5ca3f2325 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 4171 | docs: clarify frontend development proxy configuration (#4171) |
| 7925f774d1ba | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4008 | fix(datasource/gitlab): emptied files no longer leave their old body searchable (#4008) |
| 9b031a657656 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | retrieval | 3999 | fix: accept qdrant collection created concurrently (#3999) |
| 7982c6a3bda4 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4006 | fix(agent): accept adjacent prefixed Python string literals (#4006) |
| 6a7094ceacd3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 4007 | fix(mcp): bound resource listing pagination (#4007) |
| ecdcd14e1db5 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | other | 4178 | docs: refresh LICENSE third-party notices (#4178) |
| c2edec192b5b | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 4177 | docs: explain knowledge upload folder paths (#4177) |
| 089711f92c50 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 4179 | fix(mcp): ignore discover probe in resource list tests (#4179) |
| 98362dd29698 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4159 | feat(gallery): filter images by source document (#4159) |
| 1c54beb55167 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | frontend | 4190 | refactor(gallery): turn source document filter into a toolbar popover (#4190) |
| ef54e835c907 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | other | 4191 | docs(api): clarify knowledge-search scope union of knowledge_base_ids and knowledge_ids (#4191) |
| 8fae51c64084 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | models | 4193 | style(frontend): polish knowledge base settings hints and sub-sections (#4193) |
| fd4cc4584884 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | frontend | 4195 | fix(frontend): respect Markdown indentation selection boundaries (#4195) |
| 97796c637aa5 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 4180 | fix(helm): configure app rollouts and document shared storage (#4180) |
| 809bda7b2f2d | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4211 | fix(agent): make agent tool selection match the tools the runtime registers (#4211) |
| 194bffbb0a2b | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | parsing | 4203 | feat(agent): read chat attachments on demand (#4203) |
| e0712df3e020 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4229 | feat(mcp): let callers without a browser obtain MCP OAuth tokens (#4229) |
| ec382d79114c | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4226 | fix(frontend): preserve inline images in EPUB previews (#4226) |
| a7a5f47625f3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | MERGE | frontend | 4224 | fix(frontend): preserve nonempty lists when pressing Enter (#4224) |
| 7972cdd251ac | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | other | 4230 | fix(knowledge): make the knowledge base description token budget configurable (#4230) |
| 621bc9b98ad1 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | other | 4208 | fix(website-docs): prebundle fastdom when mermaid imports it (#4208) |
| 8af7938aeddf | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | schema | 4207 | fix(mcp): keep OAuth token expiry independent of the process time zone (#4207) |
| 94fae6de43a3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | DEFER | retrieval | 4238 | feat(models): add WeMM embedding presets and Transformers serving (#4238) |
| 4356f8c16dcd | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4246 | fix(skill): do not fail installs on non-blocking observations (#4246) |
| e51dee8297e1 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4247 | feat(chat): polish rewind confirm and mark sessions with unread replies (#4247) |
| 2511a1f932a7 | v0.8.2..v0.8.3 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4248 | fix(mcp): offer OAuth prompt after tool approval and tidy tools panel (#4248) |
| 92382208674a | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4249 | feat(chat): add global search to the @ mention menu and align its styling (#4249) |
| 31c6055687d3 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | models | 4252 | feat(agent): name the turn's chat model on the completion event (#4252) |
| 76ff398e0153 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4278 | fix(chat): locate citations in manual Markdown documents (#4278) |
| 3b3b51931072 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4283 | fix(agent): clarify attachment image paths and chart readings (#4283) |
| 3e22822c1d23 | v0.8.2..v0.8.3 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4285 | chore(release): finalize v0.8.3 website and documentation (#4285) |
| 6c3730a6adfd | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | other | 4287 | fix(docs): stabilize anchor navigation and link release topics (#4287) |
| 383d26535adc | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | models | 4250 | feat(agent): persist human-in-the-loop prompts with a shared broker (#4250) |
| a77d83fe0ee4 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4300 | feat(search): add RRF controls in a tabbed settings popover (#4300) |
| 234aa948db29 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | evaluation | 4304,5255 | docs(swagger): document the real request and response types (#4304) |
| 687b17870699 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4302 | feat(agent): add the built-in WeKnora assistant with an operation catalog (#4302) |
| 7c9088d0feeb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4303 | feat(agent): let the WeKnora assistant read the bundled documentation (#4303) |
| 33b77f844014 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4316 | fix(ui): compact resource list headers in Lite mode (#4316) |
| c40b33ecc34f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4317 | fix(agent): admit catalog operations only from knowledge API areas (#4317) |
| 1b241325669d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | retrieval | 4315 | fix(agent): let the WeKnora assistant search without its own rerank model (#4315) |
| a131efa5e037 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4314 | feat(frontend): open the WeKnora assistant from anywhere with page context (#4314) |
| a37a1bc51ad8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4318 | feat(agent): open more workspace operations to the WeKnora assistant (#4318) |
| aaa1accebdf6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4319 | feat(agent): let the assistant delete and move documents in batches (#4319) |
| 6c23dac3b010 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | models | 4333 | docs(site): add the model leaderboard page (#4333) |
| a730a411d421 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4327 | feat(agent): let the assistant manage FAQ entries (#4327) |
| 450b6ed1b781 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4342 | feat(assistant): side panel, access levels and role-aware operations (#4342) |
| 4d4acec418b5 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | wiki | 4344 | feat(assistant): manage agents and skills, separate history, refresh pages (#4344) |
| aeeb72a61a19 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | frontend | 4356 | fix(assistant): reject restored ordinary sessions (#4356) |
| 2fbfb4471581 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4353 | feat(assistant): let the assistant manage knowledge bases (#4353) |
| db7046b85eff | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 3746 | refactor(image): turn the hard-coded image flow into configurable pipelines (#3746) |
| 973d9d051f2d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 3497 | feat(datasource): deep-adapt Feishu/Lark sync with folder mirror, block parsing and embedded objects (#3497) |
| 03059997fe19 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | datasource | 4369 | fix(im): cap IM callback bodies before any adapter reads them (#4369) |
| c44f939211bb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4370 | fix(web-search): bound provider response bodies instead of buffering them whole (#4370) |
| d3d496398977 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | assistant-runtime | 4124 | fix(mcp): avoid replaying tools after ambiguous call failures (#4124) |
| 6dd0a6a3d628 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | models | 4014 | fix(embedding): read the pool's first-error guard under its own mutex (#4014) |
| 12e3e49d8069 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4306 | fix(chat): persist failed quick-answer turns so errors survive refresh (#4306) |
| 1b2c7af01aa4 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4214 | fix(data-analysis): resolve workspace storage backends in quick answers (#4214) |
| cf7aabeaca98 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4140 | fix(mcp): 分离SSE连接生命周期与请求超时 (#4140) |
| 1fe804bd5cab | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4396 | fix(docparser): bound MinerU result packages and their expansion (#4396) |
| 7ba8e2eba908 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4388 | fix(embed): hide host context in user messages (#4388) |
| 7705f77be962 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4389 | fix(embed): send images when an OpenAI-compatible row declares them (#4389) |
| f0adfac3348e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4397 | ﻿fix(models/api): cap non-streaming provider response bodies (#4397) |
| e07a190219a9 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4374 | fix(tools): reject legacy binary .xls with an actionable error (#4374) |
| 9a7aa48e4494 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4320 | build(docker): mount the Go build cache when building the app image (#4320) |
| 7115cb2a61e8 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | wiki | 4375 | feat(assistant): trial runs, session grants, page links, and MCP/model/skill management (#4375) |
| 86767d77e91b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | frontend | 4348 | fix(frontend): cap concurrent status requests in upload polling (#4348) |
| ad63fc4b8caf | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | frontend | 4354 | fix(frontend): label the parser engine the backend will actually pick (#4354) |
| f5cfa0ff5fa8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4357 | fix(knowledge): leave the root span open while a retry is left (#4357) |
| 0d7516ea0a07 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | retrieval | 4427 | feat(assistant): expand management operations and polish interaction UI (#4427) |
| 8776a2d92d11 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4429 | feat(assistant): let the assistant find skills and MCP services on the web (#4429) |
| 345855b59cdb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | REJECT | other | 4437 | fix(anydoc): upgrade patched zip dependency to 9 (#4437) |
| 578ca1b5193b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4433 | fix(docreader): keep a pipe inside an HTML table cell in that cell (#4433) |
| 1fc00cdc08d8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4432 | fix(agent): share one configurable budget for web_fetch (#4432) |
| e2a58ea3cbfa | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4436 | fix(docparser): keep JSON numbers and <, >, & as written in JSON uploads (#4436) |
| e6dc60be3278 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4428 | fix(knowledge): 文件夹树显示递归文档数，不再把有子目录的文件夹显示成 0 (#4428) |
| 5044ef69f9db | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4409 | fix(chat): 消息历史与搜索的 limit 补上下界，limit=-1 不再取消 SQL LIMIT (#4409) |
| 2b4c0e362f11 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4407 | fix(wiki): 列 wiki 页面的 page_size 补上界，与兄弟路径一致 (#4407) |
| 340b72f1419e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4405 | fix(models): 图片解析复用仓储层的 provider scheme 表，对象存储上的图片不再原样交给厂商 (#4405) |
| 8ddb245d1b08 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4403 | fix(mcp): clarify read_document query and pagination semantics (#4403) |
| 2fac6381f7e0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4402 | fix(search): preserve chunk types in tool results (#4402) |
| b373374bf38a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 4400 | fix(feishu): keep nested text in native table cells (#4400) |
| 164dafca85a4 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4395 | feat(graph): add standalone JSON graph search API (#4395) |
| da3317039bdb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4435 | fix(docparser): keep every row and cell of a CSV upload in its table (#4435) |
| 42f91f7aa715 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | wiki | 4430 | fix(wiki): read scanned-page OCR when the text chunks are only images (#4430) |
| a7d915a70a96 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | schema | 4419 | feat(resource): 相同图片字节复用一个 handle，不再重复写字节与重复注册 (#4419) |
| a9290dcb60e9 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 4423 | fix(docreader): Excel 百分比被读小 100 倍 —— 加开关（默认关） (#4423) |
| 0aa1a517c867 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | other | 4425 | fix(helm): make the data-files claim access modes configurable (#4425) |
| e849eaad5cc0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | datasource | 4422 | feat(datasource/dingtalk): 保留来源目录结构（开关控制，默认关） (#4422) |
| d92728d88c6d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4421 | fix(datasource/dingtalk): Validate 只校验所选范围，不再扫全租户 (#4421) |
| 073b5ea61692 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | datasource | 4420 | fix(datasource): 数据源类型图标的 alt 用本地化显示名，不再用裸 type (#4420) |
| 4d767d9dc4ea | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4415 | fix(yuque): 两处 offset 分页补跳数上限、重复页检测与 meta.total 提前结束 (#4415) |
| b2e81a9ac4e2 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4413 | fix(notion): 附件下载失败中止本轮不再推进游标，附件不再永久缺失 (#4413) |
| 26ff9888238d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4411 | fix(notion): 递归子块分页补重复游标与跳数上限，兜底不再被空页绕过 (#4411) |
| 75e7ee4d41a8 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | other | 4426 | test(mcp): cover read_document query and pagination contract (#4426) |
| f89a15e61c9f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4382 | fix(frontend): bundle PDF.js wasm decoders (#4382) |
| 44d90beea22a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | parsing | 4424 | feat(docreader): 上传 HTML 只索引正文，与 URL 导入路径对齐（开关，默认关） (#4424) |
| 2c0d8384398c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 4399 | fix(feishu): stop logging tenant access token fragments (#4399) |
| 966d841d1930 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | retrieval | 4438 | feat(assistant): add durable multi-agent collaboration and live task views (#4438) |
| 2e8b3aa729cc | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4472 | fix(agent): let open_page finish the turn with the answer above it (#4472) |
| 737d237283ee | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | REJECT | assistant-runtime | 4476 | style(assistant): tone down the running child agent highlight (#4476) |
| f07f7ff0282a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | schema | 4489 | fix: reject invalid image inputs before multimodal extraction (#4489) |
| ba253bcbacd2 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4490 | feat(agent): unified agent permission model with grants and run modes (#4490) |
| 09b9c98d545c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4491 | fix: preserve business session identity in model requests (#4491) |
| 728966bc8137 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4496 | feat(chat): fold long streaming timelines and steady their height (#4496) |
| eecfe4b3c8c3 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4492 | feat(automation): scheduled agent runs with in-app notifications (#4492) |
| 8dab7550f506 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4507 | feat(sandbox): 双模式沙箱分配的基础（门控关闭，线上行为不变） (#4507) |
| a8eb7e28fa40 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4506 | fix(automation): enforce execution identity, cancellation, and scheduling limits (#4506) |
| cc29cc8d774d | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4509 | feat(sandbox): 按分配记录定位共享沙箱（门控仍关闭） (#4509) |
| a6cc635ab91f | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4510 | feat(sandbox): 共享机器的用户模式闭环（删除、回收、管理与桌面） (#4510) |
| 968ca9fb1b7d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | models | 4514 | feat(automation): improve model settings, task controls, and notification inbox (#4514) |
| 20597163de35 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4525 | fix(agent): route new knowledge through document ingestion (#4525) |
| c1979838044d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | models | 4522 | refactor(automation): run scheduled tasks through the assistant (#4522) |
| eaa8eda5f0ff | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4534 | fix: preserve source references and refine chat automation UI (#4534) |
| 9fba40d6914f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4535 | feat(chat): animate active timeline icons (#4535) |
| dee512e7bb05 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4524 | fix(settings): keep direct settings closes inside the app (#4524) |
| 6ccc7d12e26d | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4533 | feat(sandbox): 共享沙箱短会话目录 + 移除工具层目录限制 (#4533) |
| e0c28bef3562 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4531 | fix(mcp): invalidate stale OAuth dialog requests (#4531) |
| 0eb298467d07 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4544 | perf(sourceloc): index align matches in one document scan (#4544) |
| df0b2d2ad64c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4523 | fix(auth): let retrieve-scoped API keys discover shared knowledge bases (#4523) |
| e18fb23ed12e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4532 | fix(datasource): enforce sync log retention policies (#4532) |
| 4af13fadc1ef | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4557 | fix(qa): resolve shared KB chat models in their owner tenant (#4557) |
| 5839a611c0b1 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4556 | fix(web_fetch): decode non-UTF-8 HTML pages by declared charset (#4556) |
| 9224b1f40313 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4561 | fix(db): stop logging bound parameters in GORM slow-query logs (#4561) |
| ce231af136fe | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4559 | fix(export): sort conversation messages by timestamp instants (#4559) |
| ec6325313fc0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4560 | fix(citations): match canonically equivalent Unicode text (#4560) |
| e80b2b66c293 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | datasource | 4555 | fix(datasource): truncate failed sync detail at rune boundary (#4555) |
| 757540a754cb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4554 | fix(router): truncate dead-letter knowledge errors at rune boundary (#4554) |
| 43068f0a9d2e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4558 | fix(agent): show legacy empty MCP config as all in editor (#4558) |
| 904ea9628c12 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | frontend | 4551 | fix(automation): reject nonexistent one-shot local times (#4551) |
| 0c3c7c5cc8bd | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4549 | feat(confluence): support personal access token authentication (#4549) |
| 1bcc004a5e5e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4521 | fix(rerank): preserve literal fenced code in model passages (#4521) |
| 81f0dc2d3676 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4518 | fix(rerank): accept bare array responses from self-hosted runtimes (#4518) |
| d5771334c434 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4517 | fix(download): honor language tags in extended filenames (#4517) |
| 8ed3676f11da | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4515 | fix(preview): distinguish image and audio ISO media brands (#4515) |
| 9110cb2da170 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | retrieval | 4502 | fix(postgres): support pgsearch keyword scoring (#4502) |
| e6fd3fd3e2d4 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | other | 4578 | fix(im): resolve resource URLs through bound storage backends (#4578) |
| 8d47e6e979e6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | parsing | 4381 | feat(image): add opt-in, bounded preprocessing before OCR (#4381) |
| 1ba07b0f726e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4583 | fix(web-search): keep error previews valid UTF-8 (#4583) |
| 9981c9fedd7e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4581 | fix(faq): preserve disabled state when importing entries (#4581) |
| e28c68cf552c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | models | 4579,4580,4729,5248,5334 | feat(background): shared background-work runtime (#4579) |
| 92dfa6a1eef2 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4580 | feat(shell): async shell jobs for web and Lite (#4580) |
| 0388343534f9 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | frontend | 4627 | fix(frontend): ignore stale document detail responses (#4627) |
| 73903791eb44 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | datasource | 4625 | fix(rss): preserve full text during article refresh failures (#4625) |
| bc1ade36b933 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | other | 4623 | fix: preserve shared resources during clone rollback (#4623) |
| 3fc6f5743b48 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4588 | fix(gallery): cancel stale image fetches before Blob allocation (#4588) |
| 6df82e47cc42 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4618 | fix(ui): avoid full list reloads while awaiting batch reparse (#4618) |
| debade7114b1 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | datasource | 4614 | fix(datasource): truncate connector error previews at rune boundaries (#4614) |
| e11e919ea132 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4609 | fix(errors): truncate error messages at rune boundaries (#4609) |
| 26a37cb2d0f6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 4602 | fix(import): accept formats advertised by parser engines (#4602) |
| f0e93abafa7f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4565 | fix(feishu): sync child documents of wiki shortcuts (#4565) |
| 2bceacb6378f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | wiki | 4552 | fix(wiki): restore rewritten wkimg placeholders instead of persisting broken links (#4552) |
| 18ca9068738a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4577 | fix(agent): reject oversized sandbox appends before reading (#4577) |
| 1f6234a00864 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4575 | fix(agent): honor read_file match limits when searching (#4575) |
| 38d17e482cf6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4215 | fix(data-analysis): allow safe scalar casts in SQL validation (#4215) |
| 93ec8dad0ec2 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4593 | fix(openaicompletions): keep streamed tool calls without an index apart (#4593) |
| 9a3f80c6daf3 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | models | 4592 | fix(googlegenai): map remaining safety finish reasons to content_filter (#4592) |
| b3fa2d9c4b9b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | models | 4589 | fix(agent): handle context window exhaustion as a length finish (#4589) |
| 15d1dd0590f8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4639 | fix(logger): namespace log format configuration and isolate log tests (#4639) |
| 2f3b04c52e00 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 3949 | fix(agent): preserve multimodal content during message sanitization (#3949) |
| fb2c66ec2d4a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 4573 | fix(docparser): treat anydoc resource limits as permanent parse failures (#4573) |
| 0419d0f92068 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | retrieval | 4584 | fix(retriever): bound vector indexing memory with saved windows (#4584) |
| 96924f571962 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | parsing | 4586 | fix(docreader): crop the original image after detecting on a probe (#4586) |
| 538437e42932 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4121 | fix: store inline images and apply AI budget in document order (#4121) |
| 865cc97fb07e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4620 | fix(frontend): preserve numeric literals in JSON preview (#4620) |
| 8678c468b697 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4479 | fix(preview): reject invalid UTF-8 before decoding CSV (#4479) |
| be2fd9450957 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4605 | fix(wiki): support similar page lookup on SQLite (#4605) |
| b581f9521736 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4562 | fix(docreader): release raw PDF images after encoding (#4562) |
| 1c0abaabb0da | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4220 | fix(sandbox): rebind when attachment staging loses its container (#4220) |
| 62a6d86b08b4 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4566 | feat(faq): add list view toggle (#4566) |
| 640fcb618af7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | other | 4595 | fix(lite): reclaim superseded reparse chunks (#4595) |
| 591b12ca6c40 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | datasource | 3505 | fix(im): only reply to Feishu group messages mentioning this bot (#3505) |
| 99db0a03cea3 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4655 | fix(vectorstore): clarify PostgreSQL requirements (#4655) |
| e4111bdacf41 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4653 | fix(knowledge): keep document toolbar actions inside the pane (#4653) |
| 68dabc25a9dd | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | datasource | 4647 | fix(datasource): escape filenames in generated multipart uploads (#4647) |
| a9ea6a9fb1a5 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4646 | perf(wiki): coalesce graph label updates and skip hidden SVG layout (#4646) |
| 2e647d44caed | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4645 | fix(login): keep the sign-in form visible on phones (#4645) |
| beb5a3774a95 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4643 | fix(datasource): honor skip conflict strategy (#4643) |
| b040b97d4708 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4633 | perf(chunker): avoid quadratic protected span sorting (#4633) |
| 5ae0282a33e8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4632 | fix(docreader): keep Markdown block structure in EPUB chapters (#4632) |
| 314a6fafd718 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4628 | fix(docreader): reclaim memory after large read requests (#4628) |
| 23d6531451b0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4487 | fix(knowledge): hide parser hint for read-only users (#4487) |
| 8c188986a510 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4659 | fix(search): isolate multi-KB embedding dimensions (#4659) |
| 30658b7d43bf | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4499 | fix(mcp): offload chat metadata lookups from event loop (#4499) |
| 45c8a7f12668 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4678 | fix(docreader): preserve transparency in PPTX fallback images (#4678) |
| e1f9a6166a59 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4676 | fix(docreader): preserve external EPUB image references (#4676) |
| bb979f63b9aa | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4679 | fix(wiki): generate SQLite title trigrams per word (#4679) |
| c0e6663c2ec3 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4677 | fix(agent): clear the exhausted-compaction mark when a compaction succeeds (#4677) |
| f64f3d95dd42 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4675 | fix(system): keep sandbox deep-check probe previews valid UTF-8 (#4675) |
| 9e54a69e69e6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4674 | fix(sandbox): keep stderr previews in user-facing errors valid UTF-8 (#4674) |
| 68361299e1ff | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4673 | fix(agent): truncate tool-call hints by runes, not bytes (#4673) |
| 1d328a9600bc | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4672 | fix(agent): compact the unsanitized history on overflow recovery (#4672) |
| 3e6e3bb137e9 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4721 | fix(client): cap SDK error response bodies at 1 MiB (#4721) |
| 0bd6cde12103 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4719 | fix(chat): keep distinct facts in partial-overlap dedup (#4719) |
| 52e4cf8f8e07 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4716 | fix(docparser): recover malformed PDFs with the builtin reader (#4716) |
| 14ca4824dd77 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4715 | fix(docreader): bound embedded PDF image selection memory (#4715) |
| 46f1331a3380 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4729 | fix: preserve shared sandboxes across skill updates (#4729) |
| d8e380046735 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4722 | fix(settings): preserve retrieval changes during autosave (#4722) |
| ca96726889bf | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4711 | fix: show async postprocess duration in trace (#4711) |
| cfb2dda03913 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4701 | fix(rerank): describe score scales by endpoint output (#4701) |
| 236d796147e7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4698 | fix(sqlite): support organization and wiki searches (#4698) |
| 6feabaa4df5c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4730 | fix(knowledge): cap the knowledge-base definition body at 1 MiB (#4730) |
| 65052ea8456a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4695 | docs(api): document VLM setup when creating a knowledge base (#4695) |
| 4f6e6af18360 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4690 | fix(knowledge): configurable question-generation token budget (#4690) |
| 7aa881cac7b7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4689 | fix(knowledge): feed OCR chunks to auto-tag classification (#4689) |
| f929daef6451 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4726 | fix(organization): ignore stale member search responses (#4726) |
| 7f869198659e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4696 | fix(cli): trim env credentials in auth token output (#4696) |
| 8a52858d8771 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 4683 | fix(docreader): prevent XLSX chunking timeouts (#4683) |
| 4aefbe64cb6a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4334 | fix(agent): stop repeated failed tool calls (#4334) |
| 293d659ddd91 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | parsing | 4670 | fix(docreader): report the file size limit in MB (#4670) |
| c554598f2218 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4686 | fix(cli): carry --modified-args/--reason in the exit-10 retry argv (#4686) |
| 657a3ffc88c7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4702 | fix(docparser): budget the CSV table render before padding it out (#4702) |
| ee49d73560f9 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4731 | fix(knowledge): cap the hybrid-search body at 1 MiB (#4731) |
| f40d9697923e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | parsing | 4669 | fix(docreader): preserve regex semantics when splitting text (#4669) |
| 42835ae56c77 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4666 | fix(docreader): preserve declared XLSX shared string parts (#4666) |
| 6019fab4e8bd | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4665 | fix(skills): truncate a downloaded skill error body at a rune boundary (#4665) |
| 9688748b73ff | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4664 | fix(docreader): bound streamed PDF image memory (#4664) |
| 139b4b481b9b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4663 | fix(memory): resolve shared-agent memory in the caller's workspace (#4663) |
| 7298da67a00d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4681 | fix(agent): treat model_context_window_exceeded as a length stop in compaction (#4681) |
| dea0a30c5f23 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4733 | fix(modelcontext): preserve citations in JSON strings (#4733) |
| b476e008e679 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | models | 4184 | fix(models): ask Claude for summarized thinking in adaptive mode (#4184) |
| f1e1e44f0756 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4483 | fix(agent): preserve native integer literals during parameter casting (#4483) |
| c0b0cebf4ec5 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4482 | fix(agent): normalize Python physical newlines before quote checks (#4482) |
| fd7a2586fd58 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4475 | fix(docparser): escape standalone image filenames in Markdown (#4475) |
| 7c8cb4585455 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4735 | fix(settings): ignore stale member list search responses (#4735) |
| e0f7f7ea0d5d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4470 | fix(docparser): attach api key in MinerU protocol detection (#4470) |
| 97d7f0ad7b2b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4459 | fix(search): keep vector hits when keyword retrieval fails (#4459) |
| 18e22de6b239 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4757 | feat(assistant): add contextual entry points and guided actions (#4757) |
| 22a331a2eac6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | frontend | 4758 | feat(assistant): tailor welcome questions to the current page (#4758) |
| 2770f5826e67 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4363 | fix(mcp): add VS Code setup and pin the stdio fallback (#4363) |
| b93535235c5d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4743 | fix(multimodal): fall back to knowledge base VLM when document model is unavailable (#4743) |
| 184cec1ac51d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource | 4738 | fix(feishu-drive): skip OS metadata files instead of failing the sync (#4738) |
| fd6df69d2327 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4468 | fix(web-fetch): report a Chromium deadline as a retryable timeout (#4468) |
| 662abaf9f944 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource | 4736 | fix(feishu): checkpoint sync rounds that skip every node (#4736) |
| c72c7ed6d4a5 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime |  | feat(assistant): ground welcome questions in the open page |
| 093ddd87184f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | other | 4756 | fix(helm): derive safe app rollout strategy for RWO storage (#4756) |
| aa58192f8104 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4755 | fix(models): prevent heartbeats from restoring released concurrency leases (#4755) |
| 49a0ade98cdb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4684 | fix(cli): classify keychain read failures as keychain_denied, not token_expired (#4684) |
| 1a55ed4cd695 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | datasource | 4752 | fix(im): preserve attachment filenames (#4752) |
| ac282d77cdf6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4753 | fix(client): expose knowledge-base parser engine rules (#4753) |
| 30ffee8c4ea1 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4749 | fix(sandbox): rebind a file op when the container has already stopped (#4749) |
| 82aeba357aa8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4748 | fix(modelcontext): keep literal ref text out of citation expansion (#4748) |
| db1b0e1e519c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | evaluation | 4746 | fix(metric): keep every sentence in BLEU and ROUGE scores (#4746) |
| 1fca535a0f98 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | wiki | 4744 | refactor(wiki): remove unused string truncation helper (#4744) |
| b595e874eaba | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4485 | fix(docparser): 限制 CSV 转换膨胀并支持取消 (#4485) |
| 60ef4d77c4b0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 4705 | fix(parser): route PPTX vector media through docreader (#4705) |
| e807e6523eea | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | models | 4594 | fix(googlegenai): count tool-use prompt tokens as input tokens (#4594) |
| cb0e1bc1a940 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | other | 4615 | fix(web-search): truncate the DuckDuckGo result title at a rune boundary (#4615) |
| 2309f63c5d3c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4648 | fix(knowledge): bound batch polling and ignore stale responses (#4648) |
| 3db70c29add6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4637 | feat(server): allow explicit frontend directory in standard edition (#4637) |
| dfa3e5c52bfe | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4636 | fix(docreader): honor explicit MHTML root parts (#4636) |
| ef23a1641b9a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4494 | fix(docreader): preserve code fences during table normalization (#4494) |
| 71c073ac0151 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 4478 | feat(vlm): make max_tokens configurable via VLM_MAX_TOKENS (#4478) |
| 7438142cf808 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4463 | feat(mcp): support document-scoped knowledge search (#4463) |
| 1a510d09621a | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4465 | fix(chat): generate concise sidebar session titles (#4465) |
| 70ee2cf58e3f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4454 | fix(web-search): make default provider changes atomic (#4454) |
| f420ecfa995b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 4452 | fix(docreader): keep spreadsheet cells that say N/A, None or NULL (#4452) |
| c0febacb4361 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4448 | fix(docreader): keep the text of DOCX content controls and tracked insertions (#4448) |
| dc881cb48bb0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4441 | fix(docreader): keep the footer rows of an HTML table in that table (#4441) |
| 48788693b6ef | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | frontend | 4439 | fix(preview): apply Markdown typography to knowledge doc preview (#4439) |
| 75c1178008ce | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4219 | fix(agent): describe uploads when the chat model cannot see images (#4219) |
| 5ca9cabb65e2 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4218 | fix(data-analysis): read legacy xls workbooks (#4218) |
| d59d4f9cfb99 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4202 | fix(client): close the response body on the duplicate-URL path (#4202) |
| 83a2c45dba40 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4197 | fix(cli): emit bool retry_argv flags in the form pflag can parse back (#4197) |
| 501d04280ebc | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4172 | fix(frontend): distinguish graph availability errors from disabled state (#4172) |
| 868198a9d667 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 4160 | fix(docreader): keep Excel header labels unique (#4160) |
| 6b981bfef936 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | other | 4332 | feat(helm): support app.extraVolumes and app.extraVolumeMounts (#4332) |
| 186c9d571cfa | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4360 | fix(housekeeping): scan the queues once per sweep, not once per row (#4360) |
| 735eeb1f2db4 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 3228 | fix(docreader): preserve numeric rows in PDF text extraction (#3228) |
| 35fa71361719 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4324 | fix(frontend): tolerate malformed EPUB paths and clean up failed previews (#4324) |
| 36c40453fa6c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4309 | perf(search): reuse fixed query-expansion regexps (#4309) |
| 91228c923970 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4308 | fix(audit_log): stop the retention loop in the ticker cadence test (#4308) |
| 00a07efcec53 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 3996 | fix(repository): SearchUsers 兼容 SQLite 方言并转义 LIKE 通配符 (#3996) |
| 93d0dd05505c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4280 | fix(agent): 保留上下文超长恢复时的原始消息结构 (#4280) |
| 3f573a490ea1 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | frontend | 4274 | fix(ui): preserve explicit zero chunk_overlap when loading KB settings (#4274) |
| d7c836e6587e | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4267 | fix(frontend): keep distinct reasoning visible beside final answers (#4267) |
| 81aa65d3b9cf | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4266 | fix(docreader): preserve all modern XMind topic groups (#4266) |
| 0b505b90d6b3 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4265 | fix(frontend): release queued refreshes when browser storage fails (#4265) |
| 3d3ff8e95655 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | assistant-runtime | 4264 | fix(client): preserve agent reasoning effort during updates (#4264) |
| 448eac442673 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4162 | test: cover qdrant copy pagination (#4162) |
| 9fe7de2c00eb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4092,4263 | test(security): cover NAT64 encodings in TestIsRestrictedIP_IPv6 (fixes #4092) (#4263) |
| 496d25dc3ca5 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4262 | fix(mcp): honor a leading UTF-8 BOM in chat streams (#4262) |
| 51ee7b869ba3 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4260 | fix(cli): report chunk truncation only when rows are omitted (#4260) |
| a9d01d015446 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4258 | fix(cli): reject invalid jq syntax before polling (#4258) |
| c573d727d8e2 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4256 | fix(cli): preserve raw MCP document download bytes (#4256) |
| 72d68653d0d6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4240 | fix(client): encode file type filters as a comma-separated value (#4240) |
| 191e527a0538 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4213 | fix(ui): allow Owner to demote themselves on the members page (#4213) |
| 6e91b671ee7b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4096 | fix(knowledge): drop generated questions when the switch is off (#4096) |
| aadbd05a9b54 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4205 | fix(embed): keep allowed_origins when a channel update omits it (#4205) |
| 80ce846328d0 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | other | 4196 | fix(skills): explain unfederated skills.sh imports (#4196) |
| 6c57449d6d72 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4143 | fix(agent): invalidate context checkpoints when rewinding steered turns (#4143) |
| 2aef22b60451 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4148 | fix(session): cap text attachments at 32 KiB instead of failing on long lines (#4148) |
| aefe6d22e96d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 4050 | fix(frontend): 通用选择器创建临时数据源前先校验可创建 (#4050) |
| dcec06cbe248 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4165 | fix: reject missing qdrant embeddings (#4165) |
| c100c07fde34 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | retrieval | 3089 | fix qdrant collection matching (#3089) |
| d2d8e34aa793 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4034 | fix(chat): lazy-load noVNC only when opening sandbox desktop (#4034) |
| 6520c19ffd3b | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4123 | fix(build): inject version metadata into compose-built app images (#4123) |
| 44f16dd2f216 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | frontend | 4118 | fix(embed): preserve draft when attachment read fails (#4118) |
| 36de0d2d580e | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 3088 | fix(sandbox): support Docker Desktop socket permissions (#3088) |
| a731395b1036 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | other | 3618 | fix(lite): load dotenv files before server startup (#3618) |
| 07e6a06d76a2 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 3853 | fix(chat): preselect the answer's knowledge base when saving to a KB (#3853) |
| 208d76cf5669 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models | 3955 | fix(agent): validate graph relation evidence in every query scope (#3955) |
| fae4afd902e7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | parsing | 4030 | fix(mineru): split large Cloud PDFs without checkpoint storage (#4030) |
| ed142ba3c719 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 3988 | fix(download): preserve existing files when transfers fail (#3988) |
| 6d8adb7c8aa8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4003 | fix(agent): retain new file paths when compaction tracking is full (#4003) |
| 42cc49333f3d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4002 | fix(agent): reject overlapping matches in unique sandbox edits (#4002) |
| 8d87d5e70cb1 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime |  | fix(assistant): let the assistant list the artifact library |
| 26fe2a08e9f6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | frontend | 4762 | feat(assistant): give each settings page its own starter questions (#4762) |
| 98fb3f91c223 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4473 | fix(datasource): make knowledge replacement transactional (#4473) |
| 0645a572e65d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 3852 | fix(datasource): retain retry cursors on ingestion failure (#3852) |
| e93739625e0d | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | other | 4501 | fix(automation): prevent premature SQLite automation claims (#4501) |
| f319acf78358 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4629 | fix(agent): recover final-answer context overflow and propagate synthesis errors (#4629) |
| cdd70b35d522 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4253 | fix(models): preserve string fields in streamed tool arguments (#4253) |
| 38621dba8758 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4255 | fix(models): assemble multiline provider SSE packets (#4255) |
| 8317220bc8fb | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4530 | fix(chat-pipeline): honor normalized graph search targets (#4530) |
| 9ae4f3efcd39 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4292 | fix(kb-delete): give wiki cleanup its own longer timeout budget (#4292) |
| 56425b151d8f | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 3921 | fix(sandbox): recover timed-out filesystem operations and staged attachments (#3921) |
| ae6e35678302 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | other | 4621 | fix(knowledge): add missing POST /knowledge-bases/:id/rebuild-index route (#4621) |
| 12ffe1afe4c7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4446 | fix(docparser): decode GBK and UTF-16 text files in the simple reader (#4446) |
| 90db95d81161 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4498 | fix(docreader): recognize Unicode BOMs before legacy decoding (#4498) |
| 1bc28444f4a7 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4276 | fix(chunker): preserve explicit zero chunk_overlap on ingest (#4276) |
| 24e409bea1c8 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4691 | fix(knowledge): strip think blocks from generated questions and summaries (#4691) |
| eca7ffd4bbb5 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4186 | fix(chat): retry history loading after transient failures (#4186) |
| 6c9a1176c519 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | frontend | 3213 | fix(tenant): honor default storage quota across creation paths (#3213) |
| b5550eff9a1d | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | datasource | 4505 | fix(datasource): retain scheduled syncs after oversized DingTalk files (#4505) |
| d25fed4ba295 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4765 | fix(ui): keep knowledge folders readable and shrink tag editing (#4765) |
| 3d76b486e438 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4780 | fix(agent): discard failed stream drafts before retry (#4780) |
| c8f1a66df5de | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | wiki | 4773 | fix(mcp): reject malformed knowledge base selectors (#4773) |
| 4beff972f1bc | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other | 4770 | fix(config): reject malformed environment-expanded YAML (#4770) |
| f5b055319377 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4766 | fix(models): preserve Responses API refusal text (#4766) |
| 04bd71e5a008 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4774 | fix(agent): show matches in long file search lines (#4774) |
| 25cdf45209ab | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | evaluation | 4771 | fix(metric): normalize MAP by all relevant documents (#4771) |
| 256a3f296686 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4076 | feat(lite): ask before host deletes and widen the sandbox on approval (#4076) |
| c5de34d286f9 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | frontend | 4824 | fix(frontend): show persisted approvals as parked instead of countdown (#4824) |
| dacb9c2643bd | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | PARTIAL | evaluation | 4822 | feat: add workspace default settings for models and web search (#4822) |
| c8c840607915 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models |  | Implement DSML tool call extraction and filtering in OpenAI completions |
| bb73a15241bc | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models |  | fix(openaicompletions): validate recovered DSML tool calls |
| 3b306d9b081c | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime |  | fix(agent): preserve manual markdown whitespace |
| bad6d38390ac | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | other |  | fix(mcp): reject chat streams without completion |
| e288b66d6727 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | models |  | fix(vlm): bound WeKnoraCloud vision response bodies |
| 8277a259b882 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime |  | fix(agent): disable thinking during final answer synthesis |
| 1451b5df4163 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | models |  | fix(chat): carry Ollama's done_reason on the final stream chunk |
| 9d872b33dc93 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | MERGE | models |  | style(chat): split a long test line |
| 500d2ff43f10 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | evaluation |  | fix(metric): preserve zero precision in unsmoothed BLEU |
| c7e3ed396e7f | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | evaluation |  | fix(metric): normalize NDCG against the full ideal ranking |
| e8e0d2ed4bd6 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | retrieval |  | fix(lite): skip empty tokenized FTS queries |
| c73c06b4b0a9 | v0.8.3..v0.9.0 | UNRESOLVED | PENDING | ADAPT | retrieval | 4836 | feat: prepare v0.9.0 release with assistant onboarding (#4836) |
| f17ee8a8da90 | v0.8.3..v0.9.0 | UNRESOLVED | REVIEWED | ADAPT | evaluation | 4864 | docs: finalize v0.9.0 release notes and upgrade guidance (#4864) |
| 6699eab85d0e | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 4785 | feat(sandbox): add session-isolated desktops and agent-browser login sharing (#4785) |
| 40192ace214c | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | retrieval | 4792 | feat(websearch): add DeepSeek search and fetch (#4792) |
| 791881b54b3b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models | 4862 | fix(vlm): treat an Ollama reply that stopped on length as truncated (#4862) |
| a40d398be077 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | models | 4854 | fix(ollama): reject chat responses without completion (#4854) |
| 7c80f8c5e8eb | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4853 | fix(sandbox): keep script validator context on the match and on rune boundaries (#4853) |
| f7abd14428b8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4852 | fix(im): capitalize the whole first character of an MCP tool name part (#4852) |
| c8896e4aaa36 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4850 | fix(memory): score Chinese recall on word boundaries (#4850) |
| 8d895eda984d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4841 | fix(data-analysis): clean up tables after cancellation (#4841) |
| b9c8e86ebc9a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4834 | fix(models): report length when a Responses tool call is cut off by max_output_tokens (#4834) |
| 5bfc2208cfce | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4831 | fix(faq): retry imports after transient tenant lookup failures (#4831) |
| 13d03d624e97 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4823 | feat(search): let knowledge-search query with an image (#4823) |
| b09364363e75 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4818 | feat(auth): support opt-in OIDC PKCE S256 (#4818) |
| 078f65c45075 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4812 | fix(chat): parse inline think blocks outside code spans (#4812) |
| aae5163b3160 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4810 | fix(agent): honor byte budgets in read_file query results (#4810) |
| 7d89fc15186e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4808 | fix(im): keep literal think markup in final messages (#4808) |
| de49a9bb81ed | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4805 | fix(agent): keep the chat endpoint in sync with the selected agent's mode (#4805) |
| b0ce7ebf3ea7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4802 | fix(faq): cap the batch upsert body before the array is materialized (#4802) |
| 75fca67c163d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4800 | fix(chat): cap the chat request body before the reader buffers it (#4800) |
| c12ced90573c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki | 4799 | fix(wiki): recognize GFM tables in rewrite row guard (#4799) |
| 070ebae4fe23 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | wiki | 4797 | fix(wiki): update backlinks incrementally (#4797) |
| 8bb2a368062c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 4795 | feat(confluence): preserve page table structure (#4795) |
| 47c5e934d80d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4793 | fix(agent): validate todo plan step statuses (#4793) |
| b4ac427948c9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4791 | fix(client): report incomplete SSE data frames (#4791) |
| 59e33a71f1f8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4788 | fix(wiki): count pages across nested directories (#4788) |
| c67d936efad1 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | parsing | 4769 | feat(settings): display docreader build information and correct Go version (#4769) |
| 0a726dc46623 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4768 | fix(agent): preserve Unicode offsets in query snippets (#4768) |
| 8cf6ba572bc4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 4740 | feat(search): give same-parent hits one top-k slot on knowledge search (#4740) |
| c3b9c71ca568 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4718 | feat(knowledge): select an independent question-generation model (#4718) |
| 8dc8ada7481a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | datasource | 4717 | fix(im): bound every IM platform response body (#4717) |
| af6acd4efce3 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4707 | feat(wiki): support manual-only knowledge bases (#4707) |
| 3998326b1e16 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4700 | feat(frontend): browse knowledge folders when mentioning a file (#4700) |
| 2db2859ccb61 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4694 | fix(agent): cut shell_exec headlines on a rune boundary (#4694) |
| 53a717da9774 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4662 | fix(frontend): default the wiki graph overview to a high hierarchy level (#4662) |
| a804f8eef588 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4657 | fix(mcp): configure ask timeout and report progress (#4657) |
| e798a8c23353 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 4631 | feat(embed): add browser-local chat history (#4631) |
| aef5191d3a97 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4610 | fix(data-analysis): recover Excel sheet discovery from workbook metadata (#4610) |
| 76cbed812798 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | datasource | 4601 | feat(datasource): add Nextcloud WebDAV connector (#4601) |
| 171060f76f07 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4398 | fix(docparser): bound parse-API JSON responses and failed-response previews (#4398) |
| 5fe6f37fc738 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | parsing | 4350 | fix(parser): expose MinerU legacy hybrid effort (#4350) |
| 4cfb929df6f2 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | retrieval | 4349 | feat(database): add DB_MAX_OPEN_CONNS to cap the Postgres pool (#4349) |
| bf5cd1f7fba8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | REJECT | frontend | 4804 | feat(chat): add hold-to-talk voice input backed by the agent's ASR model (#4804) |
| 7592984785b8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 4904 | fix(i18n): remove Simplified Chinese residue in zh-TW locale (#4904) |
| 7caa6cf3672d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4927 | fix(sandbox): cut arg and stdin validation context on a rune boundary (#4927) |
| 31b50f39a578 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4926 | fix(sqlite): make retrieval index deletions atomic (#4926) |
| 80e8345903ce | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | parsing | 4928 | fix(docparser): cut MinerU error body previews on a rune boundary (#4928) |
| c54b5d14530e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | schema | 4929 | fix(audit): widen audit_logs.actor_user_id to fit embed and MCP actors (#4929) |
| 3b5965be16e8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4980 | fix(agent): cut shell output and history truncations on a rune boundary (#4980) |
| 8cdc0c23a3d9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4918 | fix(yuque): skip empty and HTML-shell document bodies (#4918) |
| a1661e3885a0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4921 | fix(search): keep image queries out of the text fallback (#4921) |
| fe19cc869f81 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 4821 | fix(session): use artifact library response in handler (#4821) |
| a2fbb6546fe4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5000 | fix(docreader): match decomposed glyph text in PDF source locators (#5000) |
| 2799e7bf7137 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4999 | fix(docreader): retain nested table text in DOCX fallback (#4999) |
| 02a58a421d2b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4998 | fix(docreader): honor HTML charset declarations in MHTML parts (#4998) |
| f79aa612658b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 4997 | fix(docreader): round percentage display ties away from zero (#4997) |
| 6754991551aa | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | retrieval | 4807 | feat(web-search): add SearchApi provider (#4807) |
| 904e0dfd4897 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | models | 4784 | feat(models): add Claude 5.5 models to the OpenRouter catalog (#4784) |
| fb928da8b85e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | evaluation | 4995 | fix(metric): count duplicate document IDs only once in retrieval metrics (#4995) |
| aece813e8048 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4994 | fix(utils): cut truncated LLM request logs on a rune boundary (#4994) |
| 4cca10fb371b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4992 | fix(client): bound successful response bodies in the SDK (#4992) |
| 569a942f99a8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4990 | fix(agent): bound cumulative fallback summary text (#4990) |
| 5504b9bf1b8d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models | 4989 | fix(client): recover deepseek-flash DSML calls with doubled bars (#4989) |
| 92e13d46fd1d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 4988 | chore(deps): bump github.com/mattn/go-runewidth from 0.0.30 to 0.0.31 in /cli in the cli-deps group (#4988) |
| 0b54db6d83b0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4977 | fix(deploy): support subpath-aware OIDC and frontend navigation (#4977) |
| 9c1b27402c04 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4982 | fix(agent): preserve numeric literals when casting string arguments to numbers (#4982) |
| 1ac338025540 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4979 | fix(agent): preserve numeric values in serialized array arguments (#4979) |
| 461231be98bc | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4976 | fix(knowledge): decode JSON generated-question completions (#4976) |
| 5c65b7314d0b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4975 | fix(mcp): preserve numeric arguments through tool execution (#4975) |
| bbecedf14f3a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4973 | fix(agent): cut debug content previews on a rune boundary (#4973) |
| 304b319ae999 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 4971 | fix(knowledge): cut DocReader log previews on a rune boundary (#4971) |
| 676fd5fcb49c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4328 | fix(client): normalize trailing slashes in the base URL (#4328) |
| 2bc713be516a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parser | 4972 | fix(parser): preserve image sources in mixed PDFs (#4972) |
| 41950b53f09c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4876 | fix(embed): cap the visitor chat body before the payload rewrite (#4876) |
| 691e2f427d49 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | models | 4714 | feat(provider): add Runcrate as an OpenAI-compatible model provider (#4714) |
| c7e081b08011 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 4949 | fix(proxy): restore chunked transfer encoding for /api/ responses (#4949) |
| 967a4c3ec450 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 4966 | fix(docreader): allow protobuf framing at file size limits (#4966) |
| 7bfc4486ad22 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4965 | fix(localsandbox): cut command log previews on a rune boundary (#4965) |
| b4db28b1f4e7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4963 | fix(docparser): configure MinerU image extraction budget (#4963) |
| cfc55f3b7d6a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4957 | fix(auth): prevent stale token refreshes from affecting new sessions (#4957) |
| bdcecfa97b58 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4956 | fix(client): dispatch default SSE message events in ContinueStream (#4956) |
| cdb6ac8f5d60 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4954 | feat(memory): add tenant-admin subject management (#4954) |
| 0551dd79c2aa | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4953 | feat(confluence): sync document attachments (#4953) |
| 961c9304e40e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 4820 | fix(wiki): retry conflicted pages within the current batch (#4820) |
| 7c12f02aa164 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4950 | fix(agent): defer reaping a run whose state read fails (#4950) |
| d80464998691 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4685 | fix(event): isolate event metadata across concurrent handlers (#4685) |
| fb14a9be5731 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | models | 4948 | fix(llm): decode list-form message content from OpenAI-compatible servers (#4948) |
| 1c9e9896d0eb | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | knowledge | 4942 | feat(chunks): support editing image OCR and captions (#4942) |
| 7ee3db863562 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | models | 4939 | fix(ollama): synchronize service availability reads (#4939) |
| e8529058c330 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4938 | fix(client): use streaming timeout policy for single-file downloads (#4938) |
| 295beb66a8d4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4937 | fix(web-fetch): honor the HTML document base for relative URLs (#4937) |
| a41281c9df29 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | retrieval | 4936 | fix(web-search): parse DuckDuckGo redirect query parameters (#4936) |
| ccd34de7295f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4935 | fix(notion): preserve multiline cells in Markdown tables (#4935) |
| 94784424bc99 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 4934 | fix(notion): keep embedded backtick fences inside code blocks (#4934) |
| 67a19c685a86 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4933 | fix(docparser): split JSON through deeply nested single-key wrappers (#4933) |
| 164f436852ad | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 4932 | fix(client): accept bare CR line endings in SSE streams (#4932) |
| 4760246661ac | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4931 | fix(chunker): preserve literal trailing hashes in heading context (#4931) |
| dbd537595ff1 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4930 | fix(docparser): preserve table text when stripping layout attributes (#4930) |
| 3961e156acec | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4747 | fix(faq): prevent stale tag requests from overwriting current state (#4747) |
| 8c51520c15b9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 4919 | fix(doris): bound the stream load response and its error preview (#4919) |
| 006dc38c516e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4912 | fix(frontend): resolve markdown preview images from sibling files (#4912) |
| 6c9f2af3c9ef | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4910 | fix(middleware): redact data URI payloads in request logs (#4910) |
| 6f3fe42fa203 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4909 | fix(sandbox): rebind when exec never starts in the container runtime (#4909) |
| 55eea4b67aa0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 4907 | fix(knowledge): keep trace requests current when switching documents (#4907) |
| a904b4758db8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 4903 | fix(chat): avoid TDZ when mounting an active agent timeline (#4903) |
| 0335763eecdb | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 4900 | fix(session): decode JSON title completions before cleanup (#4900) |
| 5203d9ae6c6f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 4893 | fix(docreader): preserve fenced base64 image examples (#4893) |
| cfdfe9b82634 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | retrieval | 4869 | fix(retrieval): make tied RRF ranks deterministic (#4869) |
| edf604d6f214 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4885 | fix: reject conflicting FAQ import instances before processing (#4885) |
| 62187c566558 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4884 | fix(agent): contain knowledge graph worker panics (#4884) |
| 6a4ab2503aef | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4877 | fix(session): report an oversized attachment as the upload limit (#4877) |
| dbacd57841d4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 4872 | fix(chat): release concurrency slots when cancelled streams are idle (#4872) |
| 0231dfb50682 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | models | 4875 | fix(tracing): record provider stream failures in Langfuse (#4875) |
| a07b171d45e8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | models | 4874 | fix(limiter): honor runtime limit changes in local model pools (#4874) |
| 98d3bbc62e7f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | evaluation | 4871 | perf(metric): reuse the fixed word-tokenization regexp (#4871) |
| 07f36ed55eef | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | models | 4870 | fix(embedding): reject non-positive batch sizes before pooling (#4870) |
| 9fa18dbc9324 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 4866 | fix(frontend): skip organization requests for reserved agent scopes (#4866) |
| b1cfaabf6441 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 4858 | docs(mcp): add Baizhi Cloud Browser resource-management example (#4858) |
| 9b1151410a34 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4857 | fix(knowledge): bound generated index inputs during ingestion (#4857) |
| 9a076d37f106 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | wiki | 4825 | fix(wiki): reject degenerate rewrite output (#4825) |
| e2a57344708f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 3364 | feat(retriever/postgres): build the HNSW index for any embedding dimension (#3364) |
| 2d1cd2712acb | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki | 4732 | feat(system): add document progress and bounded Wiki starts (#4732) |
| efdca5bae6c1 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 4902 | feat(website): add community adopter showcase (#4902) |
| f851d40f8b54 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 5029 | fix(docs): encode gallery screenshot as PNG (#5029) |
| 43f63dec29ea | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5032 | fix(gallery): align image evidence editing with viewer controls (#5032) |
| b0a542c11e49 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | wiki | 5033 | fix(wiki): clarify graph detail slider and stabilize legend width (#5033) |
| d9c1cf65f0d8 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 5035 | fix(sandbox): share one session browser between the desktop and the agent (#5035) |
| cfad7756f802 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 5046 | fix(sandbox): raise the Cube template writable layer to 64G (#5046) |
| 02e30e9f5f99 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | models | 5050 | feat(lite): add per-session host auto-review and scoped file approvals (#5050) |
| 64fb9c0cc1d0 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 5047 | feat(credential): encrypted vault and secure form for sandbox logins (#5047) |
| e3fb2335bf3f | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 5031 | fix(browser): upgrade BrowserSkill to v0.4.1 (#5031) |
| a16f838012a5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5178 | docs: fix KnowledgeQAStream example in English client README (#5178) |
| 2050a2585315 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5292 | fix(docreader): reject HTTP error pages during URL import (#5292) |
| a4fb7140fd4e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5286 | fix(mcp): normalize trailing slashes in API base URLs (#5286) |
| cbfa85c9f51a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5228 | fix(mcp): preserve SSE frames across split CRLF boundaries (#5228) |
| 755669619637 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5222 | fix(docreader): normalize reversed PDF crop bounds (#5222) |
| 4d2ff8ee6cf3 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 5066 | fix(docreader): preserve multiline XMind hierarchy (#5066) |
| 6e6ac7d095ac | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 5293 | fix(wiki): preserve literal queries for SQLite search (#5293) |
| 5e505926ee93 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 5248 | fix(agent): observe all requested jobs in any-mode waits (#5248) |
| 6e32485a1fc5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5230 | fix(client): honor a leading BOM in SSE streams (#5230) |
| 135e115e929b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5206 | fix(frontend): allow spaces when renaming knowledge folders (#5206) |
| 55a846e5fd3f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 5197 | fix(agent): point read-only guidance at the execution permission selector (#5197) |
| 286364ff8d52 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | frontend | 5196 | fix(frontend): leave 1M of multipart overhead in nginx client_max_body_size (#5196) |
| a656fe0331aa | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 5159 | feat(helm): support app.podAnnotations on the app pod template (#5159) |
| c4ae72706dc0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 5130 | fix(rerank): reject responses without a results array (#5130) |
| 3b2186b68641 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 5117 | fix(session): cap the host approval mode body before binding (#5117) |
| 2e369ec4d4b8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 5105 | fix(vlm): send the default temperature as exactly 0.1 (#5105) |
| e907f399e4d7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5019 | fix(agent): preserve numeric literals when casting to strings (#5019) |
| 4ba199b5b63f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5016 | fix(yuque): detect BOM-prefixed empty and HTML bodies (#5016) |
| b2cccea772c5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 5015 | fix(models): avoid overflow when splitting large batches (#5015) |
| 19b4b029e12a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 4986 | fix(docreader): preserve spreadsheet text identifiers and cell types (#4986) |
| 77ac9d7b5b57 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 4015 | fix(cli): keep large JSON numbers exact in raw api output and dry-run plans (#4015) |
| fbb3357f248e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models | 4392 | feat(chat-history): add safe workspace message-index cleanup (#4392) |
| 32cca833602a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 3529 | feat(tracing): support custom metadata via X-Langfuse-Metadata header (#3529) |
| 515fae60a219 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5261 | fix(mcp): count endpoint names in characters, not bytes (#5261) |
| 47c2e6828fe0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 5301 | fix(models): preserve type and source on partial updates (#5301) |
| 015408bc9691 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | retrieval | 5299 | fix(graph): preserve retryable Neo4j write failures (#5299) |
| 757eed839f95 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | retrieval | 5298 | fix(agent): let the assistant configure rerank models (#5298) |
| 6b2143bc6223 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5288 | fix(faq): make paginated entry ordering deterministic (#5288) |
| 96d2a0f53c69 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 5141 | fix(mcp-server): prefer exact agent IDs over name matches (#5141) |
| 0d8a820065e0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 5217 | fix(retrieval): exclude chunks from cancelled documents (#5217) |
| 7c6be8bdf21e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 4649 | feat(gallery): sort PDF images by source page (#4649) |
| 6d6049404f2d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 5057 | fix(docparser): send Authorization header on legacy MinerU /file_parse and /docs probes (#5057) |
| 6749d78f7abd | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 5233 | fix(mcp-server): allow creating sessions without a knowledge base (#5233) |
| 954646fb6564 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5123 | fix(mcp-server): preserve partial answers on explicit chat stops (#5123) |
| 38741bb1fbae | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5103 | fix(mcp-server): add timeout to non-chat API requests (#5103) |
| dd09f4f03ecf | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 5259 | fix(qa): resolve the rerank model on the KnowledgeQA pipeline (#5259) |
| 5c0e9dd272eb | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5282 | fix(knowledge): count recents and favorites from the resolved lists (#5282) |
| 0faa5b14865d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5280 | fix(housekeeping): recover soft-deleted deleting rows and reap their spans (#5280) |
| 1ed36565dcd8 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 5276 | fix(runtime): release shell sweep claims atomically (#5276) |
| 1d16a1a01de7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5260 | fix(agent): budget rendered document query rows (#5260) |
| 738e675e7889 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 5256 | fix(wiki): render relative Markdown document links as text (#5256) |
| 49199c0ac087 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5201 | fix(chat): restore parked approval state after reload (#5201) |
| 0814582f3ad3 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5194 | fix(mcp): release lifetimes of disconnected cached clients (#5194) |
| 85ec3c97c5d5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5185 | fix(ima): pass downloaded document folders to ingestion (#5185) |
| 473989ddaf49 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 5180 | fix(agent): avoid tool-call ID collisions during normalization (#5180) |
| 2bab4e48ebe7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5164 | fix(data-analysis): accept a plan wrapped in prose or an odd code fence (#5164) |
| 18b15267845c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | parsing | 5163 | fix(docparser): cut MinerU raw response dumps on a rune boundary (#5163) |
| 06be26911bba | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5120 | fix(chat): recover interrupted replay connections (#5120) |
| b6d535fc821a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5119 | fix(embed): strip host context from getUserQuery for save-to-knowledge-base (#5119) |
| e25074fb3521 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 5170 | fix(wiki): count pages with JSON null in_links as orphans on PostgreSQL (#5170) |
| 4eea8b8f19ae | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5118 | fix(agent): cut the tool output log preview on a rune boundary (#5118) |
| f124adc54742 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5149 | fix(docreader): keep PDF lines whole when glyph boxes differ in height (#5149) |
| de53f6838c37 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5147 | fix(docreader): preserve omitted DOCX table columns (#5147) |
| 3a42b5a0ac65 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5136 | fix(docreader): honor PDF image repetition threshold (#5136) |
| 44574c8e7c39 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5131 | fix(docreader): preserve titles on embedded Markdown images (#5131) |
| cd732826a1d6 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 5122 | fix(docreader): preserve UTF-16 EPUB chapter text (#5122) |
| 80f35a618a67 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | parsing | 5039 | feat(docparser): let self-hosted MinerU parse xlsx (#5039) |
| 7029f7102ae3 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | parsing | 5156 | fix(docparser): preserve DOCX vector assets through fallback (#5156) |
| c9032f00c13a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5153 | fix(chat): ignore stale session loads across conversation visits (#5153) |
| 83ce23a7457a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5137 | fix(chat): stabilize session batch deletion and prevent duplicate requests (#5137) |
| 38837bf5f09a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5175 | fix(chat): dismiss session action menus on Escape (#5175) |
| 503abdb4a361 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5177 | feat(cmdk): open search hits at the matching source passage (#5177) |
| 26723dca3ba5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 5181 | fix(chunker): enforce explicit token limit as a hard chunk budget (#5181) |
| fa96d915dbb8 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | retrieval | 5255 | docs(swagger): align annotations with registered routes (#5255) |
| 2d4ba31d89bf | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource | 5251 | fix(datasource): retry failed sync completion writes (#5251) |
| 0e9387fdf8d9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 5232 | fix(datasource): retry failed sync metadata reads (#5232) |
| 735b927e120c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5106 | fix(datasource): treat VLM/ASR prerequisite rejections as permanent (#5106) |
| b1bb33971abf | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 5207 | fix: preserve storage bindings on model-only config updates (#5207) |
| 417e39593642 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 5223 | fix(handler): preserve omitted knowledge base configuration (#5223) |
| e50ea9fe30c5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 5215 | fix(docparser): name the engine and surface the upstream error on parse failures (#5215) |
| 20f6f724f50b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models | 5209 | fix(frontend): scope the last-chat-model key per user (#5209) |
| ecef4ef3b982 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki | 5173 | fix(wiki): keep code examples out of link derivation and repair (#5173) |
| ddbe53474ee6 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5158 | fix(frontend): preserve Markdown emphasis delimiter pairs (#5158) |
| a19c4ce4fd1f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5154 | fix(preview): preserve Mermaid labels and styling in file previews (#5154) |
| f2b59a4e8f52 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5061 | fix(docreader): honor implicit MHTML root (#5061) |
| e8bb1c395c06 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 5018 | fix(docreader): preserve spine order in EPUB ZIP fallback (#5018) |
| 4e40a10ee1aa | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5081 | fix(frontend): clear previous knowledge and file references in new chats (#5081) |
| cbdcebabf48c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5065 | fix(chat): recover citation previews after transient failures (#5065) |
| 4746d97d8410 | v0.9.0..v0.9.1 | PATCH_ID | PENDING | ALREADY_PRESENT | parsing | 5536 | fix(ci): pin DocReader tests to Ubuntu 24.04 (#5536) |
| 26d062e35cbf | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5450 | fix(agent): treat an unset MCP selection mode as none, not all (#5450) |
| 27e7edf147f8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5124 | fix(obs): remove public-read ACL from SaveBytes PutObject (#5124) |
| 9d2ffd63bda1 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 5186 | fix(wiki): preserve source pages during document reparse (#5186) |
| a124732dbf0c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | schema | 5067 | fix(im): isolate user and thread session mappings (#5067) |
| f060553906b9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | wiki | 5361 | fix(knowledge): fence subtask releases by parse attempt (#5361) |
| 4cb435e10ec4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5245 | fix(knowledge): fence multimodal counters by image batch (#5245) |
| f9e485ecdb80 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | datasource | 5514 | fix(ima): preserve deletion tracking after failed replacements (#5514) |
| 273e33c6a396 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5516 | fix(ima): reject incomplete listings before reconciling deletions (#5516) |
| ff016ebf322b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 5431 | fix(confluence): retain failed pages for deletion reconciliation (#5431) |
| 881e9e914bd2 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5545 | fix(yuque): reject repeated final document pages (#5545) |
| 0cd0d8530286 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | datasource | 5550 | test(notion): keep attachment SSRF validation offline (#5550) |
| 181ec5f46192 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5548 | fix(notion): reject search pages missing a continuation cursor (#5548) |
| 8361597b6aa9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | wiki | 5553 | fix(feishu): reject incomplete Wiki pagination without a token (#5553) |
| f120e8f220f6 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 5554 | fix(feishu): reject incomplete Drive pagination without a token (#5554) |
| 04bfe3123612 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 5008 | fix(weaviate): preserve per-source vector identity within a chunk (#5008) |
| ad76aa43a66d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | retrieval | 5237 | fix(graph): report failed Neo4j deletion batches (#5237) |
| 96d99e520972 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 5359 | fix(retrieval): select primary hits after chunk hydration (#5359) |
| f4d01032d8cc | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5393 | fix(agent): reject blank final synthesis answers (#5393) |
| fd207aaa47c2 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | parsing | 5121 | fix(docparser): support self-hosted MinerU 4.1 Tasks (#5121) |
| 8b7c9d84dc94 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models | 5406 | fix(models): recover terminal Responses tool calls (#5406) |
| 5be3f0863982 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models | 5423 | fix(ollama): retain streamed tool calls across frames (#5423) |
| 11da4aa71fc8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models | 5443 | fix(ollama): preserve native tool call IDs (#5443) |
| 8a553a0e6a3c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | models | 5457 | fix(gemini): normalize nullable tool parameter schemas (#5457) |
| 5dd53effac6f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5025 | fix(agent): resolve shared KB storage for data analysis (#5025) |
| 27abfe5dbd61 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5075 | fix(agent): preserve shared image references from read_document (#5075) |
| 024ca39bb086 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | retrieval | 5396 | fix(retrieval): record citation-source image handles as message evidence (#5396) |
| 1025118c1ea9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5382 | fix(mcp): surface errors after partial ask answers (#5382) |
| fd4122a63c2e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5383 | fix(chat): reject parser-reported attachment failures (#5383) |
| d8c8ecd3ff95 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5384 | fix(chat): stop cleanup batch after delete failures (#5384) |
| 79298a358387 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | evaluation | 5385 | fix(knowledge): return sync passage processing errors (#5385) |
| 082830415161 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | models | 5253 | fix(qa): report token usage on quick-answer complete events (#5253) |
| 71a2b8214af5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource | 5038 | fix(datasource): skip replay of finished sync rounds on retry (#5038) |
| 39d18665b182 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 5433 | fix(datasource): preserve pause state during sync writes (#5433) |
| b0b87de70c9c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | datasource | 5542 | test(yuque): keep custom base URL validation offline (#5542) |
| f852cfaf153a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5448 | fix(docreader): preserve inline base64 image examples (#5448) |
| 06d24305a513 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5006 | fix(agent): preserve final synthesis truncation in streams and history (#5006) |
| 206fdaf847e7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | datasource | 5418 | fix(datasource): retry cancelled syncs when the log write fails (#5418) |
| eceeb9432412 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | retrieval | 5424 | fix(retrieval): reject changed chunk revisions after rerank (#5424) |
| f446e0c211f9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | datasource | 5349 | fix(feishu): reject encrypted callbacks with a partial AES block (#5349) |
| 60eafa74786f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5377 | fix(knowledge): check parser engine before reparse deletes existing content (#5377) |
| 23fdef101868 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5466 | fix(session): end SSE responses after a final message-persistence error (#5466) |
| 7c87789522ed | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5405 | fix(im): share knowledge import format validation (#5405) |
| 829c02606efa | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | frontend | 5401,5409 | fix(citation): keep display-math blocks intact before a citation tag (issue #5401) (#5409) |
| ad9149dd1bd2 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | REJECT | other | 5417 | fix(build): strip LLVM LTO sections from the anydoc archive (#5417) |
| 110be5e87469 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5027 | fix(feishu): skip child expansion for a shortcut without its origin (#5027) |
| e91630db0e8d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5042 | fix(notion): retain paragraph and to-do descendants (#5042) |
| a0b343ef1e47 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5043 | fix(rss): resolve article resources against the final URL (#5043) |
| 7c90c494d947 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | datasource | 5434 | fix(rss): preserve plain text in JSON feed imports (#5434) |
| 810a9392d1ab | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5463 | fix(rss): discard the batch when sync is canceled (#5463) |
| c39eecbf65bd | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5493 | fix(yuque): discard canceled sync results (#5493) |
| 3b26feab774d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5503 | fix(yuque): sync notes without version timestamps (#5503) |
| 61350b545274 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5541 | fix(yuque): honor HTTP dates in Retry-After (#5541) |
| 1ec64fa45c67 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | datasource | 5544 | fix(yuque): preserve Markdown that starts with custom HTML elements (#5544) |
| e9764e52a984 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | datasource | 5546 | fix(yuque): bound TOC ancestor traversal by depth (#5546) |
| 64abf163ddb9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5549 | fix(notion): encode block pagination cursors (#5549) |
| 1d3f90da26e1 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5551 | fix(notion): preserve backticks in inline code (#5551) |
| 5d97b55999bd | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5552 | fix(notion): preserve parenthesized Markdown link URLs (#5552) |
| 28a85a56ee01 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | wiki | 5555 | fix(feishu): encode Wiki pagination tokens (#5555) |
| 1c44d6a4131e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5556 | fix(rss): normalize custom feed header names (#5556) |
| 71cccb57852e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 5327 | fix(agent): keep approval write and stdin previews on a rune boundary (#5327) |
| 9639e656cbe1 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 5332 | fix(agent): invalidate file cache after inline async shell jobs (#5332) |
| ceb36a414172 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | assistant-runtime | 5334 | fix(agent): replay background notices when resuming runs (#5334) |
| 84b9e275f708 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5350 | fix(docparser): handle missing reader results without panicking (#5350) |
| c3d1cac42f3c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5356 | fix(knowledge): retry transient knowledge-base reads during parsing (#5356) |
| db3fb7d34888 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5478 | fix(agent): normalize integer arguments without rounding (#5478) |
| 7866cbce8150 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | retrieval | 5483 | fix(agent): retain all fitting ranked search hits (#5483) |
| 4208950fd981 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5484 | fix(agent): budget rendered document pages (#5484) |
| 4362b0102569 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | retrieval | 5527 | fix(rerank): reject malformed NVIDIA NIM rankings (#5527) |
| 4b40f9c96dbd | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki | 5560 | fix(wiki): reject page creation after knowledge base deletion (#5560) |
| a1fa13cb22d4 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other |  | fix(website): adapt adopter cards and expose website links |
| eaed8597891b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5012 | chore(i18n): align zh-TW terminology with Taiwan usage (#5012) |
| d93888dcd94c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | datasource |  | fix(feishu): reject incomplete docx and bitable pagination |
| 20bee1c1c7f0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5041 | fix(automation): isolate asynchronous editor sessions (#5041) |
| f1d78e07b1a5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5044 | fix(knowledge): isolate manual editor document loads (#5044) |
| 93a902f1a4e4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5059 | fix(chat): isolate attachment uploads across session switches (#5059) |
| c25d50000c95 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5086 | fix(faq): preserve operational fields in web imports (#5086) |
| 9e418cb92ef2 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5310 | fix(frontend): use CSS variables for chat code block token colors in dark mode (#5310) |
| 0cceeb4f8c69 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5330 | fix(automation): preserve unchanged one-shot schedule instants (#5330) |
| 21f528568c65 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5343 | feat(citations): show the source knowledge base on the citation header (#5343) |
| f0d048610ea4 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5379 | fix(assistant): reject overlapping page edit anchors (#5379) |
| 36919de96ca8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend | 5380 | fix(assistant): preserve later text edits when undoing page fills (#5380) |
| b0528b1bedeb | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5397 | fix(cmdk): respect IME confirmation and native button Enter (#5397) |
| 6ddd46108f77 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5398 | fix(chat): consume search prefills on reused new-chat pages (#5398) |
| 7c6051c6d9a9 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | retrieval | 5400 | fix(cmdk): distinguish search failures from empty results (#5400) |
| 70817bce5528 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5408 | fix(preview): respect code fences when resolving Markdown images (#5408) |
| 882d26b3bcc8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5438 | fix(frontend): prevent textarea actions from overlapping editor content (#5438) |
| 3ff8f28edd9a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | BETTER_LOCAL | parsing | 5444 | fix(chunker): align preview estimates with the token budget (#5444) |
| b5e4b31ebe1c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5453 | fix(preview): preserve escaped pipes when repairing imported tables (#5453) |
| 6a0e2e0bd50b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | frontend | 5456 | fix(frontend): preserve whitespace in conversation Markdown exports (#5456) |
| 42ace9e1090f | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime | 5461 | fix(frontend): match agent rerank requirement to enabled tools (#5461) |
| 40db7fbff93a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend | 5517 | fix(frontend): paginate documents when the viewport is not filled (#5517) |
| fca90bba74b5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5566 | fix(notion): retry sync after nested block fetch failures (#5566) |
| 55f634e1b470 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | assistant-runtime | 5489 | fix(chat): count search-step files by document, not knowledge base (#5489) |
| 187b5f1abd22 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 5570 | fix(website): unify enterprise case cards and navigation (#5570) |
| 0df33ad3b60f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource |  | fix(notion): skip 404 nested blocks and preserve database record retry |
| 0d370dc9b967 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | models |  | fix(rerank): reject malformed DashScope rankings |
| a5f0fb381063 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend |  | fix(preview): resolve parenthesized and indented Markdown images |
| 496ff33dd5ec | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime |  | feat(mcp): revalidate saved tool directories when the server changes |
| d08d3e5a143e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other |  | docs(helm): fix dead CONTRIBUTING.md link |
| fb18d8021fed | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | datasource |  | perf(i18n,docs): split and lazy-load frontend locales and deduplicate Swagger codegen |
| 832b5fede868 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | evaluation |  | ci: close 6 production test gate blind spots and add Lite E2E smoke test |
| 405e75a568b8 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend |  | fix(i18n,docs): sync embed shared i18n, harden chunk failure recovery, and enforce LF on swagger specs |
| 6729e7bf384b | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other |  | fix(ci,hooks): watch swagger specs in app.yml, compile all sandbox test pkgs, and enforce client gofmt in hooks |
| 33138d353295 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other |  | fix(ci,smoke): prevent lite_smoke cleanup deadlock/race and close sibling CI gates |
| 2d839f469c65 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend |  | fix(i18n,docs): preserve native ko-KR/ru-RU bundles over embed seeds and guard concurrent language switches |
| 0831c185f24f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other |  | fix(knowledge): keep a reparse searchable until its worker replaces the content |
| fb2afd44a986 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other |  | fix(knowledge): guard reparse resource swap, quota delta, and live retrieval state |
| c0ad1d0ceaad | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other |  | fix(knowledge): support KB clone and document move progress without Redis in Lite mode |
| 04ca14dbac56 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki |  | fix(feishu,ui): skip deleted selected wiki nodes and surface stale selections |
| 88f3282223f6 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource |  | fix(feishu,ui): sweep attachments on deletion and harden deleted-resource UX |
| 3d743938614a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | wiki |  | fix(feishu,ui): preserve live nested drive shortcuts, guard ancestor reveal, and merge deleted titles |
| 5dec105bf8b0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other |  | fix(knowledge): prevent Lite reparse move from poisoning transfer phase and fix lint |
| be0f8457e31a | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | frontend |  | fix(frontend): render Mermaid in Markdown document preview |
| 84aeb5098754 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | frontend |  | fix(mcp): load scope options when returning to configuration |
| 0bc7ca29dde3 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(system): support cross-page server-side search in platform user management |
| 39f2ae1c7f3f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(system): harden search error/lock state transitions and fix Go lint lll violations |
| 60dbbc80b274 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(data-analysis): auto-detect Excel header rows, check result consistency, and surface analysis failures |
| 53ce747b5ca4 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 5690 | feat(website): add eight community partners to showcase (#5690) |
| c45922ce22e3 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | datasource |  | fix(feishu): resolve mentions in incoming messages |
| a6449dea85ea | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | feat(embed): allow deleting signed visitor sessions |
| 69417a238b2f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki |  | fix(wiki): persist finalize work before settling ingest batches |
| 8941b3a86ce6 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki |  | fix(datasource): isolate per-item ingest failures in streaming sync and classify validation rejections |
| da8227d9694f | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki |  | fix(datasource): preserve scheduled syncs across quiet failure rounds and recovery |
| 4374bf340f9f | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other | 5001 | feat(auth): promote bootstrap system admin at sign-up (fixes #5001) |
| 5d8bc9ff5bc1 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | datasource | 5717 | fix(gitlab): import newly selected paths across unchanged and moved commits (#5717) |
| c920471d236c | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | models |  | fix(frontend): correct API key labels in the model editor |
| 333734ee5215 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | other |  | docs: correct built-in vendor count from 29 to 30 |
| 9363f33dcb32 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime |  | fix(agent): bound split-turn compaction fallback |
| 0b9663d46057 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other |  | fix(knowledge): defer recovery when heartbeat lookup fails |
| a73c6648105b | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5818 | fix(agent): abort context compaction when the turn is canceled (#5818) |
| 795fc74f8172 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5823 | fix(query-understand): preserve escaped backslashes during JSON recovery (#5823) |
| 9a762d95a317 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5773 | fix(stream): clamp negative offsets in GetEvents and GetSteerEvents (#5773) |
| fea856ee77e7 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | assistant-runtime | 5664 | fix(agent): stop materializing knowledge files after cancellation (#5664) |
| f4859f7fbb63 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | parsing | 5590 | fix(docparser): bound PaddleOCR-VL Cloud submit upload with the configured timeout (#5590) |
| 62185f03c159 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | other | 5833 | fix(anydoc): update zip to 9.0.5 (#5833) |
| dedca86ca493 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other |  | fix: stream TOS files without unsupported seeking |
| cf5306da87d6 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other |  | test(file): keep TOS preview assertion within lint line limit |
| e3933af3b490 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 5821 | fix(telegram): report the Bot API error description on failed calls (#5821) |
| 173befbe7f6d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5808 | fix(cli): validate session list --since before authentication (#5808) |
| 2b964af2cde0 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | frontend | 5578 | fix(search): highlight keywords without rewriting markup (#5578) |
| 40013f001af5 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | DEFER | other | 5822 | fix(mcp-server): create knowledge bases with the web UI chunking defaults (#5822) |
| fc39b1ff21b2 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5369 | fix(kb): persist the default indexing strategy for FAQ knowledge bases (#5369) |
| f59bc1cc3a24 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ALREADY_PRESENT | parsing | 5371 | fix(service): make IsImageType case-insensitive like IsAudioType/IsVideoType (#5371) |
| 6087a8e1f69e | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | MERGE | other | 5734 | fix(knowledge): keep leading digits in generated questions (#5734) |
| 032c67f30d63 | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | ADAPT | other | 5751 | fix(client): reject trailing data in JSON responses (#5751) |
| 89cb4ba6e41d | v0.9.0..v0.9.1 | UNRESOLVED | REVIEWED | PARTIAL | wiki |  | fix(system): refine document progress UI, refresh flow, and backend filters |
| ec25f57e55de | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | retrieval | 5889 | chore(release): prepare v0.9.1 (#5889) |
| 71c32af92734 | v0.9.0..v0.9.1 | UNRESOLVED | PENDING | ADAPT | assistant-runtime |  | fix(chat): anchor mention file browser above input and align popup styles |
