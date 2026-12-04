# Image-extension recognition fidelity

Upstream [#5371](https://github.com/Tencent/WeKnora/pull/5371), commit `f59bc1cc3a246865c205c2ba746b41f7664cbfac`; final checked tree `71c32af9273482e0dad013d0e3bea2f4d719516c`. No later same-path change exists in the requested interval. Local base `89063f84e996d1b2bdfe62a32913d7175d32645b`.

## Source decision: MERGE

`getFileType` returns the raw filename extension. The upload path stores that in `Knowledge.FileType`; clone and retry payloads also use it. Import admission already normalizes extensions, but `IsImageType` switches on the raw string. Audio/video predicates already normalize. Consequently a `.JPG` document passes extension admission but fails the image predicate used by the multimodal-disabled check and post-processing image branch in `knowledge_process.go`.

Reuse the final upstream `strings.ToLower` change and the actual predicate/full `getFileType -> IsImageType` regression tests. Existing custom HTML/XMind/import-extension/table tests stay intact in their own file. No parser replacement, migration, configuration, model change, scheduled task or historical reparse is added. This corrects recognition; it does not prove OCR/VLM output quality.

The existing image extension set remains unchanged. File admission, Office encryption/IRM, SSRF URL client, source permissions, row-aware parsing, location data and model-call accounting are untouched. For newly processed uppercase images, the existing multimodal-enabled/disabled behavior will now apply consistently; no production full-library repair is started.

## Validation status

Dedicated Linux workflow must reproduce the same upstream tests on the pinned base: uppercase image predicate and full filename chain fail, while audio/video controls pass. Candidate repeats the same tests and the existing import-extension/table admission tests under race detection. Baseline compilation failure is not accepted as behavior evidence.

| Stage | Current status |
| --- | --- |
| Source comparison, final chain and enterprise call sites | REVIEWED |
| Source fix and preserved upstream regressions | IMPLEMENTED |
| Actual baseline/candidate Linux tests and applicable CI | PASS: two actual baseline failing groups, two positive controls; candidate 6 groups × 3 race = 18 PASS; final head 14 SUCCESS/3 SKIP |
| Real image parsing, webpage/MCP, business quality and cost | NOT_RUN |
| Test deployment / production | NOT_RUN |

The completed semantic audit count is not incremented in this feature PR; the pinned inventory/registry must be updated with actual final CI evidence in the acceptance checkpoint.

Accepted #419 merge: `57054ead0c5119940e4ff517cfc7c23c00376f8e`. Native artifact/source/file hashes and exact-head CI are retained in `evidence/image-filetype-native-before-after.json` and `evidence/pr-419-acceptance.json`. The combined acceptance checkpoint [96](96-auto-tag-and-image-accepted-checkpoint.md) performs the inventory update; real image-quality/cost/deployment acceptance remains NOT_RUN.
