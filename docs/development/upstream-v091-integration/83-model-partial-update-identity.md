# Preserve model identity on partial updates

Upstream #5301 (`47c2e6828fe00f34bee9c7f182d46d8eb96b3710`) repairs model
source/type loss when SDK updates omit those fields. The current local handler
already resolves an effective type for catalog validation, but then replaces
the stored type and source with empty request values. ModelRepository.Update
uses Select("*") and therefore persists those zero values, not just an incorrect
response projection.

The candidate uses the validated effective type and updates source only when
nonempty. Omitted, null or empty identity fields retain stored values; explicit
values still pass the existing service validation. This is a narrow field
identity repair, not a general redesign of every optional model parameter.

The stronger local enterprise implementation remains: tenant-scoped lookup,
system-admin-only shared builtin mutation, embedding-identity validation,
separate credential endpoints, stored API/app secret preservation, vendor-secret
handling and redacted responses. No permission, model-default inheritance,
provider budget, embedding model or production record is changed by development.

The upstream HTTP regression is reused against the actual local handler and its
existing recording service fixture. Six cases cover omission, individual and
explicit fields, empty strings and null. The existing enterprise defaults CI is
extended to require five named baseline failures plus the explicit-update
positive control on accepted e7f7933e, then candidate race-three HTTP/credential
tests and original isolated PostgreSQL model-policy/migration regressions.
Compilation errors cannot qualify as baseline behavior evidence.

Local HTTP tests are NOT_RUN: the already diagnosed Windows native service-test
link dependency requires Linux CI; no fake service implementation or stub native
library is introduced. Local handler source build PASS; cloud results remain pending at this
checkpoint. Live administrator UI, business model use, cost impact, test deployment
and production remain NOT_RUN. No paid model call or test-server operation.

The first cloud attempt at 12c4fe098 failed test compilation: the upstream fixture
omitted the local handler constructor's ModelPolicyService argument. The fixture
now uses the same explicit nil policy argument as existing handler unit tests;
production constructor/policy behavior is unchanged. This FAIL is retained and
does not count as any of the five required baseline behavior assertions.

Local `go vet ./internal/handler`, including actual test type checking, now PASS.
See `evidence/model-partial-identity-local.json`; final-head Linux behavior and
PostgreSQL policy CI remain required.

Accepted update: #406 merged as358fd1ccd, final head10 SUCCESS/3 SKIPPED. Five
actual baseline identity-loss cases FAIL plus explicit-update positive PASS; final
native HTTP/credential8 root groups x3 race PASS. Original PostgreSQL policy step
SUCCESS, with no invented per-test counts. Initial fixture compile FAIL retained.
Historical metadata scan/business/cost/deployment NOT_RUN. See [85](85-accepted-feishu-model-batch.md).
