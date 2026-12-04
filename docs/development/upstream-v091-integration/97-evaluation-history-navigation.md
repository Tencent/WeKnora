# Durable evaluation history navigation

Base: `5bbf958e4a5f56c82c8ceae02da054b56e9cdcd2`; branch `feat/upstream-v091-evaluation-history-pages`. The existing center stores history but exposes only the latest 100 runs. Reuse its Run store, service and API for older history and cross-page A/B. This is enterprise MVP completion, not a new engine or source-review count.

## Contract and compatibility

- `GET /evaluation/runs` keeps its existing data and 100-row limit. Optional `before=<run UUID>` selects an older page; `next_cursor` indicates more records.
- The anchor must exist in the current tenant. Its stored immutable `(created_at,id)` defines descending keyset order. Client timestamps are not trusted; the tenant/time/ID predicate is explicitly grouped, and at most 101 rows are read. Equal timestamps use a unique ID tie-breaker; newer arrivals cannot shift older pages. Foreign and absent anchors produce the same not-found response.
- The legacy Go center interface stays unchanged. Optional history capability adds paging; legacy implementations retain first-page behavior and reject unsupported cursor requests rather than repeating the first page.
- The UI holds one 100-row page and at most two selected A/B snapshots. Older/newer navigation, current-page refresh and return to newest after a confirmed task reuse existing APIs. Cross-page comparison/export still verifies actual retained inputs and snapshots.
- Scope epochs, request versions, permission and unmount guards remain enforced. Failed navigation retains the usable page; scope/permission changes clear pinned comparisons.

Existing List expired-owner recovery and transaction/admission logic are reused. History does not start/resume evaluations, invoke models, delete records, reindex or replay unknown results. No migration or separate task framework is introduced.

## Actual validation

| Stage | Candidate status |
| --- | --- |
| Source/API/UI | MERGED #421; `7609093811a6387a64592f122dcf787e850c3fc3`; final-head CI23 SUCCESS/3 SKIP |
| Real local SQLite/race | PASS: tied timestamps, newer arrival, foreign/missing anchors, legacy limit, zero invocation receipts |
| Native local HTTP/race | PASS current and legacy contracts; cloud both3 race PASS |
| Actual Vue controller/report/comparison | 36 PASS, zero skips |
| Local source type check | PASS |
| Local frontend build | First FAIL (`[less] timed-out` in unchanged BrowserConnectionSettings.vue), identical serial retry PASS; no timeout/assertion weakening, exact cause unproven |
| Separate optional local service vet | NOT_RUN to completion: interrupted during overlapping native compilation; mandatory cloud App vet required |
| PostgreSQL/ParadeDB and applicable CI | PASS: required isolated PostgreSQL/SQLite contracts, App vet and applicable exact-head CI; full proof in99 |
| Live webpage, real business history/A/B/model cost | NOT_RUN |
| Test deployment / production | NOT_RUN |

The first controller run had 29/30 PASS because its comparison fixture always returned null. It now injects the actual production comparison helper; the unchanged assertion and final 36 tests pass. Retain that failure separately from product behavior; no baseline product failure is claimed for this new feature.

Cloud checks require SQLite/PostgreSQL paging and current/legacy HTTP contracts to pass three race repetitions, preserve JSONL/source artifacts, and retain existing evaluator/replay/search/migration/router coverage. No local PostgreSQL or test-server container was started. No real provider or production data was used.

Verified `57054ead` materials predate this candidate. A release including paging requires its corresponding unified source build and admitted deployment. Unsupported evaluation modes, real-business acceptance, hard fee budgets, Wiki/P1 work and the private dataset pilot remain incomplete.
