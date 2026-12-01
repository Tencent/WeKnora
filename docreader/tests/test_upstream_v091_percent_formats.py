"""Percentage rendering must preserve KnowHub's row-aware and read-only paths."""

from datetime import datetime
from io import BytesIO
import os
import unittest
from unittest.mock import patch

from openpyxl import Workbook

from docreader.parser.excel_parser import ExcelParser, _open_excel_file
from docreader.parser.xlsx_percent import _format_percentage


def workbook_bytes(value=0.125, number_format="0%", *, merged=False):
    book = Workbook()
    sheet = book.active
    sheet.title = "研发"
    sheet.append(["ID", "rate", "date", "kind", "raw_fraction"])
    sheet.append(["00123", value, datetime(2026, 12, 1), "NA", .125])
    sheet.append(["00124", value, datetime(2026, 12, 2), "NULL", .125])
    sheet["B2"].number_format = number_format
    sheet["B3"].number_format = number_format
    if merged:
        sheet.merge_cells("B2:B3")
    stream = BytesIO()
    book.save(stream)
    book.close()
    return stream.getvalue()


class PercentFormatsTests(unittest.TestCase):
    def test_rounds_display_ties_away_from_zero(self):
        for value, fmt, expected in [
            (0.125, "0%", "13%"), (-0.125, "0%", "-13%"),
            (0.00125, "0.00%", "0.13%"),
            (-0.00125, "0.00%;(0.00%)", "(0.13%)"),
            (12.345, "#,##0%", "1,235%"),
            (0, "0.00%", "0.00%"),
            (-.125, "0%;[Red]-0%", "-13%"),
        ]:
            with self.subTest(value=value, fmt=fmt):
                self.assertEqual(_format_percentage(value, fmt), expected)
                with _open_excel_file(workbook_bytes(value, fmt), percent_as_text=True) as excel:
                    frame = excel.parse(header=None, dtype=object, keep_default_na=False)
                    self.assertEqual(frame.iloc[1, 1], expected)

    def test_literal_and_unsupported_formats_are_not_guessed(self):
        for fmt in ['0"%"', r'0\%', '[>=1]0%;0%', '0.0%_ ', '0.0%* ', '0.0%" rate"', "General", "0.0‰"]:
            with self.subTest(fmt=fmt):
                self.assertIsNone(_format_percentage(.125, fmt))
        self.assertIsNone(_format_percentage(True, "0%"))
        self.assertIsNone(_format_percentage("0.125", "0%"))

    def test_default_environment_and_explicit_false(self):
        content = workbook_bytes()
        for env, override, expected in [("", None, .125), ("true", None, "13%"), ("true", False, .125), ("false", True, "13%")]:
            with self.subTest(env=env, override=override), patch.dict(os.environ, {"DOCREADER_XLSX_PERCENT_AS_TEXT": env}):
                with _open_excel_file(content, percent_as_text=override) as excel:
                    self.assertEqual(excel.parse(header=None).iloc[1, 1], expected)

    def test_readonly_and_full_fallback_match_with_merges(self):
        content = workbook_bytes(merged=True)
        with _open_excel_file(content, percent_as_text=True) as excel:
            fast = excel.parse(header=None, dtype=object, keep_default_na=False)
        with patch("docreader.parser.excel_parser.install_readonly_merge_fill", return_value=False):
            with _open_excel_file(content, percent_as_text=True) as excel:
                fallback = excel.parse(header=None, dtype=object, keep_default_na=False)
        self.assertTrue(fast.equals(fallback), (fast, fallback))
        self.assertEqual(list(fast.iloc[1:, 1]), ["13%", "13%"])

    def test_supported_readonly_path_does_not_allocate_mutable_workbook(self):
        content = workbook_bytes(merged=True)
        with patch("docreader.parser.xlsx_merge.fill_merged_cells_xlsx", side_effect=AssertionError("mutable workbook path used")):
            with _open_excel_file(content, percent_as_text=True) as excel:
                self.assertEqual(excel.parse(header=None).iloc[2, 1], "13%")

    def test_row_aware_contract_identifiers_dates_and_text_survive(self):
        for mode in ["row-aware", "auto", "legacy"]:
            with self.subTest(mode=mode):
                doc = ExcelParser(xlsx_percent_as_text=True, xlsx_chunking_mode=mode).parse(workbook_bytes())
                for expected in ["00123", "00124", "13%", "NA", "NULL", "2026-12-01"]:
                    self.assertIn(expected, doc.content)
                if mode != "legacy":
                    self.assertEqual(doc.chunking_policy, "preserve_parser_chunks")

    def test_neighboring_general_fraction_remains_numeric(self):
        content = workbook_bytes()
        with _open_excel_file(content, percent_as_text=True) as excel:
            frame = excel.parse(header=None, dtype=object, keep_default_na=False)
        self.assertEqual(frame.iloc[1, 1], "13%")
        self.assertEqual(frame.iloc[1, 0], "00123")
        self.assertEqual(frame.iloc[1, 4], .125)


if __name__ == "__main__":
    unittest.main()
