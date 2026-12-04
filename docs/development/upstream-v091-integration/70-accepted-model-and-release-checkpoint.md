# Accepted model repairs and pinned release material

Frozen main: `a6ae1e145513c90669f47b237f3023e231f9ce6b`.

| Delivery | Accepted source head | Merge SHA | Exact-head applicable checks |
|---|---|---|---|
| #391 Embedding gateway/credential identity | `ad66e42905ea12cf36fbc2f0ac0333293ed540f9` | `326c3260008f2d269450bf48cfc71def8a9567ae` | 16 SUCCESS, 3 SKIPPED |
| #392 50 grouped source reviews | `b527629594bdb8b5b99d00534365f5a27038b642` | `4f5d150fdb2cc3510218f1aacb9b32284f18f0ae` | 5 SUCCESS, 3 SKIPPED |
| #393 Responses refusal/incomplete/terminal recovery | `41b87e81f43805dca3e3a2490189f98d474b5048` | `a6ae1e145513c90669f47b237f3023e231f9ce6b` | 11 SUCCESS, 3 SKIPPED |

Machine-readable evidence is in `evidence/pr-391-acceptance.json` through
`evidence/pr-393-acceptance.json`. Checks include duplicate event runs where
configured; these counts are check runs, not numbers of distinct business tests.

## Source review revalidation

The full 1,242-commit ancestry/patch inventory was regenerated against the frozen
SHA. It detected 16 stale prior reviews. Actual `d26a52a2..a6ae1e14` changed hunks,
new identity helper and final Responses tests were reread before updating
evidence. No new upstream reviews are claimed in this refresh:
**121 REVIEWED, 0 STALE, 1121 PENDING**; original 853 queue **118 reviewed,
735 remaining**, plus three separately reviewed ancestry commits.

Retrieval changes are confined to model grouping. Store-group/pipeline callers
only change comments; canonical document eligibility, RRF/MMR, parent slots,
partial-result contracts and authorization are not replaced. #391 preserves
source-owner context and compatible configuration reuse while isolating gateway
options, unresolved owners and tenant signing fallback. Four actual baseline
isolation failures, compatible reuse, candidate race and owner/dimension
regressions PASS in cloud CI. This is not a model/index revision proof or a
snapshot guard against concurrent model administration. Conservative grouping
can increase query calls; business cost A/B remains NOT_RUN.

The three Responses final fixes are now ALREADY_PRESENT. Only the selected
source patches are reused, without unrelated protocol changes. Six baseline
behavior failures become a full 20-test package/race PASS with three repetitions,
plus cloud other-provider and existing Agent truncation guard tests. No new
model retry or authorization path is introduced.

## Artifact provenance

Previously verified `139f04e5` material remains recorded separately. The three
artifacts for earlier MVP source `b4b7b52a451f0cb105f2999d0f41c5135b205551`,
workflow [47012700608](https://github.com/suoak/WeKnora/actions/runs/47012700608),
were now downloaded locally and verified:

- Every file matches its SHA256 manifest and no extra payload file is present.
- All three source markers match the exact compiled SHA.
- Go build metadata was read directly from the downloaded Linux binary and
  agrees with its build-info file: Go 1.26.7, AnyDoc tag, matching commit linker
  value/VCS revision and `vcs.modified=false`.
- Native source-input hashes match the corresponding files in that Git tree.
- Actual frontend JavaScript embeds `b4b7b52`, consistent with the existing
  seven-character display contract; its artifact records the full SHA.

Evidence: [release-b4b7-artifact-verification.json](evidence/release-b4b7-artifact-verification.json).
These are earlier materials and do not contain all later fixes. They are not
described as the current unified deployment bundle.

Pinned cloud build [47033257057](https://github.com/suoak/WeKnora/actions/runs/47033257057)
now targets `a6ae1e145513c90669f47b237f3023e231f9ce6b`: frontend SUCCESS;
native-app RUNNING at this checkpoint. The workflow prepares the shared native
APP/Worker binary, frontend and isolated regression executables. It does not
deploy or produce a separately verified DocReader/MCP container bundle. Final
download/hash verification for this new material remains NOT_RUN until complete.

## Continuing delivery and release gates

#394 is an independent fact-safe merge-dedup candidate: six actual baseline
failures and local 136-test pipeline/race-three PASS. It retains more independent
source evidence and requires targeted business retrieval A/B plus prompt/cost
observation before deployment. It is not part of the frozen build above.
#395 is an independent P1 VLM exact-temperature candidate; existing scoped
enterprise OCR is retained. Neither candidate is claimed merged here.

Keep source, CI, test deployment, business acceptance and production status
separate. Full delegated Wiki lifecycle/scheduling, evaluation Wiki/MCP and
specialized negative-case metrics, global physical usage/cost budgets and the
remaining P1 capabilities are still incomplete. Existing manual Wiki APIs and
enterprise services must be reused and reviewed, not blindly rebuilt.

No test-server builds, extra containers/databases, service switches, reparse,
index rebuild, cleanup or MySQL/data/backup/volume operations were performed.
Real enterprise A/B and cost changes, live web/Codex/Go MCP, test deployment and
production remain NOT_RUN. Independent Harness client remains explicitly waived.
