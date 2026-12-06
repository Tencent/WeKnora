# Deployed result and remaining work

Production is deployed at **fefa6157039d22cc9e4eb0e5d3624c2ef07908eb**, with APP, Frontend, DocReader and MCP aligned to the frozen source and Schema **3061 clean**. The 13:55 UTC observation found all seven existing services running, no restarts/OOM, and all release-owned queue pauses removed. No new candidate was selected after publication.

The complete source matrix has **1152 formally merged reviews / 90 pending** at main 9193250. This batch adds four completed reviews on its branch, with the full validator passing **1156 / 86** and the original 1152 records unchanged. Do not report the branch count as merged before integration. The former 853-item unresolved queue remains zero. Provider-limited workers have no new delivered completion; their next scheduled continuation is 16:51:41 UTC.

| Capability | Actual evidence | Remaining boundary |
|---|---|---|
| Production release | Six migrations passed; four runtime image identities match frozen source; thirteen owned pauses resumed; seven existing services retained | Continue normal operational observation; retained rollback artifacts remain protected |
| Portal and API | Real local-QA browser renders IPD map/public-knowledge region; Portal reads 200, anonymous my-spaces 401, tenantless KB/system-info 409 | Local login does not certify OA employee identity or enterprise-public authorization |
| Real Codex MCP | Production listing returned 82 KB records; Hybrid search and original reading returned independently parsed non-error tool bodies, including eight original chunks | Broader concurrency, 8443, writes and all negative business cases remain distinct |
| Manual Wiki | Exact-source test API/browser/Codex checks passed; durable manual proof enables selected authorized pages while generated-source rules remain enforced | Existing test evidence is reused; a production manual write is not silently inferred |
| Original source location | Earlier controlled original-location coverage recovered from 0/1 to 1/1 | One controlled sample is not comprehensive citation accuracy |
| Real XLSX | Earlier 28/28 text values and 27/28 source row-range matches | PARTIAL; complex dates/merged/header cases and full upload-to-citation chain remain open |
| Real DOCX/PDF | Four actual candidate parser RPC responses had no parser errors; PDF blocks cover all 10/37 pages; DOCX visible text matched 116/118 and 12/12 nonempty paragraphs, and 4/4 populated table cells | DOCX has no source-location blocks; full upload/chunk/DB/web/MCP chain remains PARTIAL |
| Retrieval comparison | Same nine questions, 155 passages, models/parameters/identities; baseline f3b and candidate fefa return identical ranked contents, literal-hit@5 1.0 and first-literal MRR 0.9444 on both | Not a dfcc-vs-fefa answer benchmark; no answer/citation accuracy or speed improvement claim; owner review and Hybrid/Rerank answer A/B remain open |

The user explicitly deferred complete production OA login acceptance. The real SID redirect is passed; callback, account association, employee/profile fields and OA-authorized access remain **DEFERRED_NOT_PASSED**. There is no missing test callback or unanswered release approval.

Post-start physical calls at 13:55 UTC: 926 successful, five HTTP errors and eight unfinished records. Preserve unknown outcomes; do not manually replay them. The latest 15-minute synchronization window has five successes. Four earlier failed sync records remain visible: three exactly match a pre-release error on the same source; the fourth is a Feishu refresh-token failure containing provider code 10217 on a source that also had earlier failures, with a different error text. All four created/updated/deleted zero knowledge items. No credentials, source IDs, raw provider errors or business text are published, and no source authorization was changed.

The two unmatched DOCX paragraph strings are seven source characters each. Local inspection found their identifier/phrase and characters in source order in the rendered text, but exact normalized strings still differ; this is a diagnostic, not proof of complete fidelity. PDF cross-library line differences likewise remain unresolved. No original was downloaded again, no full KB copied and no production document reindexed for this follow-up.

New independent development queue from the four source reviews:

- Citation preview: recover transient failures with scoped in-flight sharing, bounded retry/click behavior, and invalidate pending hover/load when opening the drawer. Keep current embed authority and original-source anchors.
- Processing timeline: bind responses to document/attempt generation, reject stale A-B-A and unmount callbacks, and reset the overlap gate on navigation. Preserve local worker-lease liveness and personal Feishu retry restrictions.
- Postprocess timing: show child-inclusive elapsed time while retaining evidence-based clock advancement.

The initial citation and timeline capabilities are already present. Admin-created one-time credentials have an equivalent better local HTTP-status projection and preserve the reveal/acknowledgment flow. The separate later repair commits are referenced as evidence; they are not automatically added to the review count.

Evidence: [batch source review](closeout-coordinator-ui-batch/README.md), [complete validator](closeout-coordinator-ui-batch/validation.json), [development queue](closeout-coordinator-ui-batch/development-queue.json), [production summary](evidence/production-fefa6157-current-health-summary.json), [DOCX diagnostic](evidence/closeout-docx-text-gap-diagnostic.json), [source error indicators](evidence/production-source-error-technical-indicators.json), and [OA disposition](evidence/production-fefa6157-oa-deferred.json).

Batch original-file export is PARTIAL under enterprise document ACL: the bounded ZIP implementation is present, but the current service intentionally rejects the ordinary file-read path when document ACL is enabled. Adapt an exact scoped authorization receipt independently; never bypass the denial. No production batch export was attempted.
