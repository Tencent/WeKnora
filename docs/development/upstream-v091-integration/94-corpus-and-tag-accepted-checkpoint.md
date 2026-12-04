# Accepted corpus-report checkpoint

Frozen accepted main: `89063f84e996d1b2bdfe62a32913d7175d32645b`.

| Work | Source | CI | Test deployment | Real business | Production |
| --- | --- | --- | --- | --- | --- |
| #415 retained corpus fingerprint guard | MERGED `b341ae400107051f4fbbbe029059f2a9cc033e68` | 8 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #416 preceding source/material acceptance records | MERGED `89063f84e996d1b2bdfe62a32913d7175d32645b` | 5 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #417 per-library auto-tag confidence | Separate implementation candidate | IN_PROGRESS; first frontend fixture failures retained and corrected | NOT_RUN | NOT_RUN | NOT_RUN |

Exact heads and checks: `evidence/pr-415-acceptance.json` and `evidence/pr-416-acceptance.json`. Corpus report before/after: `evidence/evaluation-corpus-report-local.json`. It compares actual retained index -1 input hashes, not generated corpus knowledge IDs. Snapshot, permission-epoch fences, bounded reads and per-question standards remain enforced. No provider or server operation occurs during report export testing.

Full source inventory was regenerated against this frozen main, retaining all 1,242 non-merge commits and four complete source intervals. The changed evaluation report chain was actually re-read against `evaluationCorpusIdentity`, snapshot validation, tests and accepted #415. **128 reviewed, zero stale; 728 of the original 853 remain pending.** No new semantic count is claimed for revalidation. Remaining 1,114 full-inventory entries include already inherited commits that still need semantic review; ancestry is not a substitute for that work.

The per-library tag candidate reuses existing classification, model choice, source authorization and append-only relation writes; it does not establish complete historical batch tagging or OCR authorization. See its separate [#417](https://github.com/suoak/WeKnora/pull/417) and document 93 on that branch.

The last verified native material is pinned to `6395d5d88dfcabfc73d13ccf15cfd6865a10570c`: actual APP/Worker binary, frontend and regression executables were verified, but this is not a complete DocReader/MCP container bundle and excludes #415/#417. No artifact was deployed. The sanitized single low-cost server sample in `evidence/test-host-readonly-20261203-1853.json` does not establish recovery completion or sustained admission. No further server work is authorized by this checkpoint.

Outstanding release conditions: complete service provenance, targeted retrieval A/B including #394 dedup/prompt cost, parser fidelity, permission/security regressions, admitted test deployment, real webpage/Codex/Go Personal MCP acceptance, then production rollout under the established flow. Independent Harness remains waived. No real business or model-cost improvement is claimed from repository fixtures or CI.
