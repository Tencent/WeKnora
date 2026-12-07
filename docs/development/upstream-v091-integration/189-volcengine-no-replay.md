# Volcengine rerank physical request replay

The pinned vikingdb-go-sdk v0.0.11 treats WithMaxRetries(1) as one retry after the first request. Its transport classifies lost responses and response-body read failures as retryable errors, so a provider that already accepted the input could receive it twice without a second outer model-call admission.

Set SDK retries to zero. Signing and normal response validation stay in the official SDK. Failed and unknown transport outcomes return an error to the caller; the adapter does not turn them into success by sending another physical request. This change does not reinterpret the physical-call outcome ledger or retry unknown background tasks.

The same loopback test is executed against the previous setting and the fix. In each of three scenarios (lost reply after full request acceptance, truncated reply, HTTP 503), the previous code sends twice and the test fails; the fix sends once and returns an error. A second-send success response makes silent replay detectable. All tests use synthetic credentials and data. No external model API is called.

Local candidate rerank and SDK package tests pass with race and three repetitions. Source audit classification remains PARTIAL on its immutable reviewed SHA; implementation and merged-SHA acceptance are separate evidence. Production stays at frozen fefa6157 pending separately validated deployment. This independent correction does not delay the parser source-locator repair.
