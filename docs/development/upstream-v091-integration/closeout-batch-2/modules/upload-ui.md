# upload-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 25. 935b456c3c75429ad0804ad06bb9d97ce0341245 — ALREADY_PRESENT

fix(skills): isolate skill drops from global file uploads

Global capture handlers prevent browser default file navigation but decline global upload while Settings is open or outside chat/KB-detail routes; settings/skill handlers retain propagation ownership.

The drop handler calls collectDroppedFiles only after this gate; existing KB initialization and chat dispatch remain. Route and settings state are read at event time, clearing drag mask when ownership changes. Tests include teleported/settings and chat/KB paths.

Final source: `frontend/src/views/platform/index.vue`.

Actual full diff: [25](../diffs/25-935b456c3c75429ad0804ad06bb9d97ce0341245.diff).

## 42. a8aa19f721f4121e0ff68fa4355e67ff3a567c3b — BETTER_LOCAL

fix(frontend): scale upload timeout with payload size

postUpload still budgets at least five minutes and scales by aggregate Blob/File FormData bytes at 10 MiB/min; explicit config.timeout overrides the default.

Final Axios transport handling uses classifyAxiosTransportError with explicit cancellation, ECONNABORTED and ETIMEDOUT classifications rather than the broad original message-regex helper. This avoids labeling cancellation as a network failure; the scaled timeout does not alter server upload limits or guarantee unknown-outcome upload replay safety.

Final source: `frontend/src/utils/request.ts`, `frontend/src/utils/requestTimeouts.ts`, `frontend/src/utils/requestError.ts`.

Actual full diff: [42](../diffs/42-a8aa19f721f4121e0ff68fa4355e67ff3a567c3b.diff).

## 55. 58260d192c406374b565ebbd21fd4dfb49ade543 — PARTIAL

fix(upload): accept XMind files before parser engine discovery

Frozen temporaryDocumentExtensions and DEFAULT_VALID_TYPES include xmind, but AttachmentUpload static supportedTypes omits .xmind. The file chooser accept list and preupload includes(ext) check use that list.

Discovery merges available parser types on mount; when discovery fails or has not completed, chat attachment XMind remains rejected. This is a real incomplete branch of the upstream fix, despite its ancestral presence. Existing frontend/backend type tests alone do not cover the current component baseline.

Final source: `frontend/src/components/AttachmentUpload.vue`, `frontend/src/utils/fileTypeVerification.ts`, `internal/application/service/temporary_document.go`.

Actual full diff: [55](../diffs/55-58260d192c406374b565ebbd21fd4dfb49ade543.diff).
