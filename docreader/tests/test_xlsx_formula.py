"""#7089: XLSX formulas without cached results must not blank their column.

openpyxl-written and server-generated workbooks often carry formulas without
cached results; pandas reads those cells as blank and the column disappears
from the parsed text. LibreOffice recalculation restores the values.
"""

import io
import shutil
import unittest
import zipfile
from unittest.mock import patch

import openpyxl

from docreader.parser.excel_parser import ExcelParser
from docreader.parser.xlsx_formula import (
    materialize_formula_results_xlsx,
    workbook_has_uncached_formulas,
)


def _formula_workbook_bytes(with_cache: bool) -> bytes:
    """Workbook with two formulas; optionally carrying cached results."""
    wb = openpyxl.Workbook()
    ws = wb.active
    ws.append(["订单编号", "金额", "金额翻倍"])
    ws.append(["A-001", 100, "=B2*2"])
    ws.append(["A-002", 250, "=B3*2"])
    bio = io.BytesIO()
    wb.save(bio)
    if not with_cache:
        return bio.getvalue()

    # Excel stores a formula's last computed result in <v>; openpyxl omits
    # it, so simulate an Excel-saved file by injecting the results.
    with zipfile.ZipFile(io.BytesIO(bio.getvalue())) as zin:
        files = {name: zin.read(name) for name in zin.namelist()}
    sheet = files["xl/worksheets/sheet1.xml"]
    sheet = sheet.replace(
        b"<f>B2*2</f><v></v>", b"<f>B2*2</f><v>200</v>"
    ).replace(b"<f>B3*2</f><v></v>", b"<f>B3*2</f><v>500</v>")
    files["xl/worksheets/sheet1.xml"] = sheet
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as zout:
        for name, data in files.items():
            zout.writestr(name, data)
    return out.getvalue()


def _empty_string_formula_workbook(
    *, cache_empty_string: bool, cache_numeric: bool
) -> bytes:
    """Workbook whose first formula returns "" and whose second returns 14."""
    wb = openpyxl.Workbook()
    ws = wb.active
    ws.append(["值", "显示"])
    ws.append(["", '=IF(A2="","",A2)'])
    ws.append([7, "=A3*2"])
    bio = io.BytesIO()
    wb.save(bio)
    with zipfile.ZipFile(io.BytesIO(bio.getvalue())) as zin:
        files = {name: zin.read(name) for name in zin.namelist()}
    sheet = files["xl/worksheets/sheet1.xml"]
    if cache_empty_string:
        # Spreadsheet apps save an empty string result as t="str" with an
        # empty <v>; openpyxl reads it as None with data_type "str".
        sheet = sheet.replace(b'<c r="B2">', b'<c r="B2" t="str">')
    if cache_numeric:
        sheet = sheet.replace(b"<f>A3*2</f><v></v>", b"<f>A3*2</f><v>14</v>")
    files["xl/worksheets/sheet1.xml"] = sheet
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as zout:
        for name, data in files.items():
            zout.writestr(name, data)
    return out.getvalue()


class UncachedFormulaDetectionTest(unittest.TestCase):
    def test_detects_formula_without_cached_result(self):
        self.assertTrue(
            workbook_has_uncached_formulas(_formula_workbook_bytes(with_cache=False))
        )

    def test_cached_empty_string_result_is_clean(self):
        self.assertFalse(
            workbook_has_uncached_formulas(
                _empty_string_formula_workbook(
                    cache_empty_string=True, cache_numeric=True
                )
            )
        )

    def test_uncached_numeric_formula_detected_beside_empty_string_cache(self):
        self.assertTrue(
            workbook_has_uncached_formulas(
                _empty_string_formula_workbook(
                    cache_empty_string=True, cache_numeric=False
                )
            )
        )

    def test_workbook_with_cached_results_is_clean(self):
        self.assertFalse(
            workbook_has_uncached_formulas(_formula_workbook_bytes(with_cache=True))
        )

    def test_workbook_without_formulas_is_clean(self):
        wb = openpyxl.Workbook()
        wb.active["A1"] = "plain"
        wb.active["B1"] = 7
        bio = io.BytesIO()
        wb.save(bio)
        self.assertFalse(workbook_has_uncached_formulas(bio.getvalue()))

    def test_sparse_layout_does_not_confuse_detection(self):
        # Gap cells are reported as EmptyCell by openpyxl's read-only mode
        # and have no coordinates; detection must survive them.
        wb = openpyxl.Workbook()
        ws = wb.active
        ws["A1"] = "far"
        ws["E5"] = "=A1*2"
        bio = io.BytesIO()
        wb.save(bio)
        self.assertTrue(workbook_has_uncached_formulas(bio.getvalue()))


