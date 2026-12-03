# Accepted Feishu/model batch and frozen release source

Frozen main: `358fd1ccd5a46092708b9b8e55bc0b29f1744626`. This batch includes
merged #402/#403 verified Rerank/search execution, #405 canonical Feishu origin
decoding and #406 partial model identity retention. [#407](https://github.com/suoak/WeKnora/pull/407)
archives the earlier source/evidence checkpoint. No feature is declared deployed.

## Exact accepted code and native evidence

| Delivery | Final head | Merge | Final-head checks | Actual regression evidence |
|---|---|---|---|---|
| #405 Feishu origin token | c06e1c18310caf6cffcbeb851b9bbf7647e766c4 | 463a4f9631b68d653d46ce3901cf3924a99a1ca3 | 11 SUCCESS / 3 SKIPPED | Three actual baseline subcase FAILs; native Core/Wiki/Drive 241 passed roots x3 race (723 root passes). Two optional live-provider roots SKIPPED. |
| #406 omitted model source/type | bc7f0e679c676c23da45f7e144c55fa2cfb7c166 | 358fd1ccd5a46092708b9b8e55bc0b29f1744626 | 10 SUCCESS / 3 SKIPPED | Five actual baseline identity-loss cases FAIL, explicit-update positive PASS; six identity cases and seven existing credential/redaction roots yield 8 roots x3 race (24 root passes). |

The #406 enterprise PostgreSQL policy/migration workflow step completes SUCCESS;
that existing step emits package results rather than per-test JSON, so individual
PostgreSQL pass counts are not invented. Its first fixture constructor compile
FAIL remains archived and does not count as behavior reproduction. Final tested
source paths and artifact hashes are independently verified.

Acceptance receipts: `evidence/pr-405-acceptance.json`, `pr-406-acceptance.json`
and `pr-407-acceptance.json`. Native before/after:
`evidence/feishu-origin-token-native-before-after.json` and
`evidence/model-partial-identity-native-before-after.json`.

These fixtures demonstrate code behavior, not real Feishu/OAuth synchronization,
administrator usage, enterprise question quality or provider account savings.
Those remain NOT_RUN. No production record was repaired during development.

## Source review remains separate from feature completion

Complete 1,242-commit inventory regenerated at 358fd1cc. Four changed existing
reviews were actually revalidated: nested Feishu table content, #4565/#5027 final
shortcut chain and #5301 model identity. #5301 changes MERGE to ALREADY_PRESENT
after acceptance. The overall shortcut chain stays ADAPT: bounded personal
discovery is retained; legacy wikiOps eager descendant expansion and missing-origin
acknowledgement are not silently substituted.

Totals remain **125 REVIEWED, 0 STALE, 1117 PENDING**. Original 853 queue:
**122 reviewed / 731 remaining**. These four revalidations add zero new reviewed
commits. The remaining source queue and independent P0/P1 work do not prevent
release of an otherwise qualified stable batch.

## Release material and delivery boundaries

Cloud run [47072787932](https://github.com/suoak/WeKnora/actions/runs/47072787932)
builds exactly 358fd1cc. All three artifacts were downloaded and checked against
their complete manifests. Actual native binary VCS revision, unmodified source,
CommitID, Go/AnyDoc build flags and native inputs match Git. Frontend archive
embeds the same source revision. See
`evidence/release-358fd1cc-artifact-verification.json`.

This is common APP/Worker native binary, frontend and regression material. It is
not a complete matching DocReader/MCP container deployment bundle. The new
[#408](https://github.com/suoak/WeKnora/pull/408) shared-KB chat-model owner
candidate is excluded. Uniform test deployment still needs the corresponding
complete component bundle and resource admission. No test-host build, service
switch, database/container, reparse/reindex or production release is performed.

| Item | Source | Cloud CI / material | Test deployment | Business acceptance | Production |
|---|---|---|---|---|---|
| #402/#403 evaluation execution correctness | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| #405 Feishu wire compatibility | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| #406 partial model identity | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| 358fd1cc native/frontend material | FROZEN | DOWNLOADED_CONTENT_VERIFIED | NOT_RUN | NOT_RUN | NOT_RUN |
| #408 shared chat-model ownership | PR_OPEN | LOCAL_SCOPE_RACE_VET_BUILD_PASS_CLOUD_PENDING | NOT_RUN | NOT_RUN | NOT_RUN |

The server's current recovery/resource state and production revision were not
re-probed. The previous read-only observation is historical, not proof of current
readiness. Existing server restrictions remain; MySQL, business data, backups,
volumes and valid rollback images are untouched. Independent Harness is waived.

## Targeted historical model-quality checklist

#406 prevents future omitted-identity corruption; it does not measure or repair
existing rows. Before claiming historical recovery, use an authorized administrator
and a read-only catalog check, excluding credentials/parameter payloads:

```sql
SELECT id, tenant_id, type, source, updated_at
FROM models
WHERE COALESCE(type, '') = '' OR COALESCE(source, '') = ''
ORDER BY tenant_id, id;
```

This check is **NOT_RUN**. Reconcile suspect IDs and their KB references with
trusted configuration/audit history. Do not guess remote/local source from a URL,
infer model type from its name, rewrite embedding identity, or reconstruct the
full vector index. Any repair needs the existing model policy/credential boundary
and targeted verification; confidential results must not enter the public source
repository. Provider cost effects, actual enterprise 300-question A/B and live
web/Codex/Go Personal MCP acceptance remain NOT_RUN.
