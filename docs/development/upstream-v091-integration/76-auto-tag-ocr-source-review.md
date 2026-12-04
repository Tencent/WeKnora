# Automatic tags and OCR: final #4689 source review

Upstream commit `7aa881cac7b7351475261f885e8b712f9a8d6197` (#4689, fixes #4687)
changes exactly the automatic-tag handler and its tests. There is no subsequent
change to either path through v0.9.1. Final source and its OCR classifier fixture
were read together with the current local caller, chunk service, repository,
document ACL and exact published-document paths. No migration is involved.

## Decision: ADAPT, not implemented

The missing behavior is real at source level: the local classifier's content
builder accepts text, image_ocr and image_caption, but the actual chunk-service
call and repository query return text only. A scanned document can therefore
reach classification with image placeholders and omit its OCR/caption text.

The upstream final fix injects the chunk repository, selects all three types,
and mutates zero-valued child StartAt values to the parent's position before
sorting. Directly transplanting this patch would remove local chunk-service
read boundaries. Local `readAuthorizedChunkPage` explicitly rejects non-text
kinds, and `readAuthorizedChunkWithGrant` also projects text-only safe content.
The Personal MCP/Feishu published-document path separately checks its existing
exact read grant and sealed published snapshot. The raw repository's typed query
only filters tenant, knowledge ID and chunk type; it cannot replace those grants.

Do not bypass these checks, globally widen text APIs, turn off ACL validation or
invent successful OCR processing. Necessary adaptation is a narrowly authorized
classifier input path that retains document/source grants and chunk identity,
revision, active state and final revalidation. Classifier ordering must use
temporary ordering metadata or copies, without rewriting original source spans.
The current text behavior must continue working while that path is developed.

## Existing chain retained

- Post-processing enqueues the existing best-effort auto-tag task on the summary
  queue with two retries and a two-minute task timeout. It owns no finalizing
  pending-subtask slot; this is not a new tagging scheduler.
- The handler checks payload/document/KB tenant binding, excludes canceled,
  deleting and failed documents, and resolves the existing KB task-write grant.
- Candidate tags are bounded at 500. Existing/manual tags are read before model
  execution; skip_if_tagged defaults on. With it disabled, only missing relations
  are appended, preserving manual tags.
- The configured KB auto-tag model falls back to the KB summary model. Existing
  background model-usage context, bounded content sampling, confidence filtering
  and tag-write authorization must remain intact. Relation updates do not cause
  embedding/index rebuilds.

The existing tests for manual-tag preservation, skipped model calls, append-only
relations, canceled/out-of-scope documents and failed writes were read. The final
upstream OCR input test was read; it is not a test executed against local code.
Runtime reproduction/candidate tests, cloud integration, business OCR/tagging,
test deployment and production acceptance are **NOT_RUN** for this adaptation.
No paid model, historical tagging batch, reparse, reindex or server operation
was performed. Taxonomy recommendation, historical batch UI and configurable
confidence remain separate P1 requirements; they are not claimed by this review.
