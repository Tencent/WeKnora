# Frozen e4c controlled BM25 component comparison

Executed actual PostgreSQL/ParadeDB query and canonical hydration against baseline `dfcc585b` and candidate `e4c5111b`, using the same155 authorized fixed passages,9 source-derived generated questions and candidate-compiled fixed scorer. This is not the complete EvaluationService, original ingestion or the real300 business acceptance.

| Metric | Baseline | Candidate | Delta |
|---|---:|---:|---:|
| map20 | 0.834685 | 0.834685 | 0.000000 |
| mrr20 | 0.944444 | 0.944444 | 0.000000 |
| ndcg10 | 0.877382 | 0.877382 | 0.000000 |
| recall10 | 0.914815 | 0.914815 | 0.000000 |
| recall20 | 0.955556 | 0.955556 | 0.000000 |
| recall3 | 0.796296 | 0.796296 | 0.000000 |

All9 ordered source-ID rankings are identical. This sample found no text-BM25 regression and demonstrates no improvement. Both sources made0 HTTP/model requests. No enterprise cost reduction is inferred.

| Frozen question order | First relevant rank (both) | Recall3 (both) | Recall20 (both) |
|---|---:|---:|---:|
| Q01 | 1 | 1.000000 | 1.000000 |
| Q02 | 1 | 0.400000 | 0.600000 |
| Q03 | 1 | 0.600000 | 1.000000 |
| Q04 | 2 | 1.000000 | 1.000000 |
| Q05 | 1 | 1.000000 | 1.000000 |
| Q06 | 1 | 1.000000 | 1.000000 |
| Q07 | 1 | 1.000000 | 1.000000 |
| Q08 | 1 | 1.000000 | 1.000000 |
| Q09 | 1 | 0.166667 | 1.000000 |

First native attempt FAIL: composite dataset IDs exceeded native36-character chunk IDs. The original frozen corpus remains untouched. For both sources, the same bijection restores original chunk UUIDs; no text, title, question, document version or distractor is changed. Both complete runs and scorer PASS with no skipped root; cleanup leaves0 test schemas or other sessions. Earlier resource BLOCKED receipts remain retained; no run is repeated after a successful result.

The existing isolated database was positively identified by its ownership comment, empty/exclusive checks and provider-free runtime. Existing server pg_search0.22.2 was enabled only there. No new DB/container, production write, MySQL operation, model-provider request or original index rebuild. Raw outputs and mapping remain private in the existing test container; public Q01-Q09 are fixed-order aliases. Authority/version/first-chunk checks on7 documents passed after execution; these checks do not assert a new transactional snapshot of all155 chunks.

Limits: all text chunks with no parents; shared SQL-NULL ingestion adapter; no original file parser, permission/no-answer/RAG/Wiki/vector/Rerank or answer/citation evaluation; generated gold needs review; sequential warm-cache timings do not establish performance improvement. Real original Office acceptance, full300, full business acceptance, production release and enterprise cost A/B remain NOT_RUN.

Exact public numeric receipts: [e4c-controlled-bm25-component-ab.json](evidence/e4c-controlled-bm25-component-ab.json). Source and input/result SHA256 are retained there; private document/query/source identifiers are not published.
