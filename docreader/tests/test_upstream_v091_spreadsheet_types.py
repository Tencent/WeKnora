"""Regression fixtures for #4986 without replacing KnowHub row chunking."""
import datetime
import io
import unittest

import openpyxl

from docreader.models.document import ChunkingPolicy
from docreader.parser.excel_parser import ExcelParser


class SpreadsheetCellTypesTest(unittest.TestCase):
    def test_literal_values_and_row_context_survive_all_modes(self):
        workbook = openpyxl.Workbook()
        sheet = workbook.active
        sheet.title = "records"
        sheet.append(["code", "literal", "count", "date", "ratio"])
        sheet.append(["00123", "NA", 123456789012345, datetime.date(2026, 11, 30), 0.125])
        sheet.append(["1e5", "NULL", 17, datetime.date(2026, 12, 1), 0.25])
        sheet["E2"].number_format = "0.0%"
        stream = io.BytesIO()
        workbook.save(stream)
        for mode in ["auto", "row-aware", "legacy"]:
            with self.subTest(mode=mode):
                document = ExcelParser(xlsx_chunking_mode=mode).parse_into_text(stream.getvalue())
                self.assertIn("code: 00123", document.content)
                self.assertIn("code: 1e5", document.content)
                self.assertIn("literal: NA", document.content)
                self.assertIn("literal: NULL", document.content)
                self.assertIn("count: 123456789012345,", document.content)
                self.assertIn("date: 2026-11-30", document.content)
                self.assertIn("ratio: 0.125", document.content)
                self.assertEqual(len(document.chunks), 2)
                self.assertEqual(document.chunks[0].metadata["parser.row"], "2")
                self.assertEqual(document.source_blocks[0]["locator"]["sheet"], "records")
                if mode != "legacy":
                    self.assertEqual(document.chunking_policy, ChunkingPolicy.PRESERVE_PARSER_CHUNKS)

    def test_headerless_numeric_columns_preserve_text_types(self):
        workbook = openpyxl.Workbook()
        sheet = workbook.active
        sheet.append(["00123", 123456789012345, 0.5])
        sheet.append(["00456", 42, 0.25])
        stream = io.BytesIO()
        workbook.save(stream)
        document = ExcelParser(xlsx_first_row_as_header=False).parse_into_text(stream.getvalue())
        self.assertIn("A: 00123,B: 123456789012345,C: 0.5", document.content)
        self.assertIn("A: 00456,B: 42,C: 0.25", document.content)


if __name__ == "__main__":
    unittest.main()
