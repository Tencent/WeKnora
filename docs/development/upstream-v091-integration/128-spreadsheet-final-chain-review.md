# Spreadsheet final-chain semantic review

Frozen functional source39468b1033e0bc7daf9315b34b4f1a4c4ecac7d6.
Four additional original-queue commits are reviewed, not four new implemented
features: two reuse better local behavior, two have actual missing alternate
or repair behavior requiring narrow adaptation. Exact upstream edge contracts
have NOT_RUN status; source inspection is not real workbook acceptance.

| Upstream PR / commit | Decision | Actual source and final dependency |
| --- | --- | --- |
| #4452 f420ecfa995bf5da88183c9429a4d02c7d9f36de | BETTER_LOCAL | ExcelParser _read_sheet_dataframe already uses keep_default_na=False,dtype=object; true empty strings only become absent. Literal NA/NULL remain in all three modes and source row numbers persist. Later #4986 cell-type chain already adapted; do not duplicate it. |
| #4160 868198a9d667502ddf110e0361d2dd4ec855391d | BETTER_LOCAL | _stable_header_labels reserves future real names, checks used/generated names, and retains __column_* / __N convention. Upstream avoids current used labels but can rename later explicit names; never replace local field protocol or conservative row-table detection just to match an upstream expected string. |
| #4666 42835ae56c774611e432668b54a60e5aadcb3f70 | ADAPT | xlsx_repair currently renames noncanonical matched shared-string parts before honoring the package manifest. Final helper preserves existing declared mixed-case/nested parts and prefixed ContentTypes. Preserve local blank-underline/style/rich-text protections; no whole-file replacement. |
| #4683 8a52858d877189fec1ccbd6770d3649b835ad206 | ADAPT | StdMarkitdownParser still starts XLSX with embedded data URIs; final upstream disables them only for XLSX/XLSM, wraps None/exception failures and adds normalization/chunk timings. Builtin still routes to local ExcelParser; explicit alternate engine needs separate coverage. Timing logs are not a hard timeout or measured performance improvement. |

Each full patch, final source and test change was inspected, including three
literal/blank/row-locator tests, generated-label collision orderings, all nine
manifest/ZIP/openpyxl contracts and all four Markitdown dispatch/error/fallback
contracts. Excel successor #4986 is treated as the final data-type chain;
no later repair/Markitdown patch changes these fixes throughv0.9.1. Local
registry selects ExcelParser for builtin XLS/XLSX/XLSM and MarkitdownParser
for explicitly selected alternate spreadsheet engine. Go retains protected
parser row chunks; no upstream generic chunker replaces that path. None of
the four adds a DB migration or config schema. Exact changed/local blobs and
patch digests: [source evidence](evidence/spreadsheet-final-chain-source-review.json).

Before implementing #4666 run the unchanged nine final workbook tests; retain
a baseline reader failure honestly and require candidate cell values plus
byte-preserving no-op. Verify dangling canonical references still repair,
missing shared cells are not silently discarded and inline-only manifests
remain recoverable. Port the small helper rather than replacing local XML
style repair; never delete shared strings to make a file load.

Before implementing #4683 run XLSX no-URI, None, exception and non-XLSX
one-fallback dispatch contracts, then real format fidelity and source metadata.
Retain Office/IRM admission before converter work, local blank-underline/
readonly/type/percent handling and row-aware/PRESERVE_PARSER_CHUNKS. Do not
claim this alternate-engine gap applies to every builtin workbook or that
removing embedded data URIs establishes complete spreadsheet image fidelity.

The current actual full-native evidence is retained in126/444; this review
runs no new provider, workload, server, reparse or reindex. Development/CI for
these two identified gaps is NOT_RUN, as are deployment, real business and
production. Historical quality inspection must target verified manifest or
alternate-engine symptoms and preserve original documents and row evidence.

Inventory becomes154REVIEWED/0STALE/1088PENDING. Original853 queue:151 reviewed,
702 remaining. Four genuinely inspected commits add four; reused code, timing
observations, revalidations and future implementations add zero. This is still
below the requested50-100 semantic batch and does not complete the project.
Accepted source/CI and stable9639 artifact/resource/deployment boundaries
remain as recorded in [126](126-accepted-parser-evaluation-and-release-checkpoint.md).
