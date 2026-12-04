# OCR validation candidate: final4132/4135 chain

Initial sanitizer/trace change accepted as local #446 at main1c16479b,11CI SUCCESS/3SKIP. The ordinary-OCR truncation follow-up below is a separate candidate, with local model tests/vet PASS and cloud CI NOT_RUN at creation. Earlier creation statements are retained historical evidence.

Baseline39468b10 still normalizes empty/unreadable/long periodic model output
without distinguishing failure from explicit no-text. Adapt final upstream
#4132 d27ecade656a1f2335baa2520d2622a297036ea5 and #4135
5f18308b0a39bd44f3b44203c167663d0430a40b as one chain throughv0.9.1.
Sanitizer and its final tests are reused, including union coverage of separate
periodic runs and preservation of HTML-wrapped no-text replies.

Existing runImageOCR keeps WithOCRExtraction, provider/governor behavior and
request error propagation. It clears stale attempt text/preview, distinguishes
no_text from invalid output and records exact rejection reason. Invalid OCR
never creates image_ocr chunks. Actual OCR child span fails; without a retained
caption the image span fails, while a valid caption remains a partial failure.
Queue/counter settlement stays unchanged, intentionally avoiding automatic
replay of known responses or a paid successful caption. No second Predict.

This candidate does not replace the local action pipeline, temporary-document
flow, VLM transport, model selection or any source/MCP/permission mechanism.
The final upstream image-ocr test depends on a later configurable-pipeline
framework absent locally; use actual local enqueue/worker/trace fixtures.
Temporary documents retain their legacy string sanitizer interface and have
no new persisted failure surface in this candidate. UI failure management,
full configurable image pipelines and a global image financial journal remain
separate incomplete work. No migration or historical reparse is required.

Long periodic output is rejected as a whole with an explicit diagnostic,
not trimmed into a plausible prefix. This is heuristic validation, not proof
that the original image contained no repeated text: legitimate large repeated
technical content may require authorized original inspection. Original source
is retained. Tests protect short repetitions, single symbols/numbers, dates,
leading-zero IDs, percentages and structured fields. This does not establish
complete table/OCR fidelity or authorize rebuilding existing images.

Identical baseline contract requires five actual failures and six positive
controls; final native candidate and existing sanitizer/source/prompt tests
repeat three times with race detection. Source, CI, test deployment, real
business/cost and production remain separate. At candidate creation syntax/
diff checks PASS; actual native CI, business and production NOT_RUN. No live
provider or test-server operation. Source-audit registration follows reviewed
final accepted evidence and adds no count for repeated chain revalidation.

Local evidence: final sanitizer tests executed as named Go files PASS (1.758s),
full-service vet PASS after correcting a new test fixture reference (initial
undefined testPNG failure retained privately). Final native full-service/race
contracts still require cloud CI. No Windows full-service link is claimed.

First cloud attempt retained: baseline actually demonstrates FIVE failures,
including HTML-emphasized no-text being incorrectly indexed. Its original
four-failure expectation stops the job before candidate execution; update
expectation to the actual fifth public behavior failure without changing the
contract. Six positive controls remain required. Initial gofumpt failure on
new tracker method spacing is corrected; no lint rule or threshold changed.

Follow-up: ordinary OCR also rejects non-empty finish_reason=length using the
existing OCR context marker and typed truncation cause. It does not enter the
Feishu-only retry branch; an actual HTTP request counter requires exactly one
request for ordinary OCR and preserves legacy unscoped caption behavior. The
same four contracts reproduce two actual partial-output failures and two
positive controls; local full VLM package race x3:72root/120allPASS,0skip.
Dedicated CI extends the existing OCR workflow; no new report/workflow engine.
Temporary-document context/failure UI remains separate and unchanged.
