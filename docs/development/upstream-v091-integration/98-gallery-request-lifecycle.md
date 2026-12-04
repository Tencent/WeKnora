# Gallery request lifecycle: upstream #4588 adaptation

Baseline: `7609093811a6387a64592f122dcf787e850c3fc3`.
Upstream: `3fc6f5743b483c8a1c6ea4fc183245978c3aa424` (#4588).

The local gallery uses manual pagination. Initial upstream tests included five
infinite-scroll tests that do not apply; their missing-method failures are not
product defect evidence. The adapted nine-test suite uses the actual component
script with deferred list/configuration/image responses. On the unchanged local
component: seven assertion failures and two passing controls. With the candidate:
all nine pass; the seven existing protected-image proxy tests also pass.

Each new listing aborts previous pending image requests. Library changes invalidate
list results before awaiting configuration, revoke prior scoped Blob URLs, and
clear a pending search timer. Unmount invalidates both configuration and listing,
aborts image requests, and prevents subsequent requests. Responses are checked
before reading their body and after body completion. An old Promise cannot remove
the replacement request for the same raw URL when it settles late. Cached images
within the same library remain reusable; ordinary HTTP image URLs keep their
existing behavior.

Existing file-proxy routing/headers, manual pagination and backend fail-closed
document authorization are retained. No backend, migrations, model calls,
production data, source permissions or server services change.

| Delivery | Status |
|---|---|
| Source and deterministic component/proxy tests | MERGED #422; local16 PASS |
| Cloud exact-head CI and baseline replay | PASS exact-head; cloud baseline7 assertion failures/2controls, candidate16PASS; proof in99 |
| Browser against deployed gallery / authorized image backend | NOT_RUN |
| Test deployment / real business acceptance / production | NOT_RUN |

Cloud workflow preserves the same nine-test baseline and final component logs.
The initial imported-suite mismatch log is kept separately in private development
evidence. These mock-response component regressions are not real image retrieval
or business authorization acceptance. Source-filter, source-page ordering and OCR
editing are separate adaptations; this fix does not claim them implemented.
