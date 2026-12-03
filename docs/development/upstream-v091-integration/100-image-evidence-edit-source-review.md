# OCR and caption editing: final source-chain review

| Upstream commit / PR | Decision | Current local capability / gap |
| --- | --- | --- |
| `1c9e9896d0eb39d6de868cf17d938bc2e7f3c2e5` / #4942 | ADAPT | Existing versioned text edit, source write authorization, revision snapshot and index retry; OCR/caption types still rejected. No field-level same-image replica merge. |
| `43f63dec29ea2386fe70509dd8ab5458649d4235` / #5032 | ADAPT, dependent final fix | Final inline viewer/editor controls; reuse as the same feature, not a second editor. |

Final upstream source: `71c32af9273482e0dad013d0e3bea2f4d719516c`.
Exact local/final blob evidence and both commit coverage mappings are in the
semantic registry. These are completed source reviews, not completed features.

Reviewed the service/repository patches, final tests and caller/UI/API-doc chain:
`chunk.go`, `chunk_image_edit.go`, both repository/service image-edit tests,
parent-edit fixture changes, `ImageEvidenceEditor.vue` and its seven behavior
tests, `GalleryViewer.vue`, `ImageGallery.vue`, `KnowledgeBase.vue`, API docs.
The screenshot is illustrative, excluded from executable review. There are no
database migrations or new configuration in this feature. Later backend changes
through v0.9.1 affect separate FAQ tie ordering and gallery page projection;
the editor has no later successor after #5032.

Upstream locks image-bearing rows in stable ID order within tenant/KB/document,
checks the edited revision, updates only OCR or caption across matching image
copies, and writes the revision atomically. Unknown JSON properties survive.
Source text remains untouched; visual vectors are retained. Tests inspect
caption/OCR merge, transaction rollback, other-document isolation, late parent
index writes, retry without a new content revision, disabled children, history
restore and optimistic conflict. The final UI loads the matching typed child
through pagination, re-reads before saving, sends expected_revision, exposes
index failure and resets stale editor state. These upstream tests were read;
they have **not** been run as an implemented local feature.

Local review locations: `internal/application/service/chunk_write.go`
(`writableChunk`), `chunk.go` (`UpdateDocumentChunk`, `syncChunkIndex`, gallery
document-policy guard), `internal/application/repository/chunk.go`
(`SaveChunkRevision`), and existing gallery/file-proxy/UI callers. Preserve the
current source-authorized write fence and tenant/document relationships before
any repository mutation or provider resolution. Retain the local full embedding
input token checks and revision history rather than replacing the whole editor.

Required enterprise adaptation:

- Keep the fail-closed gallery document policy until authorized image listing
  exists; do not broaden source access to expose an edit button.
- Bind editor scope to tenant, KB, document, image, field and permission epoch,
  including ABA switches and permission loss, instead of image ID alone.
- Preserve original image identity, attributes/source locators and parent source
  text. Synchronize captions/OCR and source projections atomically; no whole-KB
  vector rebuild or regeneration of visual vectors.
- Upstream bounded three-pass stale-index repair can invoke indexing repeatedly.
  It is not a paid-call receipt. Integrate current physical invocation audit,
  retained-result reuse and unknown-result protection before any retry; do not
  replay an unknown provider outcome to make index_status ready.
- Add PostgreSQL concurrent caption/OCR/parent edits, rollback, source denial,
  shared tenant ownership, token budget, retained history, stale UI and model
  call identity tests. Validate authorized image OCR/technical numbers and
  source tracing through webpage/Go MCP with actual source versions later.

Implementation, native adapted behavior, live webpage/MCP, business OCR quality,
model-cost comparison, test deployment and production: **NOT_RUN**. This review
does not claim #4942/#5032 shipped with the independent #4588 cancellation fix.
