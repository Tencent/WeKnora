# Cloud material and bounded resource observation

## Accepted source and artifact scope

#394 fact-safe merge dedup is merged at
`951bc21fc0af03715b9fb1deacb5b18685e9ab03`; #395 exact VLM temperature is merged
at `2e67abd3cf3094a74da88e97fbd69d517963af53`. Their final-head checks and merge
receipts are retained alongside #396. The six dedup baseline behavior failures
and candidate pipeline/race regression are code evidence. Targeted real
retrieval A/B and prompt-token/cost observation remain required before deploying
#394, because preserving more distinct facts can increase retained context.

The complete 1,242-commit inventory was regenerated at accepted main
`27c0ab378cc931e932f9ab27703d57dc625c6604`. Three shared-path reviews were
actually re-read: final #4719 compared with #394's stricter source containment
and citation tests (BETTER_LOCAL), #4659's unchanged owner/model grouping
(BETTER_LOCAL), and final #5105's exact two-file #395 implementation
(ALREADY_PRESENT). Their source hashes and accepted validation are updated;
none is counted as a new review. The pinned matrix is **121 REVIEWED, 0 STALE,
1121 PENDING**; the original 853 queue remains **118 reviewed / 735 pending**.
Open candidates after this SHA are excluded from that freeze.

Pinned cloud build run **47033257057**, compiled source
`a6ae1e145513c90669f47b237f3023e231f9ce6b`, completed both native-app and frontend
jobs successfully. All three artifacts were downloaded locally and verified:

- Every payload listed by each SHA256 manifest matches; no unlisted payload.
- Source marker and actual APP binary `go version -m` agree on the full SHA;
  `vcs.modified=false`, AnyDoc build tag and reported Go version match.
- Native input hashes agree with files in that Git tree.
- The downloaded frontend JavaScript contains its expected seven-character
  revision, with the full revision in the accompanying source marker.

See `evidence/release-a6ae-artifact-verification.json`. This pinned material
excludes #394 and subsequent changes. It contains the native common APP/Worker
binary, frontend archive and regression executables; it is not a complete
matching DocReader/MCP container bundle. Deployment and live acceptance remain
NOT_RUN. Previous 139f04e5 and b4b7b52a proofs remain valid historical checkpoints.

## Resource admission: 2026-12-03 13:04 Asia/Shanghai

One unprivileged, bounded read-only observation found the primary MySQL service
active/running and port 3306 listening. No SQL health query was made. An extra
force-recovery MySQL process and a recovery-related copy process were still
present. A 0.8-second sample reported **34.79% I/O wait**, and 10-second I/O
pressure reported **35.56% some / 35.10% full**. Free disk was approximately
252.5 GiB on the system filesystem and 495.5 GiB on the data filesystem; capacity
alone does not establish recovery completion or sustained I/O stability.

The sanitized evidence is
`evidence/test-host-readonly-20261203-1304.json`, with a hash of the private raw
observation. No Docker, SQL, privileged command, service switch, build, data,
backup, volume, recovery or cleanup operation occurred. This is a short resource
sample, not a diagnosis proving what caused the earlier outage.

Deployment admission remains **NOT_GRANTED**. Recovery completion and sustained
stability have not been demonstrated. Continue source work and isolated cloud CI;
no extra workload or repeated probing is justified by the primary listener alone.

## Remaining release evidence

Test deployment, real web/Codex/Go Personal MCP acceptance, targeted business
A/B, production deployment, business knowledge-quality change and model cost
change are **NOT_RUN**. The independent Harness client remains waived by the
user. Migration 003056/003057 upgrade CI does not establish their production
execution. Preserve original data, recovery activity and rollback artifacts.
