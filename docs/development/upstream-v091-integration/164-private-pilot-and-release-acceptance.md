# First bounded business retrieval pilot

The existing test environment runs uniform `f3b569df78596d84eaf4cf1c9988528a4c099e0a`. A separate private BM25 run imported9 source-derived questions and all155 passage records from seven authorized frozen indexed-document projections, including all duplicate distractors. Dataset version `619126e18057e728dc7defbd4413b5b00f3be83aafd8e240a09038a1eed10f1e` matches the existing frozen material. Current authorization/version metadata was rechecked before use. No whole production KB, original-file copy, bulk reparse, reindex, new model or extra environment was used.

Actual API import200/start202 and PostgreSQL-backed execution succeeded9/9, with one corpus and nine question receipts completed. The webpage shows the persisted succeeded9/9 history row. [Execution](evidence/f3b569df-private-nine-execution.json), [web history](evidence/f3b569df-private-pilot-web-history.json). Full per-question inputs, recalls and outcomes stay encrypted outside Git; the linked receipts expose counts, timings and scope only.

The observed single-version BM25 ranking has a standard-text match in Top5 for9/9 questions; eight first matches rank1 and one ranks2, giving0.9444 mean reciprocal first-match rank. Median question pipeline latency is192ms, maximum712ms. [Per-case sanitized analysis](evidence/f3b569df-private-nine-ranking-analysis.json). This is the existing bidirectional-substring metric against complete frozen standard passage texts. It is not source-ID accuracy, answer correctness, citation correctness or evidence of improvement over a previous version. The questions remain source-derived/needs-review, not actual user-query logs or a reviewed300-question business benchmark.

Answer generation was disabled. Physical model billing and cost change are NOT_RUN; a requested BM25-only pipeline is not a measured billing audit. Same-corpus baseline/candidate A/B, original business Office-file fidelity, Wiki/MCP evaluation modes and complete300 business evaluation remain NOT_RUN. No production publication or business permission mutation is claimed.

## Live isolation and client boundaries

The actual completed private corpus's known document ID, chunk-list route and known chunk ID return404 for both ordinary authenticated Admin and the dedicated authenticated Viewer. [Private read boundary](evidence/f3b569df-private-pilot-read-boundary.json). The Viewer has /me200 and active Viewer membership; evaluation datasets/runs/detail return403. On the retained public evaluation KB, raw HybridSearch GET returns404 for both roles; an authenticated Personal MCP get_knowledge_base request returns HTTP403. [Raw route](evidence/f3b569df-raw-hybrid-route-denial.json), [MCP known-KB denial](evidence/f3b569df-mcp-evaluation-kb-denial.json). These scoped checks do not establish every search, download, MCP or cross-space negative path.

Previously recorded real Codex CLI list_knowledge_bases,14-tool Personal MCP handshake, browser evaluation reads, DocReader row-aware/auto/legacy fixture and clean3061 schema remain their documented scopes. No MySQL operation, extra Docker environment or server build was performed.

## Separate unresolved public-corpus failure

The complete240-passage public three-question run still retains an unknown indexing invocation and has not been replayed. Four corpus records include HTML code examples rejected by ordinary passage validation; the private155-record corpus contains none of those patterns. Private-run success does not erase the public failure or establish a complete MVP pass.

#509 provides exact-scope syntax validation with unchanged ordinary-path and renderer safety. Its identical frozen126c18b3 contract fails for the specific code-origin admission reason in SQLite/PostgreSQL; candidate actual SQL/race contracts pass both dialects x3 with zero skips. [Verified artifact](evidence/pr-509-code-evidence-runtime.json). Final full CI, merge, candidate deployment and a newly identified live code-corpus run must be tracked separately. The old unknown invocation remains retained, not automatically resumed or cleared.
