# Automatic tag confidence and image-gate acceptance

Frozen functional main: `57054ead0c5119940e4ff517cfc7c23c00376f8e`.

| Change | Actual merge | Final-head CI | Test deployment | Real business | Production |
| --- | --- | --- | --- | --- | --- |
| #417 per-library automatic-tag confidence | `09a733a91369e896a908ffff7c4ff3785c6de49f` | 24 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #418 corpus-report/source checkpoint | `e7202b4416df8ba5613c51a15c58e2e2bd5d2df5` | 5 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #419 uppercase-image recognition | `57054ead0c5119940e4ff517cfc7c23c00376f8e` | 14 SUCCESS/3 SKIP | NOT_RUN | NOT_RUN | NOT_RUN |

Exact heads, checks and merge receipts are `evidence/pr-417-acceptance.json`, `pr-418-acceptance.json` and `pr-419-acceptance.json`. Existing #415/#416 receipts are retained. No failing head was merged and no review/check bypass was used.

## Same-test evidence

- Automatic tagging: baseline has five actual behavior failures and two positive controls. Candidate: **31 root groups × 3 race repetitions = 93 PASS**, zero skips. Thirteen local frontend adapter/controller/editor/loader tests, service vet, type checking and build also passed. Prior local compilation/fixture failures and first cloud loader failures are retained in the proof; none count as the reproduced baseline behavior. Native artifact/source/file hashes: `evidence/auto-tag-confidence-native-before-after.json`.
- Image gate: baseline image predicate and raw-filename-to-image chain fail, audio/video controls pass. Candidate: **6 root groups × 3 race repetitions = 18 PASS**, zero skips, including existing upload/import/table cases. Native artifact/source/file hashes: `evidence/image-filetype-native-before-after.json`.

These are actual Go/Vue production code paths with isolated test fixtures. They are not live corporate model, OCR-quality, browser-deployment or business A/B observations. Zero real provider calls were made for these tests.

## Source and compatibility

The full source inventory is pinned to the functional SHA above. Four earlier reviews are revalidated against the actual #417 task/configuration/editor changes; this adds zero source-review count. The only new semantic entry is the complete final #5371 image-extension chain, including its unchanged final version, upstream tests and local upload/retry/clone/multimodal guards. Verified final counts: **129 REVIEWED, zero STALE, 1,113 remaining full-inventory entries; 727 pending in the original 853 queue**. The acceptance publisher checks the frozen SHA and these counts before committing the checkpoint.

Automatic-tag confidence settings preserve old-client omissions and explicit zero/false. Existing manual tags, source boundaries, task model-call identity and no-call skip remain intact. The threshold filters the existing result; saving settings does not enqueue historical classification or rebuild embeddings. Missing confidence remains accepted by default; administrators can require a valid reported score. This is not confidence calibration or completion of OCR/batch-tag features.

The image change preserves the allow-list, Office/IRM checks, row-aware parsing and source permissions. Newly processed uppercase images now enter the existing multimodal enabled/disabled policy consistently. No historical full-library operation is started.

## Build and release boundary

Cloud material workflow [47110619437](https://github.com/suoak/WeKnora/actions/runs/47110619437) completed **SUCCESS**, pinned to the same functional SHA. All three artifacts were downloaded and independently verified: complete SHA256 manifests, actual ELF Go 1.26.7/AnyDoc build info, full CommitID/VCS revision with `vcs.modified=false`, native input hashes against Git, frontend `57054ea` and compiled confidence/corpus-report markers. Proof: `evidence/release-57054ead-artifact-verification.json`. Historical `6395d5d8` material remains separate and unchanged. This is build/material acceptance, not deployment or business acceptance.

The material workflow covers the common native APP/Worker binary, frontend and regression executables. It does **not** produce a complete DocReader/MCP container bundle. Test-server resource admission, complete service provenance, applicable business/permission/fidelity tests and targeted retrieval/prompt-cost A/B remain release work. No test-server build, deployment, database/container startup, MySQL/data/backup or cleanup operation was performed in this acceptance batch. Independent Harness remains waived.

Outstanding functionality includes Wiki lifecycle/delegation/manual-content/MCP work; evaluation negative/permission/Wiki/MCP modes, financial budgets and isolation; historical tag batches, OCR authorization and the other recorded P1/source reviews. The existing source-derived 300 questions and private pilot are not completed real-business evaluation or measured cost improvement.
