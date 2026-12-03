# Preserve declared XLSX shared-string parts

Upstream #4666 42835ae56c774611e432668b54a60e5aadcb3f70, finalv0.9.1.
Baseline39468b10 renames a readable mixed-case/nested shared-string ZIP part
even when [Content_Types].xml and the workbook relationship declare its real
path. The resulting parser copy can become unreadable. The original upload
is not modified. Add only the final manifest-aware early return and helper,
using the already imported ElementTree alias. Preserve every local bounded
blank-underline/rich-text/style repair, dangling-canonical/inline-only guard,
Excel type/percent/readonly/row-aware path and Office/IRM admission.

Reuse all nine final upstream self-contained real-openpyxl workbook contracts.
Only reorder the no-op assertion before reparsing: the original workbook is
first proven readable, then unnecessary rewriting is a direct assertion
failure rather than a secondary KeyError. Original/candidate use identical
contract files. Six existing positive controls remain mandatory, including
misnamed dangling canonical references that genuinely require repair.

Local ordinary full-parser import is BLOCKED by missing textract; retain its
actual error rather than claim a native full-parser PASS. Isolated loading of
the actual repair module (no function mocking) runs real ZIP/openpyxl tests:
baseline9 tests,3 actual no-op assertion FAIL,6 controls PASS,0errors/skip;
candidate9PASS0skip. Cloud locked full-parser workflow must reproduce the
same baseline and run candidate9x3 plus row-aware/type/percent/IRM/source
regressions. Native full DocReader remains an applicable independent check.

At candidate creation: bounded source implementation and isolated local tests
PASS; cloud CI NOT_RUN; test deployment, real workbook business acceptance,
latency/quality/cost and production NOT_RUN. No DB migration, model call,
history rewrite, bulk reparse, index rebuild or test-server operation.
Source-audit #4666 remains ADAPT until accepted exact-head/native evidence.
Source registration does not add another distinct reviewed commit.
