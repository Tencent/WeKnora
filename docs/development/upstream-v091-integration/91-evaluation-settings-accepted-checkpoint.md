# Accepted evaluation/settings batch and pinned materials

Frozen functional source: `6395d5d88dfcabfc73d13ccf15cfd6865a10570c`.
All states below distinguish source, cloud checks, deployment and actual business
acceptance. No production release or live fleet-version inspection was performed.

## Accepted changes

| Item | Local PR / merge | Final-head CI | Targeted verification | Test deployment / business / production |
|---|---|---|---|---|
| Shared-KB chat owner | #408 / `09d812f3` | 16 SUCCESS / 3 SKIPPED | 28 groups x3 native race =84 PASS, mandatory PostgreSQL/SQLite | NOT_RUN / NOT_RUN / NOT_RUN |
| Citation metadata | #411 / `68db00df` | 16 SUCCESS / 3 SKIPPED | Two actual baseline failures; 13 groups x3 race =39 PASS | NOT_RUN / NOT_RUN / NOT_RUN |
| Retained A/B report export | #412 / `8400a696` | 13 SUCCESS / 3 SKIPPED | 29 local frontend tests, TypeScript/build PASS; complete applicable cloud checks | NOT_RUN / NOT_RUN / NOT_RUN |
| Partial KB configuration | #413 / `6395d5d8` | 10 SUCCESS / 3 SKIPPED | Five baseline failing subcases, three positive controls; 13 native groups x3 race =39 PASS | NOT_RUN / NOT_RUN / NOT_RUN |

Evidence: [#412 acceptance](evidence/pr-412-acceptance.json),
[#413 acceptance](evidence/pr-413-acceptance.json),
[native configuration before/after](evidence/kb-partial-config-native-before-after.json),
[#414 source/material checkpoint](evidence/pr-414-acceptance.json).
The first #413 lint run failed on a 121-character line; the wrapping-only fix
and final passing result are retained separately, without hiding the first FAIL.
Skipped conditional checks are not counted as executed passes.

The report uses existing persistent task/item APIs. It retains configuration,
observed recall/ranking/citation/answer bodies and latency, with complete-page,
snapshot, standard-input, permission/ABA and 16 MiB UTF-8 bounds. It calls no
models and replays no tasks. A further corpus-receipt input check is being handled
in [#415](https://github.com/suoak/WeKnora/pull/415): identical 31 local tests show
29 PASS /2 actual FAIL before and 31 PASS after; this followup is **not included**
in this frozen material. Its final-head CI remains pending until observed.

The configuration fix preserves omitted ASR, parser rules, parent/child, graph
and question settings, while retaining strict invalid-VLM rejection, explicit
legacy disable, omitted credentials and the existing admin-share/storage/model
boundaries. It changes no schema and schedules no reparse or rebuild.

## Complete source inventory at this pin

Full regeneration: 1242 upstream non-merge commits; 387 ancestry, two patch-id
matches and the original 853 unresolved queue. There are **128 REVIEWED / 0 STALE /
1114 PENDING**; of the original queue, 125 are reviewed and **728 remain**.

Four old reviews were revalidated against actual #413 hunks and native evidence,
adding zero to the count:

- #3063: initialization secret fallback and native DTO precedence remain; the
  lower initialization create/reuse/secret-fill helpers are unchanged.
- #3336: model owner stamping/reuse remains, with native owner/tenant regressions.
- #4718: independent question model remains ADAPT and unimplemented; the partial
  update prerequisite does not expose a partially wired model field.
- #5223: its adapted configuration merge is accepted in #413, with stricter local
  VLM handling and native permission/credential regressions.

The existing evaluation review also now tracks the previously omitted frontend
API, Vue controller and report utility/test blobs. This improves future stale
detection and adds no reviewed upstream commits. Source comparison and tests do
not imply live business acceptance or a complete evaluation feature set.

## Downloaded, verified material

[Run 47093166411](https://github.com/suoak/WeKnora/actions/runs/47093166411)
succeeded. All three downloaded artifacts have verified source SHA and SHA256
manifests. Actual ELF metadata confirms Go 1.26.7, AnyDoc linkage,
`vcs.modified=false`, full `CommitID` and source revision `6395d5d8...`; native
source inputs match Git and the frontend embeds `6395d5d`.
See [verification receipt](evidence/release-6395d5d8-artifact-verification.json).

This is the common APP/Worker binary, frontend archive and matching regression
executables. Complete DocReader/MCP container packaging and unified deployment
are **NOT_RUN**. Material verification is not an application, permission or
business-quality acceptance. This batch performed no runtime image, database,
volume or service changes on the test server.

## Bounded server observation and remaining work

One unprivileged read at 2026-12-03 18:53 Shanghai found 16 CPUs, load 1.36,
I/O wait 0.08%, about 20.7 GiB available memory and MySQL active with 3306 listening.
A copy process with recovery/backup references was observed; its state/purpose
and recovery completion were not established. This short sample does not prove
sustained stability or grant deployment admission. See
[sanitized observation](evidence/test-host-readonly-20261203-1853.json).
There were no Docker/SQL commands, builds, service switches, data/backup/volume
changes or cleanup. No actor or cause is inferred from a process reference.

The 300 repository-derived questions remain an initial dataset. The private
13-case source-derived pilot v2 retains original questions/answers and adds
snapshot hashes/chunk IDs; owner review, current authorization revalidation,
application import and actual A/B are NOT_RUN. Raw corporate material remains
outside this public repository; no paid provider call was made in this batch.

Remaining development includes Wiki document lifecycle/delegation and manual
maintenance, evaluation Wiki/MCP/no-answer/permission modes, corpus visibility
isolation verification, complete call/token/financial budgets and the remaining
P1 capabilities/source queue. Citation/answer accuracy, actual model-cost changes,
web/Codex/Go MCP business acceptance and production are NOT_RUN. Stable fixes can
be released in batches after their applicable acceptance; neither all 728 source
reviews nor the complete 300-case evaluation is a universal release gate.
Independent Harness client acceptance remains waived.
