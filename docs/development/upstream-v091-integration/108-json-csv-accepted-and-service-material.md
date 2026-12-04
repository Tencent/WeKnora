# JSON/CSV accepted source and independently pinned service material

Frozen functional source: `79daa1dbf439205008b51e5af159c70cd30dfd69`.
Later main `f7db08bcce8f9bb5161b66f7d3f6263e11a8eaf4` adds #430 documentation
only; it does not change the functional source below.

| Delivery | Source | Cloud validation | Test deployment | Real business / cost A/B | Production |
|---|---|---|---|---|---|
| #428 JSON exact values / deep wrappers | MERGED4d3461fe |11 SUCCESS/3 SKIP; same4 baseline FAIL -> native176groupsx3race528PASS/3 known fallback SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #429 CSV permanent failure / durable state | MERGED79daa1db |15 SUCCESS/3 SKIP; six required actual baseline failures + positive control -> native21groupsx3race63PASS0skip, actual PostgreSQL/SQLite | NOT_RUN | NOT_RUN | NOT_RUN |
| #430 source/evidence checkpoint | MERGEDf7db08bc |5 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| Frozen5e809bc2 native/Worker/frontend/regression material | WORKFLOW47165876285 SUCCESS | All3 downloaded, payload checksums / actual ELF VCS / native inputs / frontend revision and feature markers independently PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| Frozen5e809bc2 APP/Worker common image + Frontend + DocReader | Image workflows47167136076 and47167144524 SUCCESS | All3 downloaded; independent archive/config/every layer/runtime payload PASS; DocReader65PASS2SKIP | NOT_RUN | NOT_RUN | NOT_RUN |

Exact native source and accepted-file identities, initial failed runs, checksums
and final-head receipts are retained for both changes. JSON's initial Windows
link failure is not behavior evidence. The initial full parser fixture failures
and incomplete first cache cleanup remain recorded; all six image-fixture sites
now restore the lazy whitelist after ENV. Production SSRF logic and denial
assertions remain unchanged. Known malformed-PDF skips remain SKIP.

CSV reuses the existing typed failure policy, source/cancel/delete fences, retry
adapter and durable storage. Native tests use real repositories for knowledge
metadata and attachment terminal state, preserve existing overrides and reject
foreign-tenant reads. Terminal database-write failures cannot be acknowledged as
success. Three named Office entry guards, additional Office cases and all six
attachment fork-scope tests are required and pass. No parser/task framework,
provider request, migration, bulk reparse or vector rebuild is introduced.

Five already-reviewed CSV/JSON chains are revalidated against the final source;
#4436/#4933 and the remaining #4485 behavior now become ALREADY_PRESENT. CSV
row/cell/preflight/cancellation code itself is unchanged. No new review completion
is claimed. The complete inventory was regenerated at this frozen source:
137 REVIEWED/0 STALE/1105 PENDING, with719 of the original853 queue remaining.
This is still below the requested50–100 new-review milestone.

Source tracing also confirms the existing governor is already wired below the
factories: durable `EvalDataset` uses required admission; chat/VLM/embedding
wrappers and every physical Rerank batch call `AcquireNamedN`. Rerank binds the
actual model ID/name and configured cap. Missing/unverified capacity fails closed
for required center work; ordinary policies retain their current behavior. A
duplicate governor is unnecessary. These are per-model capacity contracts, not
completed cross-model monetary/token budgets or measured provider-cost savings.

The image jobs deliberately freeze5e809bc2, including #426/#427 and excluding
#428/#429. APP/Worker and Go Personal MCP share the application binary; frontend
and DocReader are separately traceable images. The container recipe uses Go1.26.8;
the separately verified native material uses Go1.26.7. Their distinct provenance
records must be retained. Image builds and offline parser checks do not establish
a running, configured enterprise environment or live webpage/Codex/MCP acceptance.
A single UID1000 bounded read-only test-server observation used no Docker or SQL.
The primary MySQL service/listener was visible, alongside a recovery-related copy
process. A0.8s sample had0% I/O wait, but five-minute I/O pressure was20.03%; this
does not prove recovery completion or sustained stability. Deployment admission
remains NOT_GRANTED. No build/container/DB/service/recovery/data/backup/volume
change was performed. Harness remains waived. The private raw observation stays
private; a sanitized receipt and its hash are retained.

Image verification checks actual image config IDs and revision labels, all
uncompressed rootfs layer diff-IDs, the actual APP ELF full CommitID/Go1.26.8/
AnyDoc guards, frontend version/control content and DocReader runtime Python/
lockfile hashes against Git. The first verifier attempt rejected POSIX inner-layer
path spelling; its FAIL is retained. Corrected POSIX interpretation uses no inner
filename as a local extraction destination and retains traversal/layer/source
checks. Final independent checks PASS. No local Docker load or container start
was used. The two DocReader skipped cases need external `en_calcchain.xlsx` and
`en_mergecell.xlsx`, neither tracked in the frozen tree. They are not passed and
are not replaced by generated fixtures with the same names.

Evidence: [JSON](evidence/json-fidelity-native-before-after.json),
[CSV](evidence/csv-terminal-native-before-after.json),
[native material](evidence/release-5e809bc2-artifact-verification.json),
[three image payloads](evidence/release-5e809bc2-image-verification.json),
[bounded observation](evidence/test-host-after-5e-images-bounded-observation.json).

Outstanding P0 work includes Wiki administrator delegation, document lifecycle
and retained terminal retry/manual management; additional evaluation Wiki/MCP/
negative/permission/citation modes and physical-call/token/fee budgets; real fixed
corpus business A/B and targeted historical document checks. P1 and remaining
source review continue separately. Exact Wiki table protection is opt-in; the
legacy row-identity policy is not complete technical-table fidelity. Test and
production deployment remain gated by the user's server restrictions and actual
resource/recovery admission, not completion of the whole audit or every P1 item.
