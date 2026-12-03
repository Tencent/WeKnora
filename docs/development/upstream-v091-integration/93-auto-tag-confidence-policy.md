# Per-knowledge-base automatic tag confidence

Base: `6395d5d88dfcabfc73d13ccf15cfd6865a10570c`; local candidate branch: `feat/upstream-v091-auto-tag-confidence`.

This is an enterprise adaptation of the existing automatic tagging chain, not a replacement classifier. It completes the user-requested per-library confidence setting alongside the existing model selection. It adds no upstream commit to the completed audit count. The OCR/source-authorization limitation in [76](76-auto-tag-ocr-source-review.md) remains open.

## Behavior and compatibility

- `auto_tag_config.min_confidence`: optional number in `[0,1]`, historical default `0.75`; explicit zero is meaningful.
- `auto_tag_config.require_confidence`: optional boolean, historical default `false`. Opt-in strict validation rejects missing, negative, non-finite and greater-than-100 scores. Both probability and percentage model replies remain supported. It is a filtering policy, not a guarantee that model confidence is calibrated.
- Old update clients that omit either new field preserve its stored value. Explicit `0.75` and `false` reset to legacy behavior; JSON null is treated as omission.
- Invalid configuration fails before classification/model calls. The existing permission/scope checks, model selection, background-call metadata, manual-tag skip and append-only relations are reused.
- The prompt and physical model call identity do not change. Policy filtering does not enqueue work, rebuild vectors or automatically retag historical documents. Existing tags are not deleted.
- Existing JSON configuration storage is reused; no numbered migration or production data mutation is introduced.

## Actual validation

The same black-box serialization test on the base reproduces **one actual behavior FAIL** (new fields are discarded), with the old JSON round trip passing. The candidate passes both with race detection. Raw local JSONL is retained privately under `.git/auto-tag-confidence-types-{baseline,candidate}.jsonl`.

Local frontend: **13 PASS** covering adapter round trips, the actual Vue settings controller, library changes, existing editor behavior and the actual editor loader. Type checking and production build PASS. One first controller-fixture test failed because root props were not rerendered by the test renderer; the fixture now uses an actual reactive parent render. The first full cloud frontend suite failed three loader cases because its VM did not import the new production adapter; the fixture now injects that actual adapter and asserts legacy policy defaults. Both failure logs are retained. No browser or backend acceptance is claimed.

The first local service vet failed because validation was inserted into the max-tags helper rather than the task handler; this was corrected before PR creation. Candidate service vet PASS. This compilation failure is distinct from the actual baseline serialization behavior failure and is not counted as a reproduced classifier defect.

The dedicated cloud workflow copies unchanged black-box tests onto the pinned base and requires four actual classifier-policy failures plus the serialization failure, alongside legacy positive controls. Candidate checks include the same tests, race repetitions, manual tags, cancelled/out-of-scope documents, invalid settings before calls, old update clients and explicit policy reset. Compilation failures cannot satisfy the baseline assertions.

| Stage | Status |
| --- | --- |
| Source and UI | MERGED #417, `09a733a91369e896a908ffff7c4ff3785c6de49f` |
| Local JSON/race and settings tests/type checking | PASS as stated above |
| Linux native task tests / applicable CI | PASS: 31 groups × 3 race = 93 PASS; final head 24 SUCCESS/3 SKIP |
| Real provider confidence quality/cost | NOT_RUN; zero real provider calls made |
| Test deployment / real business acceptance / production | NOT_RUN |

Release requires ordinary CI and scoped webpage/API/tag checks when server admission permits. This feature does not justify lifting the MySQL/server protection constraints. No claim is made that the complete historical auto-tag batch interface or tag taxonomy recommendation has been delivered.

Accepted native proof and exact-head merge receipt are retained in `evidence/auto-tag-confidence-native-before-after.json` and `evidence/pr-417-acceptance.json`. See [96](96-auto-tag-and-image-accepted-checkpoint.md) for the combined frozen functional source. Runtime deployment and real business/cost acceptance remain NOT_RUN.
