# security-paths

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 5. 316db899d8249db10b4292557dfc1cc71bc6f5bb — ALREADY_PRESENT

fix(security): reject traversal in local prefixes, task IDs, and wiki sort

SafeJoinUnderBase normalizes local prefixes and rejects parent escapes; FAQ import trims and validates a supplied task ID before object/Redis use and sanitizes generated names; Wiki list sorting uses fixed clause.Column values and boolean direction.

factory.NewFileServiceFromStorageConfig and StorageBackendService.Test call the helper; invalid factory prefixes fall back to the base directory whereas the connectivity test returns the error. SafePathUnderBase is lexical containment, not symlink containment. Task IDs allow only 128 bytes of ASCII alphanumerics, underscore and hyphen. Existing path hardening does not prove arbitrary filesystem/symlink safety.

Final source: `internal/utils/security.go`, `internal/utils/taskid.go`, `internal/application/service/file/factory.go`, `internal/application/service/storagebackend.go`, `internal/application/service/knowledge_faq_import.go`, `internal/application/repository/wiki_page.go`.

Actual full diff: [05](../diffs/05-316db899d8249db10b4292557dfc1cc71bc6f5bb.diff).
