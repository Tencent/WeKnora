"""Materialize cached results for XLSX formula cells before parsing.

Excel normally stores each formula's last computed result beside the formula,
but workbooks written by openpyxl or server-side generators often carry the
formula alone. pandas reads those cells as blank, so the whole column
disappears from the parsed text (#7089). When such cells exist and LibreOffice
is available, a headless conversion recalculates them: the formulas are kept
and the parse path sees the values a spreadsheet user would see.
"""

from __future__ import annotations

import logging
from io import BytesIO

logger = logging.getLogger(__name__)


def workbook_has_uncached_formulas(content: bytes) -> bool:
    """Return True when any formula cell lacks a cached result.

    A workbook without formulas, or whose formulas all carry cached results
    (as saved by Excel), returns False. Cached empty-string results count as
    present: formulas such as IF(...,"",...) commonly save an empty value
    under a string cell type, and recalculating them would be wasted work.
    Loading failures propagate to the caller, which keeps the original bytes
    in that case.
    """
    from openpyxl import load_workbook

    formula_cells: dict[str, set[tuple[int, int]]] = {}
    formulas = load_workbook(BytesIO(content), data_only=False, read_only=True)
    try:
        for ws in formulas.worksheets:
            wanted: set[tuple[int, int]] = set()
            for row in ws.iter_rows():
                for cell in row:
                    # EmptyCell (padding for absent cells) reports data_type
                    # "n" and has no row/column, so the "f" check also guards
                    # the coordinate access below.
                    if cell.data_type == "f":
                        wanted.add((cell.row, cell.column))
            if wanted:
                formula_cells[ws.title] = wanted
    finally:
        formulas.close()

    if not formula_cells:
        return False

    # In data_only mode a formula cell still exists in the sheet XML, so its
    # coordinates are readable; only EmptyCell padding lacks them and must be
    # skipped before the coordinate access. data_type cannot be used as the
    # guard here: with cached values requested, openpyxl reports formula
    # cells as "n", not "f".
    from openpyxl.cell.read_only import EmptyCell

    cached = load_workbook(BytesIO(content), data_only=True, read_only=True)
    try:
        for ws in cached.worksheets:
            wanted = formula_cells.get(ws.title)
            if not wanted:
                continue
            for row in ws.iter_rows():
                for cell in row:
                    if isinstance(cell, EmptyCell):
                        continue
                    if (cell.row, cell.column) not in wanted:
                        continue
                    if cell.value is not None:
                        continue
                    # A formula may legitimately cache an empty string
                    # (IF(...,"",...) is common). Worksheet XML encodes that
                    # as t="str" with an empty <v>, which openpyxl surfaces
                    # as value None with a string data_type. Only None with a
                    # non-string type means no cached result was stored;
                    # openpyxl's own uncached placeholder <v></v> has no t
                    # attribute and reports data_type "n".
                    if cell.data_type in ("str", "inlineStr"):
                        continue
                    return True
    finally:
        cached.close()
    return False


def materialize_formula_results_xlsx(content: bytes) -> bytes | None:
    """Return workbook bytes whose formulas all carry computed results.

    Detection runs first so ordinary workbooks are returned untouched. When
    uncached formulas exist, a headless LibreOffice conversion computes the
    missing results. Returns None — the caller keeps the original bytes —
    when there is nothing to do, LibreOffice is unavailable, or the
    conversion fails to remove the blanks.
    """
    from docreader.parser.excel_convert import convert_excel_to_xlsx_bytes

    try:
        if not workbook_has_uncached_formulas(content):
            return None
    except Exception:
        logger.debug(
            "Formula cache scan failed; skipping recalculation", exc_info=True
        )
        return None

    recalculated = convert_excel_to_xlsx_bytes(content, suffix=".xlsx")
    if recalculated is None:
        logger.info(
            "XLSX has formula cells without cached results, but LibreOffice "
            "recalculation is unavailable; parsing proceeds with blanks"
        )
        return None

    try:
        if workbook_has_uncached_formulas(recalculated):
            logger.warning(
                "LibreOffice recalculation left formula cells without cached "
                "results; keeping the original workbook"
            )
            return None
    except Exception:
        logger.warning(
            "Recalculated workbook failed inspection; keeping the original",
            exc_info=True,
        )
        return None

    logger.info(
        "Recalculated XLSX formula cells without cached results via LibreOffice"
    )
    return recalculated
