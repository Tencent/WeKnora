# MCP OAuth timestamp fidelity

Adapt upstream #4207 (`8af7938aeddfaaf55fb0578817482a3468f2a045`) against the enterprise principal-scoped, encrypted OAuth repository. Normalize newly stored expiry/update times and status expiry serialization to UTC. Preserve refresh leases, token material, per-principal ownership, refresh coordination and strict unknown-outcome tool-call handling.

The original PostgreSQL schema stores naive timestamps. A non-UTC writer can therefore persist a shifted expiry. Migration003061 promotes only token expiry/created/update and client created/update columns, preserving historic literals as UTC because their original writer zone is unknown. Existing timestamptz columns remain unchanged; unexpected types fail atomically. Refresh leases already use timestamptz and are untouched. Type guards prevent applying the session offset again to an already-promoted column. Explicit down converts to UTC literals without deleting tokens. SQLite requires no table rewrite; its versioned migration is a documented no-op.

This does **not** repair unknown historic offset errors or revoke/re-authorize historical tokens. Those retain their prior reader interpretation until normal refresh or deliberate authorization. Deployment must use the existing migration process, keep dirty automatic recovery disabled, and check the actual clean schema version rather than infer it from APP health. Review table size and lock availability before production application.

| Delivery boundary | Evidence/status at submission |
|---|---|
| Identical upstream-derived UTC repository/status contracts | Baseline2 FAIL; candidate same2 PASS in3 repetitions |
| Existing local OAuth/principal/tool-call contracts | 198 test instances PASS before PG fixture addition |
| Local PG-fixture source compilation and related regression | 67 PASS; three timezone PG cases SKIP because no local PostgreSQL |
| Actual PostgreSQL timezone/DDL fidelity | NOT_RUN locally; required cloud ParadeDB/race job |
| Test deployment / real provider OAuth / production | NOT_RUN |

The actual PG fixture uses existing isolated test schemas and UTC, Asia/Shanghai and America/New_York sessions. It checks pre-migration UTC writes, all five column types, microsecond precision, historic UTC interpretation, direct non-UTC writes, repeated up/down type guards, lease/principal/token fingerprints and atomic refusal of an unexpected schema. It never uses a business database or invokes a provider.

This change is excluded from frozen release `e4c5111b358aa685d233810f0ae33c22b5eaf3ec`. At submission, that release's cloud artifacts are verified and loaded, but runtime switching remains blocked by test-host I/O pressure; its migration3060 and production acceptance remain NOT_RUN. No MySQL, business permission, queue or knowledge/vector data change was performed for this fix.