class MaterializeFormulaResultsTest(unittest.TestCase):
    def test_clean_workbooks_are_returned_untouched(self):
        for cached in (True, False):
            with self.subTest(cached=cached):
                if cached:
                    self.assertIsNone(
                        materialize_formula_results_xlsx(
                            _formula_workbook_bytes(with_cache=True)
                        )
                    )
                else:
                    wb = openpyxl.Workbook()
                    wb.active["A1"] = "plain"
                    bio = io.BytesIO()
                    wb.save(bio)
                    self.assertIsNone(materialize_formula_results_xlsx(bio.getvalue()))

    def test_recalculates_missing_results_and_keeps_formulas(self):
        if not shutil.which("soffice"):
            self.skipTest("LibreOffice not available")
        recalculated = materialize_formula_results_xlsx(
            _formula_workbook_bytes(with_cache=False)
        )
        self.assertIsNotNone(recalculated)

        values = openpyxl.load_workbook(io.BytesIO(recalculated), data_only=True)
        self.assertEqual(values.active["C2"].value, 200)
        self.assertEqual(values.active["C3"].value, 500)
        formulas = openpyxl.load_workbook(io.BytesIO(recalculated), data_only=False)
        self.assertEqual(formulas.active["C2"].value, "=B2*2")

    def test_keeps_original_when_soffice_unavailable(self):
        with patch(
            "docreader.parser.excel_convert.find_soffice", return_value=None
        ):
            self.assertIsNone(
                materialize_formula_results_xlsx(
                    _formula_workbook_bytes(with_cache=False)
                )
            )

    def test_keeps_original_when_recalc_leaves_blanks(self):
        with patch(
            "docreader.parser.excel_convert.convert_excel_to_xlsx_bytes",
            return_value=_formula_workbook_bytes(with_cache=False),
        ):
            self.assertIsNone(
                materialize_formula_results_xlsx(
                    _formula_workbook_bytes(with_cache=False)
                )
            )

    def test_recalculation_accepts_cached_empty_string_results(self):
        uncached = _empty_string_formula_workbook(
            cache_empty_string=True, cache_numeric=False
        )
        recalculated = _empty_string_formula_workbook(
            cache_empty_string=True, cache_numeric=True
        )
        with patch(
            "docreader.parser.excel_convert.convert_excel_to_xlsx_bytes",
            return_value=recalculated,
        ):
            self.assertEqual(materialize_formula_results_xlsx(uncached), recalculated)

    def test_recalculates_workbook_with_empty_string_formula(self):
        if not shutil.which("soffice"):
            self.skipTest("LibreOffice not available")
        recalculated = materialize_formula_results_xlsx(
            _empty_string_formula_workbook(
                cache_empty_string=False, cache_numeric=False
            )
        )
        self.assertIsNotNone(recalculated)

        values = openpyxl.load_workbook(io.BytesIO(recalculated), data_only=True)
        self.assertIsNone(values.active["B2"].value)
        self.assertEqual(values.active["B3"].value, 14)
        formulas = openpyxl.load_workbook(io.BytesIO(recalculated), data_only=False)
        self.assertEqual(formulas.active["B2"].value, '=IF(A2="","",A2)')
        self.assertEqual(formulas.active["B3"].value, "=A3*2")


class ExcelParserFormulaColumnTest(unittest.TestCase):
    def test_formula_column_survives_ingestion(self):
        if not shutil.which("soffice"):
            self.skipTest("LibreOffice not available")
        document = ExcelParser(file_name="orders.xlsx", file_type="xlsx").parse_into_text(
            _formula_workbook_bytes(with_cache=False)
        )
        self.assertIn("C: 200", document.content)
        self.assertIn("C: 500", document.content)

    def test_cached_formula_column_needs_no_recalculation(self):
        with patch(
            "docreader.parser.excel_convert.convert_excel_to_xlsx_bytes",
            side_effect=AssertionError("clean workbook must not be recalculated"),
        ):
            document = ExcelParser(
                file_name="orders.xlsx", file_type="xlsx"
            ).parse_into_text(_formula_workbook_bytes(with_cache=True))
        self.assertIn("C: 200", document.content)

    def test_merged_ranges_and_formulas_recover_together(self):
        # fill_merged_cells_xlsx rewrites the workbook from cached values and
        # would erase uncached formulas; recalculation must run first.
        if not shutil.which("soffice"):
            self.skipTest("LibreOffice not available")
        wb = openpyxl.Workbook()
        ws = wb.active
        ws["A1"] = "区域"
        ws["B1"] = "金额"
        ws["C1"] = "金额翻倍"
        ws.merge_cells("A2:A3")
        ws["A2"] = "华东"
        ws["B2"] = 100
        ws["C2"] = "=B2*2"
        ws["B3"] = 250
        ws["C3"] = "=B3*2"
        bio = io.BytesIO()
        wb.save(bio)
        document = ExcelParser(file_name="orders.xlsx", file_type="xlsx").parse_into_text(
            bio.getvalue()
        )
        self.assertEqual(
            [line for line in document.content.splitlines()],
            [
                "A: 区域,B: 金额,C: 金额翻倍",
                "A: 华东,B: 100,C: 200",
                "A: 华东,B: 250,C: 500",
            ],
        )


if __name__ == "__main__":
    unittest.main()
