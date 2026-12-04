# Independent question model accepted; final parser-chain review

Frozen functional main: `5e809bc2b50b38ac8df00945501fbb6b52e62099`.
It includes #426/#427 and excludes unmerged #428/#429 candidates.

| Delivery | Source | Cloud CI | Test deployment | Business acceptance / cost A/B | Production |
|---|---|---|---|---|---|
| Independent question model #426 | MERGED | 24 SUCCESS /3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| Runtime evaluation identity #427 | MERGED | 14 SUCCESS /3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| Exact JSON values/deep wrappers #428 | PR_OPEN | Final CI pending | NOT_RUN | NOT_RUN | NOT_RUN |
| CSV permanent failures/durable state #429 | PR_OPEN | Initial7groupsx3racePASS; final expanded guards/CI pending | NOT_RUN | NOT_RUN | NOT_RUN |

#426 final head `899444e3a679a2b9aa887fd5fedf2fcb10c039fc` and actual native
merge-source `5fa60aafa3d8399a01d121db683db675c04ee6d1` have identical blobs
for all 35 changed paths; the accepted merge matches too. Twenty backend root
groups x3 race pass, with required isolated PostgreSQL/SQLite, old-client omission,
shared-administrator scope, arbitrary upload-pin rejection, all three generation
paths and legacy JSON. The unchanged owner-storage contract fails on `04e75eb4`
and passes on the candidate. Initial lll failure and its format-only correction
are retained. Full unfiltered OpenAPI generation still fails on pre-existing
undefined `handler.DataResponse` annotations; targeted generation transfers only
the two model properties and verifies all other definitions/routes unchanged.

The selector defaults to inherited enterprise SummaryModelID. Changing a binding
does not enqueue historical regeneration or indexing. Existing question usage
governance is retained; this does not introduce a universal question physical-call
recovery ledger or hard fee budget. A different business model needs real question,
retrieval and cost A/B before deployment. Source and CI acceptance are separate.

Eleven existing reviews were actually revalidated against this complete delta:
evaluation cleanup/receipts, initialization extra-secret/model-owner guards,
auto-tag reference protection, child source mapping, explicit-zero Wiki defaults,
full-input approximate budgets, the still-open OCR auto-tag gap, independent
question-model adaptation, presence-aware settings and uppercase image detection.
This adds zero audit completions. #4718/#5223 are now ALREADY_PRESENT; the existing
OCR authorization adaptation remains ADAPT. Existing parser/Office/source paths
and physical-call/settlement mechanisms remain in place.

Five new source reviews retain each original commit and its final chain:

| Upstream | Commit | Frozen-source decision and evidence |
|---|---|---|
| #4436 | `e2a58ea3cbfa28f24b828ebc1a721a12fbcf41a1` | MERGE: current JSON float64/HTML escaping loses technical value spelling; final candidate #428, not merged here |
| #4933 | `67a19c685a86ab45459623c20f3ec7b7da2bfe54` | MERGE: final iterative deep-wrapper traversal, following #4436 and earlier invalid-JSON admission |
| #4435 | `da3317039bdb3a3063d675b747245c8036d187cc` | ALREADY_PRESENT: maximum-width ragged rows, BOM, backslashes/pipes and quoted line breaks |
| #4702 | `657a3ffc88c774ce8b4da0e7842826f5f04e08da` | ALREADY_PRESENT: exact escaped/framing/padding preflight and overflow-safe budget |
| #4485 | `b595e874eabacf0685bbcbfa86fb7f3e5e1d9d29` | PARTIAL: bounded two-pass cancellation-aware CSV converter exists, but permanent-error and durable failure-state processing are incomplete |

The CSV chain is #4435 → #4702 → #4485. Final parser and row/cell test files differ only
in the local converter's intentional standalone 64 MiB constant. Its callers are
not equivalent: current knowledge conversion retains generic error/retry handling;
temporary documents retry before classifying permanent CSV expansion and ignore
`MarkFailed` failure. Upstream's split service-file layout must not be copied over
the customized current file. Adapt the typed error and persistence behavior using
existing task, trace, source and settlement protection in a later focused fix.
No migration or production repair is dispatched by this audit.

#427 additionally revalidates the existing evaluation cleanup/receipt review:
only persisted model name/source are added to its existing hash and resume guard.
Ten actual baseline leaf failures and a metadata positive control become
24groups x3race=72rootPASS0skip, plus native store regressions. Initial evidence
checker failure is retained. Historical hashes are not silently upgraded, results
are retained and no model call is replayed. Externally mutable provider catalogs
remain outside this bounded hash fix. See [104](104-evaluation-model-identity.md).

For JSON the same four local native contracts actually fail before and pass
x3 race afterward. The complete final local converter run has 528 root passes,
zero failures and three malformed-PDF fallback skips. Two earlier complete runs
failed because image fixtures leaked a lazy loopback whitelist across repetitions;
all six fixture sites now restore the cache as well as ENV. Production SSRF code
and all denial assertions are unchanged. Cloud acceptance, parser deployment and
real business effect remain separate; see #428 and [105](105-json-exact-technical-data.md).

The full inventory was regenerated at this frozen pin: 1,242 non-merge commits,
137 REVIEWED, zero STALE and 1,105 PENDING. The original 853 unresolved queue has
134 reviewed and 719 remaining. Only five new entries are registered. Eleven
question-model revalidations and one later evaluation revalidation add none.
Do not treat this small batch as the requested
50–100-review milestone.
The remaining broad audit, Wiki management, evaluation additional modes/financial
budgets, P1 work, complete service bundle and live acceptance remain outstanding.
Harness stays waived; no test-server/provider operation was performed.

Cloud-only pinned material run47165876285 was dispatched for this accepted
source. Build/download/independent payload verification are PENDING; existing
verified04e75eb4 material remains retained. This is common APP/Worker-native,
frontend and regression material, not complete DocReader/MCP container packaging.
