# Bound XLSX output in the alternate MarkItDown engine

Upstream #4683 8a52858d877189fec1ccbd6770d3649b835ad206, finalv0.9.1.
The explicit MarkItDown engine starts XLSX conversion with embedded data URIs,
which can inflate subsequent Markdown normalization/chunking. Reuse the final
Python conversion branch and four dispatch contracts: XLSX/XLSM starts without
URIs; None/exception is an explicit contextual failure; all other formats keep
one existing image-first fallback. Python preprocessing/conversion timing logs
are retained. No hard runtime deadline or actual speedup is claimed.

Single three-way conflict at the XLSX branch is resolved by preserving BOTH
local normalize_blank_underline_xlsx and the final upstream xlsx predicate.
Keep reject_protected_excel_container before conversion, all local style/range
repair, PPTX media and DOCX preprocessing. Builtin ExcelParser remains the
default and retains row-aware/auto/legacy/PRESERVE semantics, types and sources.
This does not establish full spreadsheet image fidelity or replace that parser.

Two final exception tests retain the RuntimeError class/message requirements,
but assert them after catching Exception so baseline missing wrapping reports
an actual assertion failure, rather than an uncontrolled parser exception.
Identical baseline/candidate selected four contracts require three failures
and one non-XLSX control; candidate repeats three times, followed by full
related document/Office/spreadsheet contracts and applicable full DocReader CI.
Candidate source syntax/diff PASS; native CI NOT_RUN at creation. Local full
parser runtime is unavailable (textract/native dependency); no fake full-parser
PASS or model/service request. Deployment, actual document/performance/business
quality and production remain NOT_RUN.

This bounded parser PR does not copy the separate Go stage timing additions
from #4683 into enterprise ProcessDocument; their diagnostic coverage remains
separately reviewable. No migration, model setting, history rewrite/reparse,
index rebuild, original upload modification or test-server operation. Existing
source-review #4683 receives no extra count for implementing its Python path.

Initial dedicated run47226910969 failed before test execution because its
copy path referenced nonexistent test_markitdown_parser.py. Correct to the
actual test_docx_merge.py; baseline/candidate behavior in that initial run is
NOT_RUN. Keep the original job log, require unchanged4 contracts on new head,
and retain applicable full DocReader evidence separately.
